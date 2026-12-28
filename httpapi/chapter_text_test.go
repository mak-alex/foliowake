package httpapi

import (
	"encoding/json"
	"libreshelf/book"
	"libreshelf/reader"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChapterTextView(t *testing.T) {
	doc := &book.Document{Chapters: []book.Chapter{
		{HTML: `<p id="c1">Текст<a role="doc-noteref" href="bookchapter://1#first">!</a></p>`, Blocks: []book.Block{{ID: "c1", Text: "Текст!"}}},
		{HTML: `<section id="first"><p>Сноска.</p></section><section id="other"><p>Соседняя запись.</p></section>`},
	}}
	get := func(code int) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		textChapter(w, httptest.NewRequest("GET", "/", nil), doc, 0)
		if w.Code != code {
			t.Fatalf("ответ %d вместо %d", w.Code, code)
		}
		return w.Body.Bytes()
	}
	var result struct {
		Notes []reader.TextNote `json:"notes"`
	}
	body := get(200)
	if err := json.Unmarshal(body, &result); err != nil || len(result.Notes) != 1 || result.Notes[0].Text != "Сноска." || strings.Contains(string(body), "html") || strings.Contains(string(body), "bookchapter://") {
		t.Fatal(string(body), err)
	}
	doc.Chapters[0].Blocks[0].Text = strings.Repeat("x", 512<<10)
	get(413)
	doc.Chapters[0].Blocks[0].Text = strings.Repeat("\n", 300<<10)
	get(413)
	doc.Chapters[0].Blocks = make([]book.Block, 4097)
	get(413)
}
