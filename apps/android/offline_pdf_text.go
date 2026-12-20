package main

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"libreshelf-android/internal/pdfandroid"
	"libreshelf/book"
	"libreshelf/reader"
)

func pdfReadError(w http.ResponseWriter, err error) {
	code := "pdf_text"
	if native, ok := errors.AsType[*mygo.NativeError](err); ok {
		switch native.Code {
		case "Deadline":
			code = "pdf_timeout"
		case "Busy":
			code = "pdf_busy"
		case "Limit":
			code = "pdf_memory"
		case "NoMethod":
			code = "pdf_operation"
		}
	} else if errors.Is(err, context.DeadlineExceeded) {
		code = "pdf_timeout"
	}
	offlineError(w, http.StatusUnprocessableEntity, code, err.Error())
}

func pdfTextChapter(page book.PageText) book.Chapter {
	id := fmt.Sprintf("page-%d", page.Page)
	chapter := book.Chapter{ID: id, Title: fmt.Sprintf("Страница %d", page.Page), Blocks: []book.Block{}}
	var markup strings.Builder
	for i, text := range page.Blocks {
		block := fmt.Sprintf("%s-block-%d", id, i)
		fmt.Fprintf(&markup, `<p id="%s" data-block="%d">%s</p>`, block, i, html.EscapeString(text))
		chapter.Blocks = append(chapter.Blocks, book.Block{ID: block, Kind: "p", Text: text})
	}
	chapter.HTML = markup.String()
	return chapter
}

func searchLocalPDF(ctx context.Context, pdf *pdfandroid.Handler, path string, pages int, query string, limit int) ([]reader.Hit, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	items := []reader.Hit{}
	query = strings.TrimSpace(query)
	if query == "" {
		return items, 0, nil
	}
	if len(query) > 4096 {
		return nil, 0, fmt.Errorf("слишком длинный запрос поиска PDF")
	}
	var total int
	const batch = 8
	for first := 1; first <= pages; first += batch {
		part, err := pdf.ExtractTextPages(ctx, path, first, min(batch, pages-first+1))
		if err != nil {
			return nil, 0, err
		}
		doc := &book.Document{Chapters: make([]book.Chapter, len(part))}
		for i, page := range part {
			doc.Chapters[i] = pdfTextChapter(page)
		}
		hits, count, err := reader.Search(ctx, doc, query, max(1, limit-len(items)))
		if err != nil {
			return nil, 0, err
		}
		for _, hit := range hits {
			if len(items) == limit {
				break
			}
			hit.Chapter += first - 1
			items = append(items, hit)
		}
		total += count
	}
	return items, total, nil
}
