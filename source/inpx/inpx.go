// Package inpx читает и записывает каталог без распаковки архивов книг.
package inpx

import (
	"archive/zip"
	"bufio"
	"context"
	"fmt"
	"io"
	"libreshelf/book"
	"libreshelf/source"
	"math"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Options задаёт пределы числа строк, размера строки и распакованного индекса.
type Options struct {
	MaxEntries      int
	MaxRecordBytes  int
	MaxIndexBytes   int64
	MaxIndexMembers int
}

// Provider реализует потоковый источник INPX.
type Provider struct{ opts Options }

// New создаёт обработчик; пределы по умолчанию допускают крупную домашнюю библиотеку.
func New(options ...Options) *Provider {
	var opts Options
	if len(options) != 0 {
		opts = options[0]
	}
	if opts.MaxEntries <= 0 {
		opts.MaxEntries = 10000000
	}
	if opts.MaxRecordBytes <= 0 {
		opts.MaxRecordBytes = 1 << 20
	}
	if opts.MaxIndexBytes <= 0 {
		opts.MaxIndexBytes = 2 << 30
	}
	if opts.MaxIndexMembers <= 0 {
		opts.MaxIndexMembers = 100000
	}
	return &Provider{opts: opts}
}

// Kind возвращает тип конфигурации обработчика.
func (p *Provider) Kind() string { return "inpx" }

var defaultFields = []string{"AUTHOR", "GENRE", "TITLE", "SERIES", "SERNO", "FILE", "SIZE", "LIBID", "DEL", "EXT", "DATE", "LANG", "LIBRATE", "KEYWORDS"}

const looseField = "FOLIOWAKE_LOOSE"

// Scan сохраняет удалённые записи независимо от IncludeDeleted: этот флаг задаёт политику отображения.
func (p *Provider) Scan(ctx context.Context, def source.Definition, yield func(source.Entry) error) error {
	if yield == nil {
		return fmt.Errorf("не задан приёмник записей")
	}
	return p.ScanFrom(ctx, def, source.ScanCursor{}, func(entry source.Entry, _ source.ScanCursor) error {
		return yield(entry)
	})
}

// ScanFrom декодирует записи после позиции подтверждённой порции того же INPX.
func (p *Provider) ScanFrom(ctx context.Context, def source.Definition, cursor source.ScanCursor, yield func(source.Entry, source.ScanCursor) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if yield == nil {
		return fmt.Errorf("не задан приёмник записей")
	}
	if strings.TrimSpace(def.Path) == "" {
		return fmt.Errorf("не задан путь INPX")
	}
	filename, err := filepath.Abs(def.Path)
	if err != nil {
		return err
	}
	zr, err := zip.OpenReader(filename)
	if err != nil {
		return fmt.Errorf("открытие INPX: %w", err)
	}
	defer zr.Close()
	if len(zr.File) > p.opts.MaxIndexMembers {
		return fmt.Errorf("каталог INPX: %w", source.ErrLimitExceeded)
	}
	fields := append([]string(nil), defaultFields...)
	var inputs []*zip.File
	var total uint64
	structureFound := false
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := source.SafeMember(f.Name); err != nil {
			return err
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if strings.EqualFold(path.Base(f.Name), "structure.info") {
			if structureFound {
				return fmt.Errorf("INPX содержит несколько structure.info")
			}
			structureFound = true
			fields, err = readStructure(ctx, f)
			if err != nil {
				return err
			}
		}
		if strings.EqualFold(path.Ext(f.Name), ".inp") {
			if f.UncompressedSize64 > uint64(p.opts.MaxIndexBytes)-total {
				return fmt.Errorf("размер INPX: %w", source.ErrLimitExceeded)
			}
			total += f.UncompressedSize64
			inputs = append(inputs, f)
		}
	}
	if len(inputs) == 0 {
		return fmt.Errorf("INPX не содержит файлов .inp")
	}
	fieldIndex := make(map[string]int, len(fields))
	for i, name := range fields {
		if _, exists := fieldIndex[name]; exists {
			return fmt.Errorf("повторяющееся поле INPX %q", name)
		}
		fieldIndex[name] = i
	}
	for _, required := range []string{"FILE", "TITLE"} {
		if _, ok := fieldIndex[required]; !ok {
			return fmt.Errorf("структура INPX не содержит %s", required)
		}
	}
	archiveRoot := def.ArchiveRoot
	if archiveRoot == "" {
		archiveRoot = filepath.Dir(filename)
	}
	archiveRoot, err = filepath.Abs(archiveRoot)
	if err != nil {
		return err
	}
	sort.Slice(inputs, func(i, j int) bool { return inputs[i].Name < inputs[j].Name })
	sourceID := source.SourceID(def, p.Kind())
	if cursor.Member < 0 || cursor.Member >= len(inputs) || cursor.Line < 0 || cursor.Entries < 0 || cursor.Entries > p.opts.MaxEntries {
		return fmt.Errorf("недопустимая сохранённая позиция INPX")
	}
	for cursor.Member < len(inputs) {
		if err := ctx.Err(); err != nil {
			return err
		}
		err = p.scanMember(ctx, inputs[cursor.Member], fieldIndex, archiveRoot, sourceID, &cursor, yield)
		if err != nil {
			return err
		}
		cursor.Member++
		cursor.Line = 0
	}
	return ctx.Err()
}

func readStructure(ctx context.Context, f *zip.File) ([]string, error) {
	if f.UncompressedSize64 > 64<<10 {
		return nil, fmt.Errorf("structure.info: %w", source.ErrLimitExceeded)
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(source.LimitReadCloser(ctx, r, 64<<10))
	if err != nil {
		return nil, err
	}
	text := strings.TrimPrefix(string(b), "\ufeff")
	parts := strings.FieldsFunc(text, func(r rune) bool { return r == ';' || r == '\x04' || r == '\n' || r == '\r' })
	for i := range parts {
		parts[i] = strings.ToUpper(strings.TrimSpace(parts[i]))
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("structure.info пуст")
	}
	return parts, nil
}

func (p *Provider) scanMember(ctx context.Context, f *zip.File, fields map[string]int, root, sourceID string, cursor *source.ScanCursor, yield func(source.Entry, source.ScanCursor) error) error {
	r, err := f.Open()
	if err != nil {
		return fmt.Errorf("INPX %s: %w", f.Name, err)
	}
	defer r.Close()
	scanner := bufio.NewScanner(source.LimitReadCloser(ctx, r, p.opts.MaxIndexBytes))
	scanner.Buffer(make([]byte, min(64<<10, p.opts.MaxRecordBytes)), p.opts.MaxRecordBytes)
	line := 0
	startLine := cursor.Line
	for scanner.Scan() {
		line++
		if err := ctx.Err(); err != nil {
			return err
		}
		if line <= startLine {
			continue
		}
		text := strings.TrimSuffix(scanner.Text(), "\r")
		if line == 1 {
			text = strings.TrimPrefix(text, "\ufeff")
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		if cursor.Entries >= p.opts.MaxEntries {
			return fmt.Errorf("число записей INPX: %w", source.ErrLimitExceeded)
		}
		entry, err := parseRecord(text, fields, f.Name, root, sourceID)
		if err != nil {
			return fmt.Errorf("INPX %s, строка %d: %w", f.Name, line, err)
		}
		cursor.Entries++
		cursor.Line = line
		if err := yield(entry, *cursor); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("INPX %s, строка %d: %w", f.Name, line+1, err)
	}
	return ctx.Err()
}

func parseRecord(text string, fields map[string]int, inp, root, sourceID string) (source.Entry, error) {
	parts := strings.Split(text, "\x04")
	raw := func(name string) string {
		i, ok := fields[name]
		if !ok || i >= len(parts) {
			return ""
		}
		return parts[i]
	}
	get := func(name string) string { return strings.TrimSpace(raw(name)) }
	if len(parts) <= fields["FILE"] || len(parts) <= fields["TITLE"] {
		return source.Entry{}, fmt.Errorf("неполная запись")
	}
	storage := get(looseField)
	member := get("FILE")
	if storage != "" {
		member = raw("FILE")
	}
	if member == "" {
		return source.Entry{}, fmt.Errorf("пустое имя файла книги")
	}
	ext := source.NormalizeFormat(get("EXT"))
	if ext == "" {
		ext = source.NormalizeFormat(path.Ext(member))
	}
	if ext == "" {
		return source.Entry{}, fmt.Errorf("не указан формат книги")
	}
	if storage != "" {
		if storage != "0" && storage != "1" || raw("EXT") == "" {
			return source.Entry{}, fmt.Errorf("неверное размещение файла INPX")
		}
		member += "." + raw("EXT")
	} else if !strings.EqualFold(path.Ext(member), "."+ext) {
		member += "." + ext
	}
	member, err := source.SafeMember(member)
	if err != nil {
		return source.Entry{}, err
	}
	archive := ""
	var location source.Locator
	if storage == "1" {
		if folder := raw("FOLDER"); folder != "" {
			folder, err = source.SafeMember(folder)
			if err != nil {
				return source.Entry{}, err
			}
			member = path.Join(folder, member)
		}
		location.Path, err = source.JoinUnder(root, member)
	} else {
		archive = get("FOLDER")
		if storage == "0" {
			archive = raw("FOLDER")
		}
		if archive == "" {
			archive = strings.TrimSuffix(inp, path.Ext(inp)) + ".zip"
		}
		if strings.EqualFold(path.Ext(archive), ".inp") {
			archive = strings.TrimSuffix(archive, path.Ext(archive)) + ".zip"
		}
		if path.Ext(archive) == "" {
			archive += ".zip"
		}
		archive, err = source.SafeMember(archive)
		if err != nil {
			return source.Entry{}, err
		}
		location.Archive, err = source.JoinUnder(root, archive)
		location.Member = member
	}
	if err != nil {
		return source.Entry{}, err
	}
	var size int64
	if value := get("SIZE"); value != "" {
		size, err = strconv.ParseInt(value, 10, 64)
		if err != nil || size < 0 {
			return source.Entry{}, fmt.Errorf("неверный размер книги %q", value)
		}
	}
	libraryID := get("LIBID")
	locationKey := source.StableKey(archive, member)
	key := "id:" + libraryID + ":" + locationKey
	if libraryID == "" || libraryID == "0" {
		key = "location:" + locationKey
	}
	title := get("TITLE")
	if title == "" {
		title = strings.TrimSuffix(path.Base(member), path.Ext(member))
	}
	deleted := strings.ToLower(get("DEL"))
	entry := source.Entry{
		Key: key, LibraryID: libraryID, SourceID: sourceID, Location: location,
		Format: ext, Size: size, Availability: "unknown",
		IndexDeleted: deleted != "" && deleted != "0" && deleted != "false" && deleted != "no",
		Metadata: book.Metadata{
			Title: title, Authors: authors(get("AUTHOR")), Genres: colonList(get("GENRE")),
			Language: strings.ToLower(strings.ReplaceAll(get("LANG"), "_", "-")), Series: get("SERIES"),
			SeriesNumber: get("SERIESNUMBER"), Description: get("ANNOTATION"), Publisher: get("PUBLISHER"),
			Year: get("YEAR"), ISBN: get("ISBN"),
		},
	}
	entry.Metadata.SeriesVolume, _ = book.NormalizeSeriesVolume(get("SERIESVOLUME"))
	if n, err := strconv.ParseFloat(strings.ReplaceAll(get("SERNO"), ",", "."), 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
		entry.Metadata.SeriesIndex = n
	}
	if date, err := time.Parse("2006-01-02", get("DATE")); err == nil {
		entry.Modified = date.Unix()
	}
	return entry, nil
}

func colonList(value string) []string {
	var result []string
	for _, part := range strings.Split(value, ":") {
		if part = strings.TrimSpace(part); part != "" {
			result = append(result, part)
		}
	}
	return result
}

func authors(value string) []string {
	result := colonList(value)
	for i, name := range result {
		var parts []string
		for _, part := range strings.Split(name, ",") {
			if part = strings.TrimSpace(part); part != "" {
				parts = append(parts, part)
			}
		}
		result[i] = strings.Join(parts, " ")
	}
	return result
}
