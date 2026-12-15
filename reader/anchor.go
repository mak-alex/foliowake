package reader

import (
	"context"
	"libreshelf/book"
	"slices"
	"strings"
	"unicode/utf8"
)

// AnnotationLocation сообщает результат поиска положения без изменения сохранённой аннотации.
type AnnotationLocation struct {
	Status   string        `json:"status"`
	Position book.Position `json:"position"`
}

// LocateAnnotation переносит привязку между версиями только при единственном точном совпадении цитаты внутри блока.
func LocateAnnotation(ctx context.Context, doc *book.Document, original book.Position) (AnnotationLocation, error) {
	return locateAnnotation(ctx, doc, original, false)
}

// LocateAnnotationWithPDFOCR проверяет цитату OCR на исходной физической странице.
func (m *Manager) LocateAnnotationWithPDFOCR(ctx context.Context, doc *book.Document, original book.Position, revision string) (AnnotationLocation, error) {
	if original.HasPDFGeometry() {
		return LocateAnnotation(ctx, doc, original)
	}
	current, err := m.DocumentWithPDFOCR(ctx, doc, revision)
	if err != nil {
		return AnnotationLocation{}, err
	}
	chapter := original.Chapter
	sameOCRPage := false
	if doc.Format == "pdf" && original.ContentID != "" && original.ContentID == doc.ContentID &&
		chapter >= 0 && chapter < len(doc.Chapters) && (original.Page == 0 || original.Page == chapter+1) &&
		strings.TrimSpace(original.Quote) != "" && !hasChapterText(doc.Chapters[chapter]) {
		sameOCRPage = hasChapterText(current.Chapters[chapter])
		if !sameOCRPage {
			// Повторное распознавание может не найти на странице ни одного слова.
			_, sameOCRPage, err = m.publishedOCRPage(ctx, doc, chapter+1, revision)
			if err != nil {
				return AnnotationLocation{}, err
			}
		}
	}
	return locateAnnotation(ctx, current, original, sameOCRPage)
}

func locateAnnotation(ctx context.Context, doc *book.Document, original book.Position, sameOCRPage bool) (AnnotationLocation, error) {
	if err := ctx.Err(); err != nil {
		return AnnotationLocation{}, err
	}
	unresolved := AnnotationLocation{Status: "unresolved", Position: original}
	if original.HasPDFGeometry() {
		if doc.Format == "pdf" && original.ValidPDFGeometry() && original.ContentID == doc.ContentID && original.Page <= doc.Pages {
			return AnnotationLocation{Status: "exact", Position: original}, nil
		}
		return unresolved, nil
	}
	if original.ContentID != "" && original.ContentID == doc.ContentID && validAnnotationPosition(doc, original) &&
		(!sameOCRPage || annotationQuoteAt(doc.Chapters[original.Chapter].Blocks, original)) {
		if doc.Format == "pdf" && doc.Pages > 0 && original.Page == 0 {
			original.Page = original.Chapter + 1
		}
		return AnnotationLocation{Status: "exact", Position: original}, nil
	}
	if strings.TrimSpace(original.Quote) == "" {
		return unresolved, nil
	}
	located := unresolved
	for chapter, section := range doc.Chapters {
		if sameOCRPage && chapter != original.Chapter {
			continue
		}
		if err := ctx.Err(); err != nil {
			return AnnotationLocation{}, err
		}
		for block, item := range section.Blocks {
			if err := ctx.Err(); err != nil {
				return AnnotationLocation{}, err
			}
			at := strings.Index(item.Text, original.Quote)
			if at < 0 {
				continue
			}
			if located.Status == "reattached" || strings.Contains(item.Text[at+1:], original.Quote) {
				return unresolved, nil
			}
			p := book.Position{
				ContentID: doc.ContentID, Chapter: chapter, Block: block, Offset: utf8.RuneCountInString(item.Text[:at]), Quote: original.Quote,
				Fraction: (float64(chapter) + float64(block)/float64(len(section.Blocks))) / float64(len(doc.Chapters)),
			}
			if doc.Pages > 0 {
				p.Page = chapter + 1
			}
			located = AnnotationLocation{Status: "reattached", Position: p}
		}
	}
	return located, nil
}

func annotationQuoteAt(blocks []book.Block, p book.Position) bool {
	if len(blocks) == 0 {
		return false
	}
	text := []rune(blocks[p.Block].Text)
	quote := []rune(p.Quote)
	end := p.Offset + len(quote)
	return end <= len(text) && slices.Equal(text[p.Offset:end], quote)
}

func validAnnotationPosition(doc *book.Document, p book.Position) bool {
	if p.Chapter < 0 || p.Chapter >= len(doc.Chapters) || p.Block < 0 || p.Offset < 0 || p.Page < 0 || p.Fraction < 0 || p.Fraction > 1 {
		return false
	}
	if doc.Pages > 0 && p.Page != 0 && (p.Page > doc.Pages || p.Page != p.Chapter+1) {
		return false
	}
	blocks := doc.Chapters[p.Chapter].Blocks
	if len(blocks) == 0 {
		return p.Block == 0 && p.Offset == 0
	}
	return p.Block < len(blocks) && p.Offset <= utf8.RuneCountInString(blocks[p.Block].Text)
}
