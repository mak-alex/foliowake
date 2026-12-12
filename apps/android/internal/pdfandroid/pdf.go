// Package pdfandroid открывает физические страницы PDF средствами Android.
package pdfandroid

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/pdf"
)

// Handler реализует тот же контракт физических страниц, что и настольный обработчик.
type Handler struct {
	options format.Options
	call    func(context.Context, string, any, any) error
}

type pdfRequest struct {
	Path           string `json:"path"`
	DeadlineMillis int64  `json:"deadline_millis"`
	Output         string `json:"output,omitempty"`
	Page           int    `json:"page,omitempty"`
	Count          int    `json:"count,omitempty"`
	DPI            int    `json:"dpi,omitempty"`
	MaxBytes       int64  `json:"max_bytes,omitempty"`
}

func New(options format.Options) *Handler {
	return &Handler{options: options.WithDefaults(), call: mygo.Native("libreshelfPdf").Call}
}

func (*Handler) ID() string           { return "pdf" }
func (*Handler) Extensions() []string { return []string{".pdf"} }
func (*Handler) Capabilities() book.Capabilities {
	return book.Capabilities{FixedLayout: true, Images: true, PageRendering: true}
}

func (h *Handler) Inspect(ctx context.Context, name string) (book.Metadata, error) {
	ctx, cancel := context.WithTimeout(ctx, h.options.PDFTimeout)
	defer cancel()
	path, err := filepath.Abs(name)
	if err != nil {
		return book.Metadata{}, err
	}
	file, err := openBounded(ctx, path, h.options.MaxFileBytes)
	if err != nil {
		return book.Metadata{}, err
	}
	file.Close()
	_, err = h.pageCount(ctx, path)
	return book.Metadata{}, err
}

func (h *Handler) Open(ctx context.Context, name string) (*book.Document, error) {
	readCtx, cancel := context.WithTimeout(ctx, h.options.PDFTimeout)
	defer cancel()
	path, err := filepath.Abs(name)
	if err != nil {
		return nil, err
	}
	file, err := openBounded(readCtx, path, h.options.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	pages, err := h.pageCount(readCtx, path)
	if err != nil {
		return nil, err
	}
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(localReader{readCtx, file}, h.options.MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if size > h.options.MaxFileBytes {
		return nil, format.ErrLimit
	}
	chapters := make([]book.Chapter, 0, pages)
	for page := 1; page <= pages; page++ {
		chapters = append(chapters, book.Chapter{ID: fmt.Sprintf("page-%d", page), Title: fmt.Sprintf("Страница %d", page)})
	}
	if err := readCtx.Err(); err != nil {
		return nil, err
	}
	cancel()
	toc := pdf.ReadOutline(ctx, file, pages)
	capabilities := h.Capabilities()
	capabilities.TOC = len(toc) > 0
	return &book.Document{
		Format: h.ID(), ContentID: fmt.Sprintf("sha256:%x", hash.Sum(nil)),
		Capabilities: capabilities, Chapters: chapters, Pages: pages, TOC: toc,
	}, ctx.Err()
}

// SupportsLocalText показывает наличие системного извлечения текста PDF.
func (h *Handler) SupportsLocalText(ctx context.Context) bool {
	var available bool
	return h.call(ctx, "text_supported", nil, &available) == nil && available
}

// ExtractPageText реализует координатный слой PDF на Android 15 и новее.
func (h *Handler) ExtractPageText(ctx context.Context, name string, page int) (book.PageText, error) {
	pages, err := h.ExtractTextPages(ctx, name, page, 1)
	if err != nil {
		return book.PageText{}, err
	}
	return pages[0], nil
}

func (h *Handler) ExtractTextPages(ctx context.Context, name string, page, count int) ([]book.PageText, error) {
	if page < 1 || count < 1 || count > 8 {
		return nil, errors.New("некорректный диапазон PDF")
	}
	ctx, cancel := context.WithTimeout(ctx, h.options.PDFTimeout)
	defer cancel()
	file, err := openBounded(ctx, name, h.options.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	_ = file.Close()
	deadline, _ := ctx.Deadline()
	var pages []book.PageText
	if err := h.call(ctx, "text", pdfRequest{Path: name, DeadlineMillis: deadline.UnixMilli(), Page: page, Count: count}, &pages); err != nil {
		return nil, err
	}
	if len(pages) != count {
		return nil, errors.New("недоступен запрошенный текст PDF")
	}
	return pages, nil
}

func (h *Handler) pageCount(ctx context.Context, path string) (int, error) {
	deadline, _ := ctx.Deadline()
	var pages int
	if err := h.call(ctx, "pages", pdfRequest{Path: path, DeadlineMillis: deadline.UnixMilli()}, &pages); err != nil {
		return 0, err
	}
	if pages < 1 {
		return 0, fmt.Errorf("%w: PDF не сообщает число страниц", format.ErrMalformed)
	}
	if pages > min(h.options.MaxPages, h.options.MaxChapters) {
		return 0, fmt.Errorf("%w: PDF содержит %d страниц", format.ErrLimit, pages)
	}
	return pages, nil
}

// RenderPage возвращает PNG физической страницы, нумеруемой с единицы.
func (h *Handler) RenderPage(ctx context.Context, name string, page, dpi int) ([]byte, string, error) {
	if page < 1 || page > min(h.options.MaxPages, h.options.MaxChapters) {
		return nil, "", errors.New("номер страницы PDF вне допустимого диапазона")
	}
	if dpi == 0 {
		dpi = 120
	}
	if dpi < 16 || dpi > 600 {
		return nil, "", errors.New("DPI PDF должен находиться в диапазоне 16–600")
	}
	ctx, cancel := context.WithTimeout(ctx, h.options.PDFTimeout)
	defer cancel()
	path, err := filepath.Abs(name)
	if err != nil {
		return nil, "", err
	}
	file, err := openBounded(ctx, path, h.options.MaxFileBytes)
	if err != nil {
		return nil, "", err
	}
	file.Close()
	output, err := os.CreateTemp(filepath.Dir(path), ".page-android-*")
	if err != nil {
		return nil, "", err
	}
	defer os.Remove(output.Name())
	defer output.Close()
	deadline, _ := ctx.Deadline()
	err = h.call(ctx, "render", pdfRequest{
		Path: path, DeadlineMillis: deadline.UnixMilli(), Output: output.Name(),
		Page: page, DPI: dpi, MaxBytes: h.options.MaxResourceBytes,
	}, nil)
	if err != nil {
		return nil, "", err
	}
	data, err := io.ReadAll(io.LimitReader(localReader{ctx, output}, h.options.MaxResourceBytes+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > h.options.MaxResourceBytes {
		return nil, "", format.ErrLimit
	}
	if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
		return nil, "", fmt.Errorf("%w: Android вернул некорректный PNG", format.ErrMalformed)
	}
	return data, "image/png", ctx.Err()
}

func openBounded(ctx context.Context, path string, limit int64) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil {
		switch {
		case !info.Mode().IsRegular():
			err = errors.New("ожидается обычный файл PDF")
		case info.Size() > limit:
			err = format.ErrLimit
		}
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

type localReader struct {
	context context.Context
	reader  io.Reader
}

func (r localReader) Read(p []byte) (int, error) {
	if err := r.context.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
