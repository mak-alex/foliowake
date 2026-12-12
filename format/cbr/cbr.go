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

type Handler struct {
	options format.Options
	id      string
}

func New(options format.Options) *Handler    { return &Handler{options.WithDefaults(), "cbr"} }
func NewCBZ(options format.Options) *Handler { return &Handler{options.WithDefaults(), "cbz"} }
func (h *Handler) ID() string                { return h.id }
func (h *Handler) Extensions() []string      { return []string{"." + h.id} }
func (*Handler) Capabilities() book.Capabilities {
	return book.Capabilities{Metadata: true, Images: true, FixedLayout: true, PageRendering: true}
}

func (h *Handler) Inspect(ctx context.Context, name string) (book.Metadata, error) {
	a, err := h.openArchive(ctx, name)
	if err != nil {
		return book.Metadata{}, err
	}
	defer a.file.Close()
	metadata := a.readInfo(ctx, h.options).metadata()
	if metadata.Title == "" {
		metadata.Title = content.FileTitle(name)
	}
	return metadata, ctx.Err()
}

// InspectWithCover извлекает сведения и обложку без вычисления идентификатора архива.
func (h *Handler) InspectWithCover(ctx context.Context, name string, limit int64) (book.Metadata, book.Resource, error) {
	a, err := h.openArchive(ctx, name)
	if err != nil {
		return book.Metadata{}, book.Resource{}, err
	}
	defer a.file.Close()
	info := a.readInfo(ctx, h.options)
	opts := h.options
	if limit > 0 {
		opts.MaxResourceBytes = min(opts.MaxResourceBytes, limit)
	}
	cover := a.cover(ctx, info, opts)
	metadata := info.metadata()
	metadata.CoverID = cover.ID
	return metadata, cover, ctx.Err()
}

func (h *Handler) Open(ctx context.Context, name string) (*book.Document, error) {
	a, err := h.openArchive(ctx, name)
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
	info := a.readInfo(ctx, h.options)
	metadata := info.metadata()
	if metadata.Title == "" {
		metadata.Title = content.FileTitle(name)
	}
	doc := &book.Document{
		Metadata: metadata, Format: h.ID(),
		ContentID: fmt.Sprintf("sha256:%x", digest.Sum(nil)), Capabilities: h.Capabilities(),
		Pages: len(a.pages), Chapters: make([]book.Chapter, len(a.pages)),
	}
	for i := range doc.Chapters {
		doc.Chapters[i] = book.Chapter{ID: fmt.Sprintf("page-%d", i+1), Title: fmt.Sprintf("Страница %d", i+1)}
	}
	cover := a.cover(ctx, info, h.options)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if cover.ID == "" {
		doc.Warnings = []string{"В комиксе не найдена доступная обложка."}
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
	a, err := h.openArchive(ctx, name)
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
