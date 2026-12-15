package web

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"libreshelf/book"
)

type AnnotationMarkdown struct {
	Title, BookTitle, Format, Author, Text, Link string
	Position                                     book.Position
	Tags                                         []string
}

var markdownLiteral = strings.NewReplacer("\\", "\\\\", "`", "\\`", "*", "\\*", "_", "\\_", "[", "\\[", "]", "\\]", "<", "\\<", ">", "\\>", "&", "&amp;", "#", "\\#", "~", "\\~")

func StudyNoteMarkdown(title, body string, citations []AnnotationMarkdown) string {
	var output strings.Builder
	fmt.Fprintf(&output, "# %s\n\n%s\n\n", markdownLiteral.Replace(title), markdownLiteral.Replace(body))
	for _, citation := range citations {
		output.WriteString(citation.String())
	}
	return output.String()
}

func WriteStudyNoteMarkdown(w http.ResponseWriter, r *http.Request, note book.StudyNote) {
	citations := make([]AnnotationMarkdown, 0, len(note.Citations))
	for _, c := range note.Citations {
		citations = append(citations, AnnotationMarkdown{
			BookTitle: c.Title, Author: c.Author, Format: c.Format, Link: ExportAnnotationLink(r, c.AnnotationID),
			Position: book.Position{Chapter: c.Chapter, Page: c.Page, Quote: c.Quote},
		})
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="foliowake-study-note.md"`)
	_, _ = io.WriteString(w, StudyNoteMarkdown(note.Title, note.Body, citations))
}

func (a AnnotationMarkdown) String() string {
	var output strings.Builder
	inline := func(text string) string { return markdownLiteral.Replace(strings.Join(strings.Fields(text), " ")) }
	heading := strings.TrimSpace(a.Title)
	if heading == "" {
		heading = a.BookTitle
	}
	if heading != "" {
		fmt.Fprintf(&output, "## %s\n\n", inline(heading))
	}
	if a.Position.Quote != "" {
		for _, line := range strings.Split(strings.ReplaceAll(a.Position.Quote, "\r\n", "\n"), "\n") {
			fmt.Fprintf(&output, "> %s\n", markdownLiteral.Replace(line))
		}
		output.WriteByte('\n')
	}
	if a.Text != "" {
		fmt.Fprintf(&output, "%s\n\n", markdownLiteral.Replace(a.Text))
	}
	source := make([]string, 0, 3)
	for _, item := range []string{a.Author, a.BookTitle} {
		if item = inline(item); item != "" {
			source = append(source, item)
		}
	}
	page := a.Position.Page
	if page == 0 && a.Format == "pdf" {
		page = a.Position.Chapter + 1
	}
	if page > 0 {
		source = append(source, fmt.Sprintf("Страница %d", page))
	} else {
		source = append(source, fmt.Sprintf("Глава %d", a.Position.Chapter+1))
	}
	fmt.Fprintf(&output, "*%s*\n\n", strings.Join(source, " · "))
	if a.Link != "" {
		fmt.Fprintf(&output, "[Открыть в Foliowake](<%s>)\n\n", a.Link)
	}
	if len(a.Tags) > 0 {
		fmt.Fprintf(&output, "Теги: %s\n\n", inline(strings.Join(a.Tags, ", ")))
	}
	return output.String()
}
