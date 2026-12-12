// Package cbr открывает комиксы с растровыми страницами в контейнере RAR или ZIP.
package cbr

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"

	_ "golang.org/x/image/webp"

	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/internal/content"
)

type Handler struct{ options format.Options }

func New(options format.Options) *Handler { return &Handler{options: options.WithDefaults()} }
func (*Handler) ID() string               { return "cbr" }
func (*Handler) Extensions() []string     { return []string{".cbr"} }
func (*Handler) Capabilities() book.Capabilities {
	return book.Capabilities{Metadata: true, Images: true, FixedLayout: true, PageRendering: true}
}

func (h *Handler) Inspect(ctx context.Context, name string) (book.Metadata, error) {
	a, err := openArchive(ctx, name, h.options)
	if err != nil {
		return book.Metadata{}, err
	}
	defer a.file.Close()
	return book.Metadata{Title: content.FileTitle(name)}, ctx.Err()
}

// InspectWithCover извлекает первую страницу без вычисления идентификатора всего архива.
func (h *Handler) InspectWithCover(ctx context.Context, name string, limit int64) (book.Metadata, book.Resource, error) {
	a, err := openArchive(ctx, name, h.options)
	if err != nil {
		return book.Metadata{}, book.Resource{}, err
	}
	defer a.file.Close()
	opts := h.options
	if limit > 0 {
		opts.MaxResourceBytes = min(opts.MaxResourceBytes, limit)
	}
	cover, _ := a.image(ctx, a.pages[0], opts)
	return book.Metadata{Title: content.FileTitle(name), CoverID: cover.ID}, cover, ctx.Err()
}

func (h *Handler) Open(ctx context.Context, name string) (*book.Document, error) {
	a, err := openArchive(ctx, name, h.options)
	if err != nil {
		return nil, err
	}
	defer a.file.Close()
	digest := sha256.New()
	n, err := io.Copy(digest, content.Reader{Context: ctx, Source: io.NewSectionReader(a.file, 0, a.size)})
	if err != nil || ctx.Err() != nil {
		return nil, errors.Join(err, ctx.Err())
	}
	if n != a.size {
		return nil, fmt.Errorf("%w: размер архива изменился", format.ErrMalformed)
	}
	doc := &book.Document{
		Metadata: book.Metadata{Title: content.FileTitle(name)}, Format: h.ID(),
		ContentID: fmt.Sprintf("sha256:%x", digest.Sum(nil)), Capabilities: h.Capabilities(),
		Pages: len(a.pages), Chapters: make([]book.Chapter, len(a.pages)),
	}
	for i := range doc.Chapters {
		doc.Chapters[i] = book.Chapter{ID: fmt.Sprintf("page-%d", i+1), Title: fmt.Sprintf("Страница %d", i+1)}
	}
	cover, err := a.image(ctx, a.pages[0], h.options)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		doc.Warnings = []string{"Первая страница комикса недоступна как обложка."}
	} else {
		doc.Metadata.CoverID = cover.ID
		doc.Resources = map[string]book.Resource{cover.ID: cover}
	}
	return doc, nil
}

func (h *Handler) RenderPage(ctx context.Context, name string, number, _ int) ([]byte, string, error) {
	if number < 1 {
		return nil, "", errors.New("номер страницы комикса должен быть положительным")
	}
	a, err := openArchive(ctx, name, h.options)
	if err != nil {
		return nil, "", err
	}
	defer a.file.Close()
	if number > len(a.pages) {
		return nil, "", errors.New("страница комикса отсутствует")
	}
	page, err := a.image(ctx, a.pages[number-1], h.options)
	return page.Data, page.MIME, err
}
