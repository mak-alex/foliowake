// Package files перечисляет локальные публикации и записи ZIP без извлечения их содержимого.
package files

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"libreshelf/book"
	"libreshelf/source"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Options ограничивает количество файлов и записей каждого архива.
type Options struct {
	MaxEntries        int
	MaxArchiveEntries int
	MaxVisited        int
	MaxDepth          int
}

// Provider реализует источник files, не требующий предварительного индекса.
type Provider struct{ opts Options }

// New создаёт обработчик с конечными пределами обхода.
func New(options ...Options) *Provider {
	var opts Options
	if len(options) != 0 {
		opts = options[0]
	}
	if opts.MaxEntries <= 0 {
		opts.MaxEntries = 1000000
	}
	if opts.MaxArchiveEntries <= 0 {
		opts.MaxArchiveEntries = 100000
	}
	if opts.MaxVisited <= 0 {
		opts.MaxVisited = 2000000
	}
	if opts.MaxDepth <= 0 {
		opts.MaxDepth = 128
	}
	return &Provider{opts: opts}
}

// Kind возвращает имя типа источника.
func (p *Provider) Kind() string { return "files" }

var defaultExtensions = []string{"fb2", "epub", "pdf", "txt", "text", "md", "html", "htm", "rtf", "mobi", "azw", "prc", "azw3", "kf8", "djvu", "djv", "cbz", "cbr"}

// SelectedFormats определяет форматы, наблюдаемые при обходе и последующей сверке.
func SelectedFormats(def source.Definition) []string {
	configured := def.Extensions
	if len(configured) == 0 {
		configured = defaultExtensions
	}
	formats := make([]string, len(configured))
	for i, ext := range configured {
		formats[i] = source.NormalizeFormat(ext)
	}
	return formats
}

// Scan потоково перечисляет обычные файлы; символьные ссылки внутри дерева не обходятся.
func (p *Provider) Scan(ctx context.Context, def source.Definition, yield func(source.Entry) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if yield == nil {
		return fmt.Errorf("не задан приёмник записей")
	}
	if strings.TrimSpace(def.Path) == "" {
		return fmt.Errorf("не задан путь локального источника")
	}
	root, err := filepath.Abs(def.Path)
	if err != nil {
		return err
	}
	st, err := os.Stat(root)
	if err != nil {
		return err
	}
	if !st.IsDir() && !st.Mode().IsRegular() {
		return fmt.Errorf("источник должен быть файлом или каталогом")
	}
	extensions := make(map[string]bool)
	for _, format := range SelectedFormats(def) {
		extensions[format] = true
	}
	sourceID := source.SourceID(def, p.Kind())
	base := root
	if !st.IsDir() {
		base = filepath.Dir(root)
	}
	baseName := filepath.Base(base)
	comicAliases := book.CompileComicSeriesAliases(def.ComicSeriesAliases)
	count := 0
	emit := func(entry source.Entry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if count >= p.opts.MaxEntries {
			return fmt.Errorf("количество публикаций: %w", source.ErrLimitExceeded)
		}
		count++
		return yield(entry)
	}
	visit := func(filename string, info fs.FileInfo) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(base, filename)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		ext := source.NormalizeFormat(filepath.Ext(filename))
		if ext == "zip" {
			return p.scanZIP(ctx, sourceID, filename, rel, path.Join(baseName, path.Dir(rel)), extensions, comicAliases, emit)
		}
		if !extensions[ext] {
			return nil
		}
		metadata, ambiguity := scannedMetadata(ext, info.Name(), rel, baseName, comicAliases)
		return emit(source.Entry{
			Key: "file:" + rel, SourceID: sourceID, Location: source.Locator{Path: filename},
			Format: ext, Size: info.Size(), Modified: info.ModTime().Unix(),
			Revision: fmt.Sprintf("%d:%s", info.ModTime().UnixNano(), fileRevision(info)),
			Metadata: metadata, ComicAmbiguity: ambiguity,
			Availability: "present",
		})
	}
	if !st.IsDir() {
		return visit(root, st)
	}
	visited := 0
	var walk func(string, int) error
	walk = func(directory string, depth int) error {
		if depth > p.opts.MaxDepth {
			return fmt.Errorf("глубина дерева: %w", source.ErrLimitExceeded)
		}
		dir, err := os.Open(directory)
		if err != nil {
			return err
		}
		defer dir.Close()
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			batch, readErr := dir.ReadDir(128)
			for _, d := range batch {
				if err := ctx.Err(); err != nil {
					return err
				}
				visited++
				if visited > p.opts.MaxVisited {
					return fmt.Errorf("обход файлов: %w", source.ErrLimitExceeded)
				}
				if d.Type()&os.ModeSymlink != 0 {
					continue
				}
				filename := filepath.Join(directory, d.Name())
				if d.IsDir() {
					if def.Recursive {
						if err := walk(filename, depth+1); err != nil {
							return err
						}
					}
					continue
				}
				if !d.Type().IsRegular() || source.IsAppleDouble(d.Name()) {
					continue
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				if err := visit(filename, info); err != nil {
					return err
				}
			}
			if readErr == io.EOF {
				return nil
			}
			if readErr != nil {
				return readErr
			}
		}
	}
	return walk(root, 0)
}

// ZIPMemberKey сохраняет идентичность записи при перемещении корня источника.
func ZIPMemberKey(relativeArchive, member string) string {
	return "zip:" + relativeArchive + "\x00" + member
}

func (p *Provider) scanZIP(ctx context.Context, sourceID, filename, rel, dir string, extensions map[string]bool, comicAliases map[string]string, yield func(source.Entry) error) error {
	zr, err := zip.OpenReader(filename)
	if err != nil {
		return fmt.Errorf("архив %s: %w", rel, err)
	}
	defer zr.Close()
	if len(zr.File) > p.opts.MaxArchiveEntries {
		return fmt.Errorf("каталог ZIP: %w", source.ErrLimitExceeded)
	}
	seen := make(map[string]bool, len(zr.File))
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, err := source.SafeMember(f.Name)
		if err != nil {
			return err
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if seen[name] {
			return fmt.Errorf("повторяющееся имя записи ZIP %q", name)
		}
		seen[name] = true
		if f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		ext := source.NormalizeFormat(path.Ext(name))
		if !extensions[ext] {
			continue
		}
		if f.UncompressedSize64 > uint64(^uint64(0)>>1) {
			return source.ErrLimitExceeded
		}
		metadata, ambiguity := scannedMetadata(ext, path.Base(name), name, dir, comicAliases)
		entry := source.Entry{
			Key: ZIPMemberKey(rel, name), SourceID: sourceID,
			Location: source.Locator{Archive: filename, Member: name}, Format: ext,
			Size: int64(f.UncompressedSize64), Modified: f.Modified.Unix(), CRC32: f.CRC32,
			Metadata: metadata, ComicAmbiguity: ambiguity,
			Availability: "present",
		}
		if err := yield(entry); err != nil {
			return err
		}
	}
	return nil
}

func scannedMetadata(format, name, relative, root string, comicAliases map[string]string) (book.Metadata, *book.ComicFilenameAmbiguity) {
	title := strings.TrimSuffix(name, path.Ext(name))
	if format == "cbr" || format == "cbz" {
		return inspectComicPath(title, relative, root, comicAliases)
	}
	return book.Metadata{Title: title}, nil
}

func inspectComicPath(title, relative, root string, aliases map[string]string) (book.Metadata, *book.ComicFilenameAmbiguity) {
	dir := path.Join(root, path.Dir(relative))
	return book.InspectComicFilename(title, aliases, path.Base(dir), path.Base(path.Dir(dir)))
}

// IndexedComicMetadata применяет те же правила к сохранённому локатору без чтения книги.
func IndexedComicMetadata(root string, directory, recursive bool, loc source.Locator, aliases map[string]string) book.Metadata {
	filename, base := loc.Path, root
	if loc.Archive != "" {
		filename = loc.Archive
	}
	if !directory {
		if filename != root {
			return book.Metadata{}
		}
		base = filepath.Dir(root)
	}
	relative, err := filepath.Rel(base, filename)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return book.Metadata{}
	}
	relative = filepath.ToSlash(relative)
	if !recursive && path.Dir(relative) != "." {
		return book.Metadata{}
	}
	name := filepath.Base(base)
	if loc.Archive != "" {
		name = path.Join(name, path.Dir(relative))
		relative, err = source.SafeMember(loc.Member)
		if err != nil {
			return book.Metadata{}
		}
	}
	title := strings.TrimSuffix(path.Base(relative), path.Ext(relative))
	metadata, _ := inspectComicPath(title, relative, name, aliases)
	return metadata
}
