package cbr

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/nwaples/rardecode/v2"

	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/internal/content"
	"libreshelf/source"
)

const (
	maxZIPDirectory  = 8 << 20
	maxRARDictionary = 32 << 20
)

type pageEntry struct {
	name     string
	sortName string
	zipFile  *zip.File
	rarIndex int
	readCost int64
}

type archive struct {
	file  *os.File
	size  int64
	pages []pageEntry
	info  *pageEntry
}

func (h *Handler) openArchive(ctx context.Context, filename string) (*archive, error) {
	options := h.options
	file, err := content.OpenFile(ctx, filename, options.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	a := &archive{file: file}
	if err = a.index(ctx, options, h.ID() == "cbz"); err != nil {
		file.Close()
		return nil, err
	}
	return a, nil
}

func (a *archive) index(ctx context.Context, options format.Options, zipOnly bool) error {
	info, err := a.file.Stat()
	if err != nil {
		return err
	}
	a.size = info.Size()
	if a.size > options.MaxFileBytes {
		return fmt.Errorf("%w: размер архива комикса", format.ErrLimit)
	}
	var prefix [8]byte
	n, err := a.file.ReadAt(prefix[:], 0)
	if err != nil && err != io.EOF {
		return err
	}
	switch {
	case bytes.HasPrefix(prefix[:n], []byte("PK\x03\x04")), bytes.HasPrefix(prefix[:n], []byte("PK\x05\x06")):
		err = a.indexZIP(ctx, options)
	case bytes.HasPrefix(prefix[:n], []byte("Rar!\x1a\x07\x00")), bytes.HasPrefix(prefix[:n], []byte("Rar!\x1a\x07\x01\x00")):
		if zipOnly {
			return fmt.Errorf("%w: для CBZ ожидается архив ZIP", format.ErrMalformed)
		}
		err = a.indexRAR(ctx, options)
	default:
		return fmt.Errorf("%w: ожидается архив RAR или ZIP", format.ErrMalformed)
	}
	if err != nil {
		return err
	}
	if len(a.pages) == 0 {
		return fmt.Errorf("%w: в архиве нет растровых страниц", format.ErrMalformed)
	}
	if len(a.pages) > min(options.MaxChapters, options.MaxPages) {
		return fmt.Errorf("%w: число страниц комикса", format.ErrLimit)
	}
	slices.SortFunc(a.pages, func(left, right pageEntry) int {
		if result := comparePageNames(left.sortName, right.sortName); result != 0 {
			return result
		}
		return strings.Compare(left.name, right.name)
	})
	return ctx.Err()
}

func (a *archive) indexZIP(ctx context.Context, options format.Options) error {
	input := &zipDirectoryReader{ctx: ctx, file: a.file, remaining: maxZIPDirectory}
	z, err := zip.NewReader(input, a.size)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, format.ErrLimit) || input.limited {
		return fmt.Errorf("%w: каталог ZIP", format.ErrLimit)
	}
	if err != nil {
		return fmt.Errorf("%w: каталог ZIP: %v", format.ErrMalformed, err)
	}
	// После проверки каталога запись читается с отдельным ограничением для страницы.
	input.ready = true
	entries, err := content.ZIPEntries(z.File, options.MaxArchiveEntries)
	if err != nil {
		return err
	}
	for name, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		page := pageEntry{name: name, sortName: strings.ToLower(name), zipFile: entry}
		if isComicInfo(name) && entry.Mode().IsRegular() && entry.Flags&1 == 0 && entry.UncompressedSize64 <= maxComicInfoBytes {
			a.registerInfo(page)
		}
		if !isPage(name) || entry.FileInfo().IsDir() {
			continue
		}
		if !entry.Mode().IsRegular() || entry.Flags&1 != 0 {
			return fmt.Errorf("%w: защищённая или непрямая запись ZIP", format.ErrUnsupported)
		}
		if entry.UncompressedSize64 > uint64(options.MaxResourceBytes) {
			return fmt.Errorf("%w: размер страницы комикса", format.ErrLimit)
		}
		page.readCost = int64(entry.UncompressedSize64)
		a.pages = append(a.pages, page)
	}
	return nil
}

func (a *archive) indexRAR(ctx context.Context, options format.Options) error {
	r, err := a.rar(ctx)
	if err != nil {
		return rarError(ctx, err)
	}
	remaining := options.MaxFileBytes
	names := make(map[string]bool)
	for i := 0; ; i++ {
		header, err := r.Next()
		if err == io.EOF {
			return ctx.Err()
		}
		if err != nil {
			return rarError(ctx, err)
		}
		if i >= options.MaxArchiveEntries || header.UnKnownSize || header.UnPackedSize < 0 || header.UnPackedSize > remaining {
			return fmt.Errorf("%w: число записей или распакованный объём RAR", format.ErrLimit)
		}
		// В сплошном архиве последовательный переход может распаковать предыдущую запись.
		remaining -= header.UnPackedSize
		name, err := source.SafeMember(header.Name)
		if err != nil || len(name) > 1024 || names[name] {
			return fmt.Errorf("%w: недопустимое или повторное имя записи RAR", format.ErrMalformed)
		}
		names[name] = true
		direct := header.Mode().IsRegular() && header.LinkType == 0 && !header.Encrypted && !header.HeaderEncrypted
		page := pageEntry{name: name, sortName: strings.ToLower(name), rarIndex: i, readCost: options.MaxFileBytes - remaining}
		if isComicInfo(name) && direct && header.UnPackedSize <= maxComicInfoBytes {
			a.registerInfo(page)
		}
		if !isPage(name) || header.IsDir {
			continue
		}
		if !direct {
			return fmt.Errorf("%w: защищённая запись или ссылка RAR", format.ErrUnsupported)
		}
		if header.UnPackedSize > options.MaxResourceBytes {
			return fmt.Errorf("%w: размер страницы комикса", format.ErrLimit)
		}
		a.pages = append(a.pages, page)
	}
}

func (a *archive) rar(ctx context.Context) (*rardecode.Reader, error) {
	view := io.NewSectionReader(a.file, 0, a.size)
	return rardecode.NewReader(rarArchiveReader{Reader: content.Reader{Context: ctx, Source: view}, view: view, size: a.size},
		rardecode.MaxDictionarySize(maxRARDictionary))
}

func (a *archive) readMember(ctx context.Context, page pageEntry, limit int64) ([]byte, error) {
	var data []byte
	var err error
	if page.zipFile != nil {
		data, err = content.ZIPRead(ctx, page.zipFile, limit)
	} else {
		var r *rardecode.Reader
		r, err = a.rar(ctx)
		for i := 0; err == nil && i <= page.rarIndex; i++ {
			_, err = r.Next()
		}
		if err == nil {
			data, err = content.ReadAll(ctx, r, limit)
		}
		if err != nil {
			err = rarError(ctx, err)
		}
	}
	return data, err
}

func (a *archive) image(ctx context.Context, page pageEntry, options format.Options) (book.Resource, error) {
	data, err := a.readMember(ctx, page, options.MaxResourceBytes)
	if err != nil {
		return book.Resource{}, err
	}
	resources := content.NewResourceSet(options)
	id, err := resources.AddImage(data)
	return resources.Values[id], err
}

func isPage(name string) bool {
	if strings.HasPrefix(name, "__MACOSX/") || source.IsAppleDouble(name) {
		return false
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif":
		return true
	default:
		return false
	}
}

func rarError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch {
	case errors.Is(err, format.ErrLimit), errors.Is(err, rardecode.ErrDictionaryTooLarge):
		return fmt.Errorf("%w: распаковка RAR", format.ErrLimit)
	case errors.Is(err, rardecode.ErrArchivedFileEncrypted), errors.Is(err, rardecode.ErrArchiveEncrypted),
		errors.Is(err, rardecode.ErrMultiVolume):
		return fmt.Errorf("%w: защищённый или многотомный архив RAR", format.ErrUnsupported)
	default:
		return fmt.Errorf("%w: чтение RAR: %v", format.ErrMalformed, err)
	}
}

type zipDirectoryReader struct {
	ctx       context.Context
	file      *os.File
	remaining int
	ready     bool
	limited   bool
}

func (r *zipDirectoryReader) ReadAt(p []byte, offset int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if !r.ready {
		if len(p) > r.remaining {
			r.limited = true
			return 0, format.ErrLimit
		}
		r.remaining -= len(p)
	}
	return r.file.ReadAt(p, offset)
}

type rarArchiveReader struct {
	content.Reader
	view *io.SectionReader
	size int64
}

func (r rarArchiveReader) Seek(offset int64, whence int) (int64, error) {
	if err := r.Context.Err(); err != nil {
		return 0, err
	}
	position, err := r.view.Seek(offset, whence)
	if err == nil && position > r.size {
		return 0, io.ErrUnexpectedEOF
	}
	return position, err
}

func comparePageNames(left, right string) int {
	for len(left) != 0 && len(right) != 0 {
		a, b := digitPrefix(left), digitPrefix(right)
		if a > 0 && b > 0 {
			numberA, numberB := strings.TrimLeft(left[:a], "0"), strings.TrimLeft(right[:b], "0")
			if diff := cmp.Compare(len(numberA), len(numberB)); diff != 0 {
				return diff
			}
			if diff := strings.Compare(numberA, numberB); diff != 0 {
				return diff
			}
			left, right = left[a:], right[b:]
			continue
		}
		if diff := cmp.Compare(left[0], right[0]); diff != 0 {
			return diff
		}
		left, right = left[1:], right[1:]
	}
	return cmp.Compare(len(left), len(right))
}

func digitPrefix(value string) int {
	n := 0
	for n < len(value) && value[n] >= '0' && value[n] <= '9' {
		n++
	}
	return n
}
