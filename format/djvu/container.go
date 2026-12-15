package djvu

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"libreshelf/format"
	"slices"
)

func pageCount(ctx context.Context, file io.ReaderAt, size int64, limit, components int) (int, error) {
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
		return 1, pageInfo(ctx, file, 16, end)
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
	if count == 0 || directoryEnd > end || directoryEnd < int64(27+count*4) {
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
	slices.Sort(offsets)
	var pages int
	var form [12]byte
	previousEnd := directoryEnd
	for _, offset := range offsets {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if offset < previousEnd || offset > end-12 {
			return 0, format.ErrMalformed
		}
		if _, err := file.ReadAt(form[:], offset); err != nil || string(form[:4]) != "FORM" {
			return 0, format.ErrMalformed
		}
		formEnd := offset + 8 + int64(binary.BigEndian.Uint32(form[4:8]))
		if formEnd < offset+12 || formEnd > end {
			return 0, format.ErrMalformed
		}
		switch string(form[8:12]) {
		case "DJVU":
			pages++
			if pages > limit {
				return 0, format.ErrLimit
			}
			if err := pageInfo(ctx, file, offset+12, formEnd); err != nil {
				return 0, err
			}
		default:
			return 0, fmt.Errorf("%w: DjVu с общими компонентами", format.ErrUnsupported)
		}
		previousEnd = formEnd
	}
	if pages == 0 {
		return 0, format.ErrMalformed
	}
	return pages, nil
}

func pageInfo(ctx context.Context, file io.ReaderAt, offset, end int64) error {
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
		case "INCL":
			// shortcut: независимые страницы, пока не проверяются имена общих компонентов DIRM.
			return fmt.Errorf("%w: DjVu со ссылками на общие компоненты", format.ErrUnsupported)
		case "INFO":
			var dimensions [4]byte
			if found || length < 10 {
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
	if !found {
		return format.ErrMalformed
	}
	return nil
}
