package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/format"
	"libreshelf/source"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// MaxBackupBytes ограничивает размер целой переносимой копии.
const MaxBackupBytes = 192 << 20

const (
	backupVersion       = 1
	maxBackupCoverBytes = 128 << 20
)

// BackupSummary описывает содержимое копии без раскрытия личных текстов и путей.
type BackupSummary struct {
	Version        int `json:"version"`
	Books          int `json:"books"`
	ReadingStates  int `json:"reading_states"`
	Annotations    int `json:"annotations"`
	Collections    int `json:"collections"`
	Memberships    int `json:"memberships"`
	ManualMetadata int `json:"manual_metadata"`
	Covers         int `json:"covers"`
	Sources        int `json:"sources"`
}

type backupEnvelope struct {
	Version int             `json:"version"`
	SHA256  string          `json:"sha256"`
	Payload json.RawMessage `json:"payload"`
}

type backupPayload struct {
	Settings config.Config        `json:"settings"`
	Catalog  catalog.PersonalData `json:"catalog"`
	Covers   []backupCover        `json:"covers"`
}

type backupCover struct {
	BookID string `json:"book_id"`
	MIME   string `json:"mime"`
	Source string `json:"source"`
	Data   []byte `json:"data"`
}

// WriteBackup сохраняет настройки, личные записи и закреплённые обложки в версионированном формате.
func (a *App) WriteBackup(ctx context.Context, w io.Writer) (BackupSummary, error) {
	if err := ctx.Err(); err != nil {
		return BackupSummary{}, err
	}
	settings := portableSettings(a.Config())
	settingsData, err := json.Marshal(settings)
	if err != nil {
		return BackupSummary{}, err
	}
	coverRoot := filepath.Join("overrides", "covers")
	catalogData, remaining, err := a.Catalog.PersonalSnapshot(ctx, filepath.Join(a.DataDir, coverRoot)+string(filepath.Separator),
		MaxBackupBytes-int64(len(settingsData))-1024)
	if err != nil {
		return BackupSummary{}, err
	}
	data := backupPayload{Settings: settings, Catalog: catalogData}
	for i := range data.Catalog.Books {
		r := &data.Catalog.Books[i]
		if a.pinnedCover(r.CoverPath) {
			limit := min((remaining-512)*3/4, maxBackupCoverBytes)
			cover, err := a.readBackupCover(ctx, coverRoot, *r, limit)
			if err != nil {
				return BackupSummary{}, fmt.Errorf("обложка книги %s: %w", r.ID, err)
			}
			remaining -= (int64(len(cover.Data))+2)/3*4 + 512
			data.Covers = append(data.Covers, cover)
		}
		r.CoverSource = ""
	}
	if err := data.validate(ctx); err != nil {
		return BackupSummary{}, err
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return BackupSummary{}, err
	}
	header := fmt.Sprintf(`{"version":%d,"sha256":"%x","payload":`, backupVersion, sha256.Sum256(payload))
	if len(header)+len(payload)+2 > MaxBackupBytes {
		return BackupSummary{}, errors.New("резервная копия превышает предельный размер")
	}
	for _, chunk := range [][]byte{[]byte(header), payload, []byte("}\n")} {
		if err := ctx.Err(); err != nil {
			return BackupSummary{}, err
		}
		n, err := w.Write(chunk)
		if err != nil {
			return BackupSummary{}, err
		}
		if n != len(chunk) {
			return BackupSummary{}, io.ErrShortWrite
		}
	}
	return data.summary(), nil
}

func (a *App) readBackupCover(ctx context.Context, coverRoot string, r catalog.Record, limit int64) (backupCover, error) {
	cover := backupCover{BookID: r.ID, MIME: r.CoverMIME, Source: r.CoverSource}
	root, err := os.OpenRoot(a.DataDir)
	if err != nil {
		return cover, err
	}
	defer root.Close()
	name, err := filepath.Rel(a.DataDir, r.CoverPath)
	if err != nil {
		return cover, err
	}
	if filepath.Dir(name) != coverRoot {
		return cover, errors.New("недопустимый путь закреплённой обложки")
	}
	if info, err := root.Lstat(name); err != nil {
		return cover, err
	} else if !info.Mode().IsRegular() {
		return cover, errors.New("ожидался обычный файл обложки")
	}
	file, err := root.Open(name)
	if err != nil {
		return cover, err
	}
	defer file.Close()
	cover.Data, err = readBackupBytes(ctx, file, limit)
	return cover, err
}

// InspectBackup проверяет версию, контрольную сумму и содержимое до изменения файлов.
func InspectBackup(ctx context.Context, r io.Reader) (BackupSummary, error) {
	data, err := decodeBackup(ctx, r)
	if err != nil {
		return BackupSummary{}, err
	}
	return data.summary(), nil
}

// RestoreBackup публикует отдельный профиль после проверки всех записей и обложек.
func RestoreBackup(ctx context.Context, r io.Reader, targetDir string) (BackupSummary, error) {
	if strings.TrimSpace(targetDir) == "" {
		return BackupSummary{}, errors.New("укажите новый каталог профиля")
	}
	target, err := filepath.Abs(targetDir)
	if err != nil {
		return BackupSummary{}, err
	}
	if err := requireNewProfile(target); err != nil {
		return BackupSummary{}, err
	}
	data, err := decodeBackup(ctx, r)
	if err != nil {
		return BackupSummary{}, err
	}
	stage, err := os.MkdirTemp(filepath.Dir(target), ".libreshelf-restore-*")
	if err != nil {
		return BackupSummary{}, err
	}
	defer os.RemoveAll(stage)
	if err := populateBackupProfile(ctx, data, stage, target, false, nil); err != nil {
		return BackupSummary{}, err
	}
	if err := ctx.Err(); err != nil {
		return BackupSummary{}, err
	}
	if err := requireNewProfile(target); err != nil {
		return BackupSummary{}, err
	}
	if err := publishBackupProfile(stage, target); err != nil {
		return BackupSummary{}, err
	}
	return data.summary(), nil
}

func populateBackupProfile(ctx context.Context, data backupPayload, stage, target string, merge bool, retainedCovers map[string]bool) error {
	records := make(map[string]*catalog.Record, len(data.Catalog.Books))
	for i := range data.Catalog.Books {
		record := &data.Catalog.Books[i]
		record.CoverSource = ""
		records[record.ID] = record
	}
	for _, cover := range data.Covers {
		if err := ctx.Err(); err != nil {
			return err
		}
		if retainedCovers[cover.BookID] {
			continue
		}
		filename := cover.BookID + ".cover"
		if merge {
			filename = cover.BookID + "-" + catalog.NewID() + ".cover"
		}
		name := filepath.Join("overrides", "covers", filename)
		if err := atomicWrite(filepath.Join(stage, name), cover.Data); err != nil {
			return err
		}
		record := records[cover.BookID]
		record.CoverPath = filepath.Join(target, name)
		record.CoverMIME = cover.MIME
		record.CoverSource = cover.Source
	}
	settings, err := config.Open(filepath.Join(stage, "settings.json"))
	if err != nil {
		return err
	}
	if err = settings.Replace(data.Settings); err != nil {
		return err
	}
	db, err := catalog.Open(ctx, filepath.Join(stage, "catalog.sqlite"))
	if err != nil {
		return err
	}
	if merge {
		err = db.MergePersonalData(ctx, data.Catalog, profileCoverPrefix(target))
	} else {
		err = db.RestorePersonalData(ctx, data.Catalog)
	}
	if err == nil {
		err = db.Integrity(ctx)
	}
	return errors.Join(err, db.Close())
}

func requireNewProfile(path string) error {
	_, err := os.Lstat(path)
	if err == nil {
		return fmt.Errorf("профиль уже существует: %w", os.ErrExist)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func portableSettings(c config.Config) config.Config {
	defaults := config.Default()
	c.Server = defaults.Server
	c.PDF.TextCommand = defaults.PDF.TextCommand
	c.PDF.InfoCommand = defaults.PDF.InfoCommand
	c.PDF.RenderCommand = defaults.PDF.RenderCommand
	c.Indexing.WatchIntervalSeconds = 0
	c.Network.AllowRemoteMetadata = false
	return c
}

func readBackupBytes(ctx context.Context, r io.Reader, limit int64) ([]byte, error) {
	if limit < 0 {
		return nil, errors.New("резервная копия превышает предельный размер")
	}
	result, err := io.ReadAll(io.LimitReader(backupReader{ctx: ctx, reader: r}, limit+1))
	if err == nil && int64(len(result)) > limit {
		err = errors.New("резервная копия превышает предельный размер")
	}
	return result, err
}

type backupReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r backupReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func decodeBackup(ctx context.Context, r io.Reader) (backupPayload, error) {
	var data backupPayload
	data.Settings.Reader.Alignment = config.Default().Reader.Alignment
	content, err := readBackupBytes(ctx, r, MaxBackupBytes)
	if err != nil {
		return data, err
	}
	var envelope backupEnvelope
	if err := decodeBackupJSON(content, &envelope); err != nil {
		return data, err
	}
	if envelope.Version != backupVersion {
		return data, errors.New("неподдерживаемая версия резервной копии")
	}
	if envelope.SHA256 != fmt.Sprintf("%x", sha256.Sum256(envelope.Payload)) {
		return data, errors.New("не совпала контрольная сумма резервной копии")
	}
	if err := decodeBackupJSON(envelope.Payload, &data); err != nil {
		return data, err
	}
	data.Settings = portableSettings(data.Settings)
	return data, data.validate(ctx)
}

func decodeBackupJSON(content []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return fmt.Errorf("резервная копия: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("резервная копия должна содержать ровно один JSON-объект")
	}
	return nil
}

func (b backupPayload) summary() BackupSummary {
	result := BackupSummary{Version: backupVersion, Books: len(b.Catalog.Books), Annotations: len(b.Catalog.Annotations),
		Collections: len(b.Catalog.Collections), Memberships: len(b.Catalog.Members), Covers: len(b.Covers), Sources: len(b.Settings.Sources)}
	for _, record := range b.Catalog.Books {
		if record.State.UpdatedAt != 0 {
			result.ReadingStates++
		}
		if record.MetadataState == "manual" {
			result.ManualMetadata++
		}
	}
	return result
}

func (b backupPayload) validate(ctx context.Context) error {
	if err := b.Settings.Validate(); err != nil {
		return err
	}
	books := make(map[string]string, len(b.Catalog.Books))
	for _, record := range b.Catalog.Books {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, duplicate := books[record.ID]
		if !backupID(record.ID) || record.SourceID == "" || record.Key == "" ||
			record.ID != catalog.ID(record.SourceID, record.Key) || duplicate ||
			record.State.Rating < 0 || record.State.Rating > 5 || record.State.Position.Ink != "" || !backupPosition(record.State.Position) {
			return errors.New("резервная копия содержит неверную книжную запись")
		}
		if record.TextEncoding != "" && ((record.Format != "txt" && record.Format != "text") || !format.ValidTextEncoding(record.TextEncoding)) {
			return errors.New("резервная копия содержит недопустимую кодировку книги")
		}
		if record.Location.URL != "" {
			if _, err := source.ValidateHTTPURL(record.Location.URL); err != nil {
				return err
			}
		}
		switch record.State.Status {
		case "unread", "planned", "reading", "finished":
		default:
			return errors.New("резервная копия содержит неверный статус чтения")
		}
		books[record.ID] = record.Format
	}
	notes := make(map[string]bool, len(b.Catalog.Annotations))
	for _, note := range b.Catalog.Annotations {
		format, exists := books[note.BookID]
		if !backupID(note.ID) || notes[note.ID] || !exists || !note.Review.Valid() ||
			len(note.Title) > 4096 || len(note.Text) > 1<<20 ||
			note.Position.Page < 0 || note.Position.Chapter < 0 || note.Position.Block < 0 ||
			note.Position.Fraction < 0 || note.Position.Fraction > 1 ||
			(note.Position.HasPDFGeometry() && (note.Kind != "note" || format != "pdf" || !note.Position.ValidPDFGeometry())) {
			return errors.New("резервная копия содержит неверную заметку")
		}
		switch note.Kind {
		case "note", "bookmark", "highlight":
		default:
			return errors.New("резервная копия содержит неизвестный тип заметки")
		}
		if _, err := catalog.NormalizeAnnotationTags(note.Tags); err != nil {
			return err
		}
		notes[note.ID] = true
	}
	collections := make(map[string]string, len(b.Catalog.Collections))
	for _, collection := range b.Catalog.Collections {
		_, duplicate := collections[collection.ID]
		if collection.ID == "" || duplicate || strings.TrimSpace(collection.Name) == "" ||
			len(collection.Name) > 512 {
			return errors.New("резервная копия содержит неверную коллекцию")
		}
		if err := catalog.ValidateCollectionQuery(collection.Query); err != nil {
			return err
		}
		collections[collection.ID] = collection.Query
	}
	studyNotes := make(map[string]bool, len(b.Catalog.StudyNotes))
	for _, note := range b.Catalog.StudyNotes {
		query, shelfExists := collections[note.CollectionID]
		if studyNotes[note.ID] || !shelfExists || query != "" || note.Validate() != nil {
			return errors.New("резервная копия содержит неверный конспект")
		}
		studyNotes[note.ID] = true
	}
	members := make(map[catalog.Membership]bool, len(b.Catalog.Members))
	for _, member := range b.Catalog.Members {
		_, shelfExists := collections[member.CollectionID]
		if _, exists := books[member.BookID]; !exists || !shelfExists || members[member] {
			return errors.New("резервная копия содержит неверную связь коллекции")
		}
		members[member] = true
	}
	covers := make(map[string]bool, len(b.Covers))
	for _, cover := range b.Covers {
		if _, exists := books[cover.BookID]; !exists || covers[cover.BookID] || cover.Source == "" || len(cover.Data) == 0 ||
			len(cover.Data) > maxBackupCoverBytes || http.DetectContentType(cover.Data) != cover.MIME {
			return errors.New("резервная копия содержит неверную обложку")
		}
		switch cover.MIME {
		case "image/jpeg", "image/png", "image/webp", "image/gif":
		default:
			return errors.New("резервная копия содержит неподдерживаемый формат обложки")
		}
		covers[cover.BookID] = true
	}
	return ctx.Err()
}

func backupID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil && id == strings.ToLower(id)
}

func backupPosition(p book.Position) bool {
	return p.Page >= 0 && p.Chapter >= 0 && p.Block >= 0 && p.Offset >= 0 && p.Fraction >= 0 && p.Fraction <= 1
}
