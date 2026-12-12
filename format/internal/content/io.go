// Package content содержит ограниченные операции чтения и безопасное представление публикаций.
package content

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"libreshelf/format"
	"os"
	"path/filepath"
	"strings"
)

// Reader проверяет отмену перед каждым обращением к исходному потоку.
type Reader struct {
	Context context.Context
	Source  io.Reader
}

func (r Reader) Read(p []byte) (int, error) {
	if err := r.Context.Err(); err != nil {
		return 0, err
	}
	if len(p) > 32768 {
		p = p[:32768]
	}
	return r.Source.Read(p)
}

// ReadAll ограничивает размер результата, включая неизвестную длину входного потока.
func ReadAll(ctx context.Context, r io.Reader, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit < 1 {
		return nil, fmt.Errorf("%w: недопустимый предел", format.ErrLimit)
	}
	b, err := io.ReadAll(io.LimitReader(Reader{ctx, r}, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%w: более %d байт", format.ErrLimit, limit)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return b, nil
}

// OpenFile проверяет тип и заявленный размер файла до чтения.
func OpenFile(ctx context.Context, name string, limit int64) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("ожидается обычный файл")
	}
	if info.Size() > limit {
		f.Close()
		return nil, fmt.Errorf("%w: файл содержит %d байт", format.ErrLimit, info.Size())
	}
	return f, nil
}

// ReadFile возвращает содержимое обычного файла в пределах заданного размера.
func ReadFile(ctx context.Context, name string, limit int64) ([]byte, error) {
	f, err := OpenFile(ctx, name, limit)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadAll(ctx, f, limit)
}

// ContentID вычисляет полный идентификатор исходных байтов документа.
func ContentID(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// FileTitle даёт запасное название без расширения и пути каталога.
func FileTitle(name string) string {
	name = filepath.Base(name)
	return strings.TrimSuffix(name, filepath.Ext(name))
}
