package content

import (
	"archive/zip"
	"context"
	"fmt"
	"libreshelf/format"
	"path"
	"strings"
)

// ZIPEntries отклоняет неоднозначные имена и обход родительского каталога.
func ZIPEntries(files []*zip.File, maxEntries int) (map[string]*zip.File, error) {
	if len(files) > maxEntries {
		return nil, fmt.Errorf("%w: число записей ZIP", format.ErrLimit)
	}
	result := make(map[string]*zip.File, len(files))
	for _, f := range files {
		name := strings.TrimSuffix(f.Name, "/")
		if name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\\x00") || strings.Contains(strings.Split(name, "/")[0], ":") {
			return nil, fmt.Errorf("%w: небезопасное имя ZIP %q", format.ErrMalformed, f.Name)
		}
		for _, p := range strings.Split(name, "/") {
			if p == ".." {
				return nil, fmt.Errorf("%w: обход каталога ZIP", format.ErrMalformed)
			}
		}
		clean := path.Clean(name)
		if clean == "." {
			return nil, fmt.Errorf("%w: пустое имя ZIP", format.ErrMalformed)
		}
		if _, ok := result[clean]; ok {
			return nil, fmt.Errorf("%w: повторное имя ZIP %q", format.ErrMalformed, clean)
		}
		result[clean] = f
	}
	return result, nil
}

// ZIPRead ограничивает как заявленный, так и фактически распакованный размер.
func ZIPRead(ctx context.Context, f *zip.File, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f == nil {
		return nil, fmt.Errorf("%w: запись ZIP отсутствует", format.ErrMalformed)
	}
	if !f.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: запись ZIP не является обычным файлом", format.ErrMalformed)
	}
	if f.UncompressedSize64 > uint64(limit) {
		return nil, fmt.Errorf("%w: размер записи ZIP", format.ErrLimit)
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return ReadAll(ctx, r, limit)
}
