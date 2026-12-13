package service

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"libreshelf/catalog"
	"libreshelf/source"
)

const (
	managedSourceID = "managed-books"
	managedZIPLimit = 1_000_000_000
	managedJournal  = ".pending-publication"
)

func managedDirectory(dataDir string) string {
	return filepath.Join(dataDir, "imports", "managed")
}

func memberManagedDirectory(dataDir, id string) string {
	return filepath.Join(dataDir, "imports", "members", id)
}

func managedSource(ctx context.Context) string {
	if id := catalog.ProfileID(ctx); catalog.ValidProfileID(id) {
		return "managed-books-" + id
	}
	return managedSourceID
}

func recoverMemberImports(ctx context.Context, db *catalog.Store, dataDir string) error {
	root := filepath.Join(dataDir, "imports", "members")
	dirs, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if dir.IsDir() && catalog.ValidProfileID(dir.Name()) {
			profileCtx := catalog.WithProfile(ctx, dir.Name())
			if err := recoverManagedImport(profileCtx, db, memberManagedDirectory(dataDir, dir.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func managedArchiveName(number int) string { return fmt.Sprintf("books-%06d.zip", number) }

func managedArchiveNumber(name string) int {
	part, ok := strings.CutPrefix(name, "books-")
	if !ok {
		return 0
	}
	part, ok = strings.CutSuffix(part, ".zip")
	if !ok || len(part) != 6 {
		return 0
	}
	number, _ := strconv.Atoi(part)
	if number <= 0 || name != managedArchiveName(number) {
		return 0
	}
	return number
}

func managedMemberPart(value, fallback string, limit int) string {
	clean := strings.Map(func(r rune) rune {
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != ' ' && r != '-' && r != '_' {
			return ' '
		}
		return r
	}, value)
	letters := []rune(strings.Join(strings.Fields(clean), " "))
	if len(letters) == 0 {
		return fallback
	}
	return strings.TrimSpace(string(letters[:min(len(letters), limit)]))
}

func managedMemberName(author, title, digest, formatID string) string {
	return managedMemberPart(author, "Без автора", 48) + "/" + managedMemberPart(title, "Книга", 64) + "--" + digest + "." + formatID
}

func managedZIPEntry(writer *zip.Writer, member string) (io.Writer, error) {
	return writer.CreateHeader(&zip.FileHeader{Name: member, Method: zip.Deflate, Modified: time.Now()})
}

// prepareManagedZIP сохраняет предыдущий ZIP доступным для чтения до завершения новой версии.
func prepareManagedZIP(ctx context.Context, dir, input, member string, size, limit int64, maxEntries int) (archive, staged string, err error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return "", "", err
	}
	number := 0
	for _, file := range files {
		if !file.Type().IsRegular() {
			continue
		}
		number = max(number, managedArchiveNumber(file.Name()))
	}
	var previous *zip.ReadCloser
	if number > 0 {
		path := filepath.Join(dir, managedArchiveName(number))
		info, err := os.Stat(path)
		if err != nil {
			return "", "", err
		}
		if info.Size()+size+2048 < limit {
			previous, err = zip.OpenReader(path)
			if err != nil {
				return "", "", err
			}
			if len(previous.File) >= maxEntries {
				previous.Close()
				previous = nil
			}
		}
	}
	if previous == nil {
		number++
	}
	if number > 999999 {
		return "", "", errors.New("исчерпан диапазон номеров локальных ZIP")
	}
	archive = filepath.Join(dir, managedArchiveName(number))
	staged, err = stageArchive(ctx, dir, previous, input, member, size, limit)
	if previous != nil {
		closeErr := previous.Close()
		if err == nil && closeErr != nil {
			_ = os.Remove(staged)
			return "", "", closeErr
		}
		if errors.Is(err, source.ErrLimitExceeded) && number < 999999 && ctx.Err() == nil {
			archive = filepath.Join(dir, managedArchiveName(number+1))
			staged, err = stageArchive(ctx, dir, nil, input, member, size, limit)
		}
	}
	return archive, staged, err
}

func stageArchive(ctx context.Context, dir string, previous *zip.ReadCloser, input, member string, size, maxBytes int64) (name string, err error) {
	staged, err := os.CreateTemp(dir, ".volume-*.tmp")
	if err != nil {
		return "", err
	}
	name = staged.Name()
	defer func() {
		if err != nil {
			_ = staged.Close()
			_ = os.Remove(staged.Name())
		}
	}()
	writer := zip.NewWriter(staged)
	if previous != nil {
		for _, file := range previous.File {
			if err = ctx.Err(); err != nil {
				return "", err
			}
			if file.Name == member {
				return "", errors.New("архив уже содержит запись с тем же именем")
			}
			raw, err := file.OpenRaw()
			if err != nil {
				return "", err
			}
			header := file.FileHeader
			out, err := writer.CreateRaw(&header)
			if err != nil {
				return "", err
			}
			if _, err := io.Copy(out, source.LimitReadCloser(ctx, io.NopCloser(raw), int64(file.CompressedSize64))); err != nil {
				return "", err
			}
		}
	}
	file, err := os.Open(input)
	if err != nil {
		return "", err
	}
	defer file.Close()
	out, err := managedZIPEntry(writer, member)
	if err != nil {
		return "", err
	}
	if _, err = io.Copy(out, source.LimitReadCloser(ctx, file, size)); err != nil {
		return "", err
	}
	if err = writer.Close(); err != nil {
		return "", err
	}
	stat, err := staged.Stat()
	if err != nil {
		return "", err
	}
	if stat.Size() >= maxBytes {
		return "", fmt.Errorf("публикация не помещается в локальный ZIP: %w", source.ErrLimitExceeded)
	}
	if err = staged.Sync(); err != nil {
		return "", err
	}
	return name, staged.Close()
}

// recoverManagedImport завершает регистрацию уже опубликованной записи после прерванного импорта.
func recoverManagedImport(ctx context.Context, db *catalog.Store, dir string) error {
	journal := filepath.Join(dir, managedJournal)
	data, err := os.ReadFile(journal)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var entry source.Entry
	if err = json.Unmarshal(data, &entry); err != nil {
		return err
	}
	archive := entry.Location.Archive
	member, err := source.SafeMember(entry.Location.Member)
	if err != nil || member != entry.Location.Member || managedArchiveNumber(archive) == 0 || entry.SourceID != managedSource(ctx) || entry.Key != managedZIPKey(archive, member) {
		return errors.New("повреждён журнал локального импорта")
	}
	entry.Location = source.Locator{Archive: filepath.Join(dir, archive), Member: member}
	zipfile, err := zip.OpenReader(entry.Location.Archive)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if zipfile != nil {
		defer zipfile.Close()
		for _, file := range zipfile.File {
			if file.Name == member && file.UncompressedSize64 == uint64(entry.Size) && file.CRC32 == entry.CRC32 {
				_, err = db.Get(ctx, catalog.ID(entry.SourceID, entry.Key))
				if catalog.IsNotFound(err) {
					err = db.UpsertBatch(ctx, []source.Entry{entry}, 0)
				}
				if err != nil {
					return err
				}
				break
			}
		}
	}
	return os.Remove(journal)
}

func managedZIPKey(name, member string) string { return "zip:" + name + "\x00" + member }
