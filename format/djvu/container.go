package djvu

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"libreshelf/format"
	"slices"
)

var errSharedDirectory = fmt.Errorf("%w: требуется проверка общих компонентов DjVu", format.ErrUnsupported)

type directoryDecoder func(io.Reader) ([]byte, error)

func pageCount(ctx context.Context, file io.ReaderAt, size int64, limit, components int, decode directoryDecoder) (int, error) {
	var root [16]byte
	if _, err := file.ReadAt(root[:], 0); err != nil || string(root[:8]) != "AT&TFORM" {
		return 0, format.ErrMalformed
	}
	end := int64(binary.BigEndian.Uint32(root[8:12])) + 12
	if end < 16 || end > size || size-end > 1 {
		return 0, format.ErrMalformed
	}
	switch string(root[12:16]) {
	case "DJVU":
		return 1, checkComponent(ctx, file, 16, end, true, nil)
	case "DJVM":
	default:
		return 0, format.ErrUnsupported
	}
	var dirm [11]byte
	if end < 27 {
		return 0, format.ErrMalformed
	}
	if _, err := file.ReadAt(dirm[:], 16); err != nil || string(dirm[:4]) != "DIRM" {
		return 0, format.ErrMalformed
	}
	if dirm[8]&0x80 == 0 {
		return 0, fmt.Errorf("%w: раздельный DjVu требует чтения дополнительных файлов", format.ErrUnsupported)
	}
	directoryEnd := 24 + int64(binary.BigEndian.Uint32(dirm[4:8]))
	count := int(binary.BigEndian.Uint16(dirm[9:]))
	tableEnd := int64(27 + count*4)
	if count == 0 || directoryEnd > end || directoryEnd < tableEnd {
		return 0, format.ErrMalformed
	}
	if count > components {
		return 0, format.ErrLimit
	}
	offsetData := make([]byte, 4*count)
	if _, err := file.ReadAt(offsetData, 27); err != nil {
		return 0, err
	}
	offsets := make([]int64, count)
	for i := range offsets {
		offsets[i] = int64(binary.BigEndian.Uint32(offsetData[4*i:]))
	}
	var records []directoryEntry
	if decode != nil {
		// djvu-rs pairs DIRM entries with FORMs in physical order.
		if dirm[8] != 0x81 || !slices.IsSorted(offsets) {
			return 0, format.ErrUnsupported
		}
		compressed := directoryEnd - tableEnd
		if compressed < 2 {
			return 0, format.ErrMalformed
		}
		if compressed > directoryLimit {
			return 0, format.ErrLimit
		}
		raw, err := decode(io.NewSectionReader(file, tableEnd, compressed))
		if err != nil {
			return 0, err
		}
		records, err = readDirectory(raw, count)
		if err != nil {
			return 0, err
		}
	} else {
		slices.Sort(offsets)
	}
	return checkBundle(ctx, file, directoryEnd, end, offsets, records, limit)
}

const directoryLimit = 4 << 20

type directoryEntry struct {
	id   string
	size int64
	kind byte
}

func readDirectory(raw []byte, count int) ([]directoryEntry, error) {
	if len(raw) < 4*count || len(raw) > directoryLimit {
		return nil, format.ErrMalformed
	}
	flags, names := raw[3*count:4*count], raw[4*count:]
	seen := make(map[string]bool, count)
	entries := make([]directoryEntry, count)
	sharedAnnotation := false
	for i, flags := range flags {
		id, rest, ok := bytes.Cut(names, []byte{0})
		if !ok || !componentID(id) || seen[string(id)] {
			return nil, format.ErrMalformed
		}
		seen[string(id)] = true
		names = rest
		if flags&0x80 != 0 {
			name, rest, ok := bytes.Cut(names, []byte{0})
			if !ok || !componentID(name) {
				return nil, format.ErrMalformed
			}
			names = rest
		}
		if flags&0x40 != 0 {
			_, rest, ok := bytes.Cut(names, []byte{0})
			if !ok {
				return nil, format.ErrMalformed
			}
			names = rest
		}
		kind := flags & 0x3f
		if kind > 3 || kind == 3 && sharedAnnotation {
			return nil, format.ErrMalformed
		}
		sharedAnnotation = sharedAnnotation || kind == 3
		size := int64(raw[3*i])<<16 | int64(raw[3*i+1])<<8 | int64(raw[3*i+2])
		entries[i] = directoryEntry{id: string(id), size: size, kind: kind}
	}
	if len(names) != 0 {
		return nil, format.ErrMalformed
	}
	return entries, nil
}

func componentID(id []byte) bool {
	if len(id) == 0 || len(id) > 255 || string(id) == "." || string(id) == ".." {
		return false
	}
	for _, b := range id {
		if !(b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b == '.' || b == '_' || b == '-') {
			return false
		}
	}
	return true
}

func checkBundle(ctx context.Context, file io.ReaderAt, directoryEnd, end int64, offsets []int64, records []directoryEntry, limit int) (int, error) {
	var pages int
	var form [12]byte
	previousEnd := directoryEnd
	globalBookmark := false
	internal := make(map[string]bool)
	for _, record := range records {
		if record.kind == 0 || record.kind == 3 {
			internal[record.id] = true
		}
	}
	include := func(id string) error {
		if records == nil {
			return errSharedDirectory
		}
		if !internal[id] {
			return fmt.Errorf("%w: общий компонент DjVu отсутствует внутри файла", format.ErrUnsupported)
		}
		return nil
	}
	for i, offset := range offsets {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if offset < previousEnd || offset > end-12 {
			return 0, format.ErrMalformed
		}
		if records != nil && offset != previousEnd+(previousEnd%2) {
			bookmark := previousEnd + previousEnd%2
			if globalBookmark || !validBookmarkGap(file, bookmark, offset) {
				return 0, format.ErrMalformed
			}
			globalBookmark = true
		}
		if _, err := file.ReadAt(form[:], offset); err != nil || string(form[:4]) != "FORM" {
			return 0, format.ErrMalformed
		}
		formEnd := offset + 8 + int64(binary.BigEndian.Uint32(form[4:8]))
		if formEnd < offset+12 || formEnd > end {
			return 0, format.ErrMalformed
		}
		kind := string(form[8:12])
		if records != nil {
			record := records[i]
			expected := [...]string{"DJVI", "DJVU", "THUM", "DJVI"}
			if record.size != formEnd-offset || kind != expected[record.kind] {
				return 0, format.ErrMalformed
			}
		}
		switch kind {
		case "DJVU":
			pages++
			if pages > limit {
				return 0, format.ErrLimit
			}
			if err := checkComponent(ctx, file, offset+12, formEnd, true, include); err != nil {
				return 0, err
			}
		case "DJVI", "THUM":
			if records == nil {
				return 0, errSharedDirectory
			}
			if err := checkComponent(ctx, file, offset+12, formEnd, false, nil); err != nil {
				return 0, err
			}
		default:
			return 0, format.ErrUnsupported
		}
		previousEnd = formEnd
	}
	if pages == 0 || records != nil && end != previousEnd && end != previousEnd+previousEnd%2 {
		return 0, format.ErrMalformed
	}
	return pages, nil
}

func validBookmarkGap(file io.ReaderAt, start, end int64) bool {
	var chunk [8]byte
	if end-start < 8 {
		return false
	}
	if _, err := file.ReadAt(chunk[:], start); err != nil || string(chunk[:4]) != "NAVM" {
		return false
	}
	size := int64(binary.BigEndian.Uint32(chunk[4:]))
	return start+8+size+size%2 == end
}

func checkComponent(ctx context.Context, file io.ReaderAt, offset, end int64, page bool, include func(string) error) error {
	var chunk [8]byte
	var found bool
	for offset < end {
		if err := ctx.Err(); err != nil {
			return err
		}
		if end-offset < 8 {
			return format.ErrMalformed
		}
		if _, err := file.ReadAt(chunk[:], offset); err != nil {
			return err
		}
		length := int64(binary.BigEndian.Uint32(chunk[4:]))
		start := offset + 8
		if length > end-start {
			return format.ErrMalformed
		}
		switch string(chunk[:4]) {
		case "FORM", "DIRM", "NDIR":
			return format.ErrUnsupported
		case "INCL":
			// shortcut: страницы ссылаются на DJVI напрямую, пока не проверяются цепочки вложенных ссылок.
			if include == nil {
				return fmt.Errorf("%w: DjVu со ссылками на дополнительные компоненты", format.ErrUnsupported)
			}
			if length == 0 || length > 255 {
				return format.ErrMalformed
			}
			var id [255]byte
			if _, err := file.ReadAt(id[:length], start); err != nil {
				return err
			}
			if !componentID(id[:length]) {
				return format.ErrUnsupported
			}
			if err := include(string(id[:length])); err != nil {
				return err
			}
		case "INFO":
			var dimensions [4]byte
			if !page || found || length < 10 {
				return format.ErrMalformed
			}
			if _, err := file.ReadAt(dimensions[:], start); err != nil {
				return err
			}
			width, height := int(binary.BigEndian.Uint16(dimensions[:2])), int(binary.BigEndian.Uint16(dimensions[2:]))
			if width == 0 || height == 0 {
				return format.ErrMalformed
			}
			if width > 8192 || height > 8192 || width*height > 48<<20 {
				return format.ErrLimit
			}
			found = true
		}
		offset = start + length + length%2
	}
	if page && !found {
		return format.ErrMalformed
	}
	return nil
}
