package reader

import (
	"context"
	"strings"
	"unicode/utf8"

	"libreshelf/book"
)

// Excerpt возвращает начало текста без создания сеанса и изменения позиции чтения.
func Excerpt(ctx context.Context, doc *book.Document, remaining int) (string, error) {
	var excerpt strings.Builder
	if remaining <= 0 {
		return "", nil
	}
	for _, chapter := range doc.Chapters {
		for _, block := range chapter.Blocks {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			if block.Kind != "paragraph" {
				continue
			}
			text := strings.TrimSpace(block.Text)
			if text == "" {
				continue
			}
			if excerpt.Len() > 0 {
				excerpt.WriteString("\n\n")
				remaining -= 2
			}
			for offset, r := range text {
				if remaining == 1 && offset+utf8.RuneLen(r) < len(text) {
					excerpt.WriteRune('…')
					return excerpt.String(), nil
				}
				excerpt.WriteRune(r)
				remaining--
			}
			if remaining <= 2 {
				return excerpt.String(), nil
			}
		}
	}
	return excerpt.String(), doc.TextError
}
