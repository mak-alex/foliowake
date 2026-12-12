package service

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/format"
	"libreshelf/format/fb2"
	"libreshelf/jobs"
	"libreshelf/metadata"
	"libreshelf/source"
)

// ImportedBook представляет доступную книгу и результаты проверки перед чтением.
type ImportedBook struct {
	catalog.Record
	Duplicate         bool               `json:"duplicate"`
	MetadataJob       string             `json:"metadata_job,omitempty"`
	Warning           string             `json:"warning,omitempty"`
	AnchorEquivalence *AnchorEquivalence `json:"anchor_equivalence,omitempty"`
}

type importFile struct {
	path   string
	size   int64
	digest [sha256.Size]byte
	crc    uint32
}

// ImportBook принимает отдельную книгу. Исходный файл вызывающей стороны не изменяется.
func (a *App) ImportBook(ctx context.Context, filename string, input io.Reader) (ImportedBook, error) {
	return a.importBook(ctx, filename, input, localEditionImport)
}

// ImportBookForSync ограничивает сверку EPUB возможностями синхронизирующего устройства.
func (a *App) ImportBookForSync(ctx context.Context, filename string, input io.Reader, epubAnchors bool) (ImportedBook, error) {
	mode := exactEPUBImport
	if epubAnchors {
		mode = equivalentEPUBImport
	}
	return a.importBook(ctx, filename, input, mode)
}

func (a *App) importBook(ctx context.Context, filename string, input io.Reader, mode editionImportMode) (ImportedBook, error) {
	handler, err := a.Formats.ForPath(filename)
	if err != nil {
		return ImportedBook{}, err
	}
	return a.importPublication(ctx, filename, handler, book.Metadata{}, input, false, "", mode)
}

// ImportBookPath принимает отдельную поддерживаемую книгу, сохраняя прежний путь подключения коллекций.
func (a *App) ImportBookPath(ctx context.Context, filename string) (ImportedBook, bool, error) {
	if _, err := a.Formats.ForPath(filename); err != nil {
		return ImportedBook{}, false, nil
	}
	info, err := os.Stat(filename)
	if err != nil {
		return ImportedBook{}, true, err
	}
	if !info.Mode().IsRegular() {
		return ImportedBook{}, false, nil
	}
	input, err := os.Open(filename)
	if err != nil {
		return ImportedBook{}, true, err
	}
	defer input.Close()
	value, err := a.ImportBook(ctx, filename, input)
	return value, true, err
}

// Acquire скачивает публикацию выбранного источника и использует общее локальное хранилище импорта.
func (a *App) Acquire(ctx context.Context, sourceID string, entry source.Entry) (ImportedBook, error) {
	def, err := a.FindSource(sourceID)
	if err != nil {
		return ImportedBook{}, err
	}
	if def.Kind != "opds" {
		return ImportedBook{}, errors.New("получение публикации допускается только для источника OPDS")
	}
	address, err := source.ValidateHTTPURL(entry.Location.URL)
	if err != nil {
		return ImportedBook{}, err
	}
	handler, err := a.Formats.ForFormat(entry.Format)
	if err != nil {
		handler, _ = a.Formats.ForPath(address.Path)
	}
	filename := entry.Metadata.Title
	if filename == "" {
		filename = strings.TrimSuffix(path.Base(address.Path), path.Ext(address.Path))
	}
	input, err := a.Resolver.Open(ctx, source.Locator{URL: address.String()})
	if err != nil {
		return ImportedBook{}, err
	}
	defer input.Close()
	return a.importPublication(ctx, filename, handler, entry.Metadata, input, true, flibustaFB2ID(address), localEditionImport)
}

func (a *App) importPublication(ctx context.Context, filename string, handler format.Handler, base book.Metadata, input io.Reader, remote bool, libraryID string, mode editionImportMode) (ImportedBook, error) {
	dataDir := filepath.Join(a.DataDir, "imports")
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return ImportedBook{}, err
	}
	work, err := os.MkdirTemp(dataDir, ".publication-")
	if err != nil {
		return ImportedBook{}, err
	}
	defer os.RemoveAll(work)
	filename = path.Base(strings.ReplaceAll(filename, "\\", "/"))
	extension := ".download"
	if handler != nil {
		extension = "." + handler.ID()
	}
	if !remote {
		filename = strings.TrimSuffix(filename, filepath.Ext(filename))
	}
	name := managedMemberPart(filename, "Книга", 64)
	limit := int64(a.Config().Storage.MaxBookMB) << 20
	file, err := writeImportFile(ctx, filepath.Join(work, name+extension), input, limit)
	if err != nil {
		return ImportedBook{}, err
	}
	if remote {
		file, handler, err = a.unwrapPublication(ctx, file, handler, work, limit)
		if err != nil {
			return ImportedBook{}, err
		}
	}
	if handler == nil || file.size == 0 {
		return ImportedBook{}, errors.New("не получена книга поддерживаемого формата")
	}
	var document *book.Document
	if handler.ID() == "pdf" {
		m, err := handler.Inspect(ctx, file.path)
		if err != nil {
			return ImportedBook{}, err
		}
		document = &book.Document{Metadata: m}
		if preview, ok := handler.(interface {
			PreviewCover(context.Context, string) (book.Resource, error)
		}); ok && handler.Capabilities().PageRendering {
			if cover, err := preview.PreviewCover(ctx, file.path); err == nil {
				document.Metadata.CoverID = cover.ID
				document.Resources = map[string]book.Resource{cover.ID: cover}
			}
		}
	} else {
		err := a.Reader.InspectMetadata(ctx, source.Locator{Path: file.path}, handler.ID(), "", true, func(doc *book.Document) error {
			document = doc
			return nil
		})
		if err != nil {
			return ImportedBook{}, err
		}
	}
	if !remote && document.Metadata.Title == name {
		document.Metadata.Title = filename
	}
	if base.Title == "" && document.Metadata.Title == "" {
		base.Title = name
	}
	m := mergeMetadata(base, document.Metadata, true)
	if undeterminedLanguage(m.Language) {
		if detected := detectLanguage(document); detected != "und" && detected != "" {
			m.Language = detected
		}
	}
	if err := a.lockManagedImport(ctx); err != nil {
		return ImportedBook{}, err
	}
	defer a.unlockManagedImport()
	return a.publishPublication(ctx, file, handler, m, document, libraryID, mode)
}

func flibustaFB2ID(address *url.URL) string {
	if !strings.EqualFold(address.Hostname(), "flibusta.is") || address.Scheme != "https" || address.RawPath != "" {
		return ""
	}
	parts := strings.Split(strings.TrimSuffix(strings.TrimSuffix(address.Path, "/"), "/opds"), "/")
	if len(parts) != 4 || parts[1] != "b" || parts[3] != "fb2" || len(parts[2]) == 0 || len(parts[2]) > 12 {
		return ""
	}
	for _, digit := range parts[2] {
		if digit < '0' || digit > '9' {
			return ""
		}
	}
	return parts[2]
}

func writeImportFile(ctx context.Context, filename string, input io.Reader, limit int64) (importFile, error) {
	file, err := os.OpenFile(filename, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return importFile{}, err
	}
	digest, crc := sha256.New(), crc32.NewIEEE()
	n, err := io.Copy(io.MultiWriter(file, digest, crc), source.LimitReadCloser(ctx, io.NopCloser(input), limit))
	if err = errors.Join(err, file.Close()); err != nil {
		return importFile{}, err
	}
	result := importFile{path: filename, size: n, crc: crc.Sum32()}
	digest.Sum(result.digest[:0])
	return result, nil
}

func (a *App) unwrapPublication(ctx context.Context, file importFile, handler format.Handler, work string, limit int64) (importFile, format.Handler, error) {
	zipped, err := zip.OpenReader(file.path)
	if err != nil {
		if errors.Is(err, zip.ErrFormat) {
			return file, handler, nil
		}
		return importFile{}, nil, err
	}
	defer zipped.Close()
	item, formatOfItem, err := a.Formats.SelectOPDSArchiveMember(ctx, &zipped.Reader, handler, a.Config().Storage.MaxArchiveEntries, limit)
	if err != nil {
		return importFile{}, nil, err
	}
	if item == nil {
		return file, formatOfItem, nil
	}
	dir := filepath.Join(work, "unpacked")
	if err := os.Mkdir(dir, 0700); err != nil {
		return importFile{}, nil, err
	}
	input, err := item.Open()
	if err != nil {
		return importFile{}, nil, err
	}
	defer input.Close()
	name := path.Base(path.Clean(item.Name))
	title := managedMemberPart(strings.TrimSuffix(name, path.Ext(name)), "Книга", 64)
	result, err := writeImportFile(ctx, filepath.Join(dir, title+"."+formatOfItem.ID()), input, limit)
	return result, formatOfItem, err
}

func (a *App) lockManagedImport(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case a.managedImport <- struct{}{}:
		return nil
	}
}

func (a *App) unlockManagedImport() { <-a.managedImport }

func (a *App) publishPublication(ctx context.Context, file importFile, handler format.Handler, m book.Metadata, document *book.Document, libraryID string, mode editionImportMode) (ImportedBook, error) {
	formatID := handler.ID()
	dir := managedDirectory(a.DataDir)
	profile := catalog.ProfileID(ctx)
	sourceID := managedSource(ctx)
	if profile != "" {
		dir = memberManagedDirectory(a.DataDir, profile)
	}
	if err := recoverManagedImport(ctx, a.Catalog, dir); err != nil {
		return ImportedBook{}, err
	}
	candidates, err := a.Catalog.ImportCopyCandidates(ctx, file.size, formatID, strings.ToLower(m.Title))
	if err != nil {
		return ImportedBook{}, err
	}
	for _, candidate := range candidates[:min(len(candidates), 256)] {
		if !canReadCopy(candidate) {
			continue
		}
		digest, err := a.copyDigest(ctx, candidate.Location)
		if err != nil && ctx.Err() != nil {
			return ImportedBook{}, ctx.Err()
		}
		if err == nil && digest == file.digest {
			return ImportedBook{Record: candidate, Duplicate: true}, nil
		}
	}
	if len(candidates) > 256 {
		return ImportedBook{}, errors.New("слишком много одинаковых по размеру файлов для точной проверки копий")
	}
	if libraryID != "" && formatID == "fb2" {
		duplicate, err := a.findIndexedFB2Copy(ctx, file.path, libraryID)
		if err != nil {
			return ImportedBook{}, err
		}
		if duplicate.ID != "" {
			return ImportedBook{Record: duplicate, Duplicate: true}, nil
		}
	}
	duplicate, err := a.findImportedEdition(ctx, file, handler, m, mode)
	if err != nil {
		return ImportedBook{}, err
	}
	if duplicate.ID != "" {
		return duplicate, nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return ImportedBook{}, err
	}
	if profile == "" {
		if configured, err := a.FindSource(managedSourceID); err != nil {
			if _, err := a.SaveSource(source.Definition{ID: managedSourceID, Kind: "files", Name: "Добавленные книги", Path: dir, Enabled: true, Recursive: true}); err != nil {
				return ImportedBook{}, err
			}
		} else if configured.Kind != "files" || filepath.Clean(configured.Path) != dir {
			return ImportedBook{}, errors.New("расположение источника добавленных книг изменилось")
		}
	}
	author := ""
	if len(m.Authors) > 0 {
		author = m.Authors[0]
	}
	member := managedMemberPart(author, "Без автора", 48) + "/" + managedMemberPart(m.Title, "Книга", 64) + "--" + hex.EncodeToString(file.digest[:12]) + "." + formatID
	archive, staged, err := prepareManagedZIP(ctx, dir, file.path, member, file.size, managedZIPLimit, a.Config().Storage.MaxArchiveEntries)
	if err != nil {
		return ImportedBook{}, err
	}
	defer os.Remove(staged)
	leaf := filepath.Base(archive)
	entry := source.Entry{Key: managedZIPKey(leaf, member), SourceID: sourceID,
		Location: source.Locator{Archive: leaf, Member: member}, Format: formatID, Size: file.size, CRC32: file.crc,
		Modified: time.Now().Unix(), Metadata: m, Availability: "present"}
	data, err := json.Marshal(entry)
	if err != nil {
		return ImportedBook{}, err
	}
	journal := filepath.Join(dir, managedJournal)
	if err := atomicWrite(journal, data); err != nil {
		return ImportedBook{}, err
	}
	if err := a.Resolver.InvalidateArchive(archive); err != nil {
		return ImportedBook{}, err
	}
	if err := os.Rename(staged, archive); err != nil {
		return ImportedBook{}, err
	}
	entry.Location.Archive = archive
	if err := a.Catalog.UpsertBatch(ctx, []source.Entry{entry}, 0); err != nil {
		return ImportedBook{}, fmt.Errorf("ZIP сохранён, регистрация будет завершена при следующем импорте: %w", err)
	}
	_ = os.Remove(journal)
	id := catalog.ID(sourceID, entry.Key)
	record, err := a.Catalog.Get(ctx, id)
	if err != nil {
		return ImportedBook{}, err
	}
	result := ImportedBook{Record: record}
	if err := a.storeDocumentMetadata(ctx, record, document); err != nil {
		result.Warning = err.Error()
	} else if updated, err := a.Catalog.Get(ctx, id); err == nil {
		result.Record = updated
	}
	if profile == "" {
		a.setHealth(sourceID, "online")
	}
	a.invalidateFacets()
	if a.Config().Network.AllowRemoteMetadata && (strings.TrimSpace(result.Metadata.Description) == "" || result.CoverPath == "") {
		job, err := a.Jobs.Submit("metadata", "Метаданные · "+result.Metadata.Title, sourceID, func(ctx context.Context, _ *jobs.Progress) error {
			return a.completeImportedMetadata(catalog.WithProfile(ctx, profile), id)
		})
		if err == nil {
			result.MetadataJob = job.ID
		} else {
			result.Warning = err.Error()
		}
	}
	return result, nil
}

func (a *App) findIndexedFB2Copy(ctx context.Context, filename, libraryID string) (catalog.Record, error) {
	var possible []catalog.Record
	for _, def := range a.Config().Sources {
		if def.Kind != "inpx" {
			continue
		}
		items, err := a.Catalog.IndexedFB2Copies(ctx, def.ID, libraryID)
		if err != nil {
			return catalog.Record{}, err
		}
		possible = append(possible, items...)
	}
	if len(possible) == 0 {
		return catalog.Record{}, nil
	}
	input, err := os.Open(filename)
	if err != nil {
		return catalog.Record{}, err
	}
	fingerprint, err := fb2.EditionFingerprint(ctx, input)
	_ = input.Close()
	if err != nil {
		return catalog.Record{}, ctx.Err()
	}
	for _, candidate := range possible {
		if !canReadCopy(candidate) {
			continue
		}
		other, err := a.Resolver.Open(ctx, candidate.Location)
		if err == nil {
			value, parseErr := fb2.EditionFingerprint(ctx, other)
			_ = other.Close()
			if parseErr == nil && value == fingerprint {
				return candidate, nil
			}
		}
		if err := ctx.Err(); err != nil {
			return catalog.Record{}, err
		}
	}
	return catalog.Record{}, nil
}

func (a *App) completeImportedMetadata(ctx context.Context, id string) error {
	record, err := a.Catalog.Get(ctx, id)
	if err != nil {
		return err
	}
	if !a.Config().Network.AllowRemoteMetadata || record.MetadataState == "manual" || (strings.TrimSpace(record.Metadata.Description) != "" && record.CoverPath != "") {
		return nil
	}
	matches, err := a.SearchMetadata(ctx, id, MetadataLookup{})
	if err != nil {
		return err
	}
	m := record.Metadata
	change := catalog.DetailsChange{}
	var works []metadata.Candidate
	for _, candidate := range matches.Items {
		if candidate.ExactISBN && candidate.Confidence >= .95 && candidate.Kind != metadata.KindCollection && candidate.Kind != metadata.KindRelatedEdition {
			if strings.TrimSpace(m.Description) == "" && candidate.Metadata.Description != "" {
				m.Description = candidate.Metadata.Description
				change.Metadata, change.MetadataSource = &m, candidate.SourceURL
			}
			if record.CoverPath == "" && candidate.CoverURL != "" && change.Cover == nil {
				if data, mime, err := a.loadCandidateCover(ctx, candidate); err == nil {
					change.Cover, err = a.stageCachedCover(ctx, id, data, mime, candidate.SourceURL)
					if err != nil {
						return err
					}
				}
			}
		}
		if candidate.Kind == metadata.KindWork && candidate.Metadata.Description != "" && metadata.SameTitle(m.Title, candidate.Metadata.Title) && len(m.Authors) == 1 && len(candidate.Metadata.Authors) == 1 && metadata.SameAuthor(m.Authors[0], candidate.Metadata.Authors[0]) &&
			(undeterminedLanguage(m.Language) || undeterminedLanguage(candidate.Metadata.Language) || m.Language == candidate.Metadata.Language) {
			works = append(works, candidate)
		}
	}
	if strings.TrimSpace(m.Description) == "" && len(works) == 1 {
		m.Description = works[0].Metadata.Description
		change.Metadata, change.MetadataSource = &m, works[0].SourceURL
	}
	if !a.Config().Network.AllowRemoteMetadata {
		return nil
	}
	if change.Metadata == nil && change.Cover == nil {
		return nil
	}
	err = a.Catalog.ApplyObservedDetails(ctx, record, change)
	if err == nil {
		a.invalidateFacets()
	}
	return err
}
