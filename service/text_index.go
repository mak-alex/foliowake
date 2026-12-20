package service

import (
	"context"
	"errors"
	"fmt"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/format"
	"libreshelf/jobs"
	"libreshelf/source"
	"strings"
	"unicode/utf8"
)

const (
	maxTextBooks = 200
	maxTextBytes = 8 << 20
	maxTextParts = 20000
	textPartSize = 8192
)

// TextIndexSelection задаёт область одной явной фоновой операции.
type TextIndexSelection struct {
	catalog.TextScope
	BookIDs []string `json:"book_ids,omitempty"`
	Limit   int      `json:"limit,omitempty"`
}

func (a *App) textFormats() []string {
	var formats []string
	for _, handler := range a.Formats.Handlers() {
		caps := handler.Capabilities()
		if !caps.Text && (!caps.FixedLayout || format.IsComic(handler.ID())) {
			continue
		}
		formats = append(formats, source.NormalizeFormat(handler.ID()))
		for _, ext := range handler.Extensions() {
			formats = append(formats, source.NormalizeFormat(ext))
		}
	}
	return formats
}

// TextCoverage отражает готовность поиска в выбранном источнике либо во всей библиотеке.
func (a *App) TextCoverage(ctx context.Context, scope catalog.TextScope) (catalog.TextCoverage, error) {
	return a.Catalog.TextCoverage(ctx, scope, a.textFormats())
}

// SearchText выполняет поиск по уже подготовленным текстовым фрагментам.
func (a *App) SearchText(ctx context.Context, q string, scope catalog.TextScope, limit, offset int) (catalog.Page[catalog.TextHit], error) {
	return a.Catalog.SearchText(ctx, q, scope, a.textFormats(), limit, offset)
}

// IndexText запускает ограниченное извлечение текста по выбранным книгам или источнику.
func (a *App) IndexText(ctx context.Context, selection TextIndexSelection) (jobs.Snapshot, error) {
	if selection.SourceID == "" && selection.CollectionID == "" && len(selection.BookIDs) == 0 {
		return jobs.Snapshot{}, errors.New("выберите источник, полку или книги для полнотекстовой индексации")
	}
	if selection.Limit < 0 || selection.Limit > maxTextBooks || len(selection.BookIDs) > maxTextBooks {
		return jobs.Snapshot{}, fmt.Errorf("за одну операцию допускается до %d книг", maxTextBooks)
	}
	if selection.Limit == 0 {
		selection.Limit = max(50, len(selection.BookIDs))
	}
	if selection.SourceID != "" {
		if _, err := a.FindSource(selection.SourceID); err != nil {
			return jobs.Snapshot{}, err
		}
	}
	if selection.CollectionID != "" {
		if _, err := a.Catalog.CollectionDetails(ctx, selection.CollectionID); err != nil {
			return jobs.Snapshot{}, err
		}
	}
	profile := catalog.ProfileID(ctx)
	selection.BookIDs = append([]string(nil), selection.BookIDs...)
	return a.Jobs.Submit("text-index", "Полнотекстовая индексация", selection.SourceID, func(ctx context.Context, p *jobs.Progress) error {
		ctx = catalog.WithProfile(ctx, profile)
		targets, err := a.Catalog.TextTargets(ctx, selection.TextScope, selection.BookIDs, a.textFormats(), selection.Limit)
		if err != nil {
			return err
		}
		var indexed, noText, skipped int
		var firstError error
		for i, target := range targets {
			if err = p.Checkpoint(); err != nil {
				return err
			}
			p.ReportLocalized("text-index", int64(i), int64(len(targets)), "Извлечение текста книг", "Extracting book text", "Кітап мәтінін шығару")
			err = a.Reader.InspectWithTextEncoding(ctx, target.Location, target.Format, target.TextEncoding, func(doc *book.Document) error {
				if doc.TextError != nil {
					return fmt.Errorf("текст документа не извлечён: %w", doc.TextError)
				}
				parts, err := textParts(ctx, doc)
				if err != nil {
					return err
				}
				written, err := a.Catalog.SaveTextIndex(ctx, target, doc.ContentID, parts)
				if err == nil {
					switch {
					case !written:
						skipped++
					case len(parts) == 0:
						noText++
					default:
						indexed++
					}
				}
				return err
			})
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				skipped++
				if firstError == nil {
					firstError = err
				}
			}
		}
		p.ReportLocalized("text-index", int64(len(targets)), int64(len(targets)),
			fmt.Sprintf("В индексе: %d, без текста: %d, пропущено: %d", indexed, noText, skipped),
			fmt.Sprintf("Indexed: %d, without text: %d, skipped: %d", indexed, noText, skipped),
			fmt.Sprintf("Индекстелді: %d, мәтіні жоқ: %d, өткізіп жіберілді: %d", indexed, noText, skipped))
		return firstError
	})
}

func textParts(ctx context.Context, doc *book.Document) ([]catalog.TextPart, error) {
	var parts []catalog.TextPart
	remaining := maxTextBytes
	for chapter, content := range doc.Chapters {
		page := 0
		if doc.Capabilities.FixedLayout && doc.Pages > 0 {
			page = chapter + 1
		}
		for block, value := range content.Blocks {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if strings.TrimSpace(value.Text) == "" {
				continue
			}
			remaining -= len(value.Text)
			if remaining < 0 {
				return nil, errors.New("текст книги превышает лимит индексации 8 МиБ")
			}
			offset := 0
			text := strings.ReplaceAll(value.Text, "\x01", " ")
			for len(text) > 0 {
				end := min(len(text), textPartSize)
				if end < len(text) {
					for end > 0 && !utf8.RuneStart(text[end]) {
						end--
					}
					if boundary := strings.LastIndexAny(text[:end], " \n\r\t"); boundary > end/2 {
						end = boundary + 1
					}
				}
				if len(parts) == maxTextParts {
					return nil, errors.New("число текстовых фрагментов книги превышает предел индексации")
				}
				parts = append(parts, catalog.TextPart{Chapter: chapter, Block: block, Page: page, Offset: offset, Body: text[:end]})
				offset += utf8.RuneCountInString(text[:end])
				text = text[end:]
			}
		}
	}
	return parts, nil
}
