package web

import (
	"io"
	"strings"

	"libreshelf/book"
)

const ReviewTSVHeader = "#separator:tab\n#html:false\n#columns:Front\tBack\tTags\n#tags column:3\n"

// WriteReviewTSV добавляет строку Anki, сохраняя переносы, табуляцию и кавычки.
func WriteReviewTSV(w io.Writer, card *book.ReviewCard, tags []string, link string) error {
	ankiTags := make([]string, 0, len(tags))
	for _, tag := range tags {
		ankiTags = append(ankiTags, strings.Join(strings.Fields(tag), "_"))
	}
	fields := []string{card.Question, card.Answer + "\n\n" + link, strings.Join(ankiTags, " ")}
	for i, field := range fields {
		fields[i] = "\"" + strings.ReplaceAll(field, "\"", "\"\"") + "\""
	}
	_, err := io.WriteString(w, strings.Join(fields, "\t")+"\n")
	return err
}
