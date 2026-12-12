package reader

import (
	"context"
	"libreshelf/book"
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
	if err := ctx.Err(); err != nil {
		return AnnotationLocation{}, err
	}
	unresolved := AnnotationLocation{Status: "unresolved", Position: original}
	if original.ContentID != "" && original.ContentID == doc.ContentID && validAnnotationPosition(doc, original) {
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
