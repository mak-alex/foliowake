package inpx

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"libreshelf/source"
	"math"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var indexText = strings.NewReplacer("\x00", " ", "\x04", " ", "\r\n", " ", "\r", " ", "\n", " ")

// GeneratedComment отличает управляемый индекс от стороннего файла.
const GeneratedComment = "foliowake-managed-inpx-v1"

// PublicationEntry хранит служебную отметку отдельно от записей .inp.
const PublicationEntry = "foliowake-publication.info"

const MaxPublicationBytes = 64

// Write сохраняет поток записей в INPX. Публикация готового файла выполняется вызывающей стороной.
func Write(ctx context.Context, out io.Writer, archiveRoot, name string, enumerate func(func(source.Entry) error) error) error {
	return write(ctx, out, archiveRoot, name, "", enumerate)
}

// WriteManaged сохраняет данные и признак версии публикации в одном архиве.
func WriteManaged(ctx context.Context, out io.Writer, archiveRoot, name, stamp string, enumerate func(func(source.Entry) error) error) error {
	if len(stamp) == 0 || len(stamp) > MaxPublicationBytes {
		return fmt.Errorf("некорректная длина отметки публикации INPX")
	}
	return write(ctx, out, archiveRoot, name, stamp, enumerate)
}

func write(ctx context.Context, out io.Writer, archiveRoot, name, stamp string, enumerate func(func(source.Entry) error) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(archiveRoot) == "" || strings.TrimSpace(name) == "" || enumerate == nil {
		return fmt.Errorf("для записи INPX нужны корень, имя и записи каталога")
	}
	root, err := filepath.Abs(archiveRoot)
	if err != nil {
		return err
	}
	archive := zip.NewWriter(out)
	if err := archive.SetComment(GeneratedComment); err != nil {
		return err
	}
	rows, err := archive.Create("books.inp")
	if err != nil {
		return err
	}
	limits := New().opts
	count := 0
	size := int64(0)
	allFB2 := true
	if err = enumerate(func(entry source.Entry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if count >= limits.MaxEntries {
			return fmt.Errorf("число записей INPX: %w", source.ErrLimitExceeded)
		}
		record, err := exportRecord(root, entry)
		if err != nil {
			return fmt.Errorf("запись INPX %d: %w", count+1, err)
		}
		if len(record) >= limits.MaxRecordBytes || int64(len(record)) > limits.MaxIndexBytes-size {
			return fmt.Errorf("размер INPX: %w", source.ErrLimitExceeded)
		}
		count++
		size += int64(len(record))
		allFB2 = allFB2 && source.NormalizeFormat(entry.Format) == "fb2"
		_, err = io.WriteString(rows, record)
		return err
	}); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	collectionType := "1"
	if count > 0 && allFB2 {
		collectionType = "0"
	}
	name = strings.TrimSpace(indexText.Replace(name))
	for _, file := range []struct{ name, text string }{
		{"structure.info", strings.Join(defaultFields, ";") + ";FOLDER;ANNOTATION;PUBLISHER;YEAR;ISBN;SERIESNUMBER;" + looseField + ";SERIESVOLUME;\r\n"},
		{"collection.info", name + "\n" + name + "\n" + collectionType + "\n\n"},
		{"version.info", time.Now().UTC().Format("20060102") + "\n"},
	} {
		part, err := archive.Create(file.name)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(part, file.text); err != nil {
			return err
		}
	}
	if stamp != "" {
		entry, err := archive.Create(PublicationEntry)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(entry, stamp); err != nil {
			return err
		}
	}
	return archive.Close()
}

func exportRecord(root string, entry source.Entry) (string, error) {
	location := entry.Location
	if location.URL != "" || (location.Path == "") == (location.Archive == "") || entry.Size < 0 {
		return "", fmt.Errorf("недопустимое местоположение или размер книги")
	}
	filename, folder, loose := location.Member, "", "0"
	if location.Path != "" {
		if filename != "" {
			return "", fmt.Errorf("у обычного файла не должно быть записи ZIP")
		}
		rel, err := relativeIndexPath(root, location.Path)
		if err != nil {
			return "", err
		}
		filename, folder, loose = path.Base(rel), path.Dir(rel), "1"
		if folder == "." {
			folder = ""
		}
	} else {
		var err error
		folder, err = relativeIndexPath(root, location.Archive)
		if err != nil {
			return "", err
		}
		if !strings.EqualFold(path.Ext(folder), ".zip") {
			return "", fmt.Errorf("архив книги должен иметь расширение ZIP")
		}
		filename, err = source.SafeMember(filename)
		if err != nil {
			return "", err
		}
	}
	if strings.ContainsAny(folder, "\x04\r\n") || strings.ContainsAny(filename, "\x04\r\n") {
		return "", fmt.Errorf("в пути книги есть разделитель INPX")
	}
	ext := path.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	if source.NormalizeFormat(ext) != source.NormalizeFormat(entry.Format) || len(ext) < 2 || path.Base(stem) == "." {
		return "", fmt.Errorf("имя файла не соответствует формату книги")
	}
	m := entry.Metadata
	number, date := "0", ""
	if !math.IsNaN(m.SeriesIndex) && !math.IsInf(m.SeriesIndex, 0) {
		number = strconv.FormatFloat(m.SeriesIndex, 'f', -1, 64)
	}
	if entry.Modified != 0 {
		date = time.Unix(entry.Modified, 0).UTC().Format("2006-01-02")
	}
	deleted := "0"
	if entry.IndexDeleted {
		deleted = "1"
	}
	fields := []string{
		indexList(m.Authors, true), indexList(m.Genres, false), m.Title, m.Series, number,
		stem, strconv.FormatInt(entry.Size, 10), entry.LibraryID, deleted, ext[1:], date,
		m.Language, "0", "", folder, m.Description, m.Publisher, m.Year, m.ISBN, m.SeriesNumber, loose, m.SeriesVolume,
	}
	for i, value := range fields {
		fields[i] = indexText.Replace(value)
	}
	return strings.Join(fields, "\x04") + "\x04\r\n", nil
}

func relativeIndexPath(root, filename string) (string, error) {
	if filepath.IsAbs(filename) {
		var err error
		filename, err = filepath.Rel(root, filename)
		if err != nil {
			return "", err
		}
	}
	return source.SafeMember(filepath.ToSlash(filename))
}

func indexList(values []string, author bool) string {
	var items strings.Builder
	for _, value := range values {
		value = strings.ReplaceAll(value, ":", " ")
		if author {
			value = strings.ReplaceAll(value, ",", " ") + ",,"
		}
		items.WriteString(value)
		items.WriteByte(':')
	}
	return items.String()
}
