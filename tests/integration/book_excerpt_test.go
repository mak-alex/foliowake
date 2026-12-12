package integration

import (
	"archive/zip"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/service"
	"libreshelf/source"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestEPUBExcerptAndReaderAcceptEmptyXHTMLHeadElements(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	app := newApp(t, filepath.Join(root, "data"))
	path := filepath.Join(root, "book.epub")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	const text = "В начале книги осталось целое предложение."
	archive := zip.NewWriter(file)
	for member, data := range map[string]string{
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`,
		"book.opf":               `<package><metadata><title>Проверка EPUB</title></metadata><manifest><item id="chapter" href="chapter.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="chapter"/></spine></package>`,
		"chapter.xhtml":          `<?xml version="1.0" encoding="UTF-8"?><html xmlns="http://www.w3.org/1999/xhtml"><head><title /><style type="text/css"/><script src="local.js"/></head><body><p id="start">` + text + `</p></body></html>`,
	} {
		entry, err := archive.Create(member)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := app.Catalog.UpsertBatch(ctx, []source.Entry{{SourceID: "local", Key: "epub", Format: "epub",
		Location: source.Locator{Path: path}, Metadata: book.Metadata{Title: "Проверка EPUB"}}}, 1); err != nil {
		t.Fatal(err)
	}
	api := httpapi.New(app)
	id := catalog.ID("local", "epub")
	var excerpt struct{ Text string }
	decodeResponse(t, apiRequest(t, api, http.MethodGet, "/api/v1/books/"+id+"/excerpt", nil), &excerpt)
	if excerpt.Text != text {
		t.Fatalf("ожидался текст фрагмента: %q", excerpt.Text)
	}
	var session service.ReadingSession
	decodeResponse(t, apiRequest(t, api, http.MethodPost, "/api/v1/books/"+id+"/open", nil), &session)
	if session.ChapterCount != 1 {
		t.Fatalf("число разделов: %d", session.ChapterCount)
	}
	var chapter book.Chapter
	decodeResponse(t, apiRequest(t, api, http.MethodGet, "/api/v1/reader/"+session.ID+"/chapters/0", nil), &chapter)
	if !strings.Contains(chapter.HTML, text) || strings.Contains(chapter.HTML, "local.js") || len(chapter.Blocks) != 1 ||
		chapter.Blocks[0].Text != text || chapter.Blocks[0].ID != "start" {
		t.Fatalf("ожидалась безопасная глава с каноническим текстом: %+v", chapter)
	}
}

func TestLocalBookExcerptUsesPlainTextAndPreservesReadingState(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	app := newApp(t, filepath.Join(root, "data"))
	path := filepath.Join(root, "book.fb2")
	const start = "Начало &lt;истории&gt; "
	data := `<FictionBook><body><section><title><p>Заголовок</p></title><p>` + start + strings.Repeat("я", 900) + `</p></section></body></FictionBook>`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	entries := []source.Entry{
		{SourceID: "local", Key: "excerpt", Format: "fb2", Location: source.Locator{Path: path}, Metadata: book.Metadata{Title: "Книга"}},
		{SourceID: "local", Key: "remote", Format: "fb2", Location: source.Locator{URL: "https://example.invalid/book.fb2"}, Metadata: book.Metadata{Title: "Удалённая книга"}},
	}
	if err := app.Catalog.UpsertBatch(ctx, entries, 1); err != nil {
		t.Fatal(err)
	}
	id := catalog.ID("local", "excerpt")
	before, err := app.Catalog.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	api := httpapi.New(app)
	var excerpt struct{ Text string }
	decodeResponse(t, apiRequest(t, api, http.MethodGet, "/api/v1/books/"+id+"/excerpt", nil), &excerpt)
	if !strings.HasPrefix(excerpt.Text, "Начало <истории> ") || !strings.HasSuffix(excerpt.Text, "…") || utf8.RuneCountInString(excerpt.Text) != 800 {
		t.Fatalf("ожидался ограниченный фрагмент первого абзаца: %q", excerpt.Text)
	}
	after, err := app.Catalog.Get(ctx, id)
	if err != nil || after.State != before.State || after.Metadata.Description != "" {
		t.Fatalf("предпросмотр изменил описание или состояние чтения: %+v, %v", after.State, err)
	}
	remote := apiRequest(t, api, http.MethodGet, "/api/v1/books/"+catalog.ID("local", "remote")+"/excerpt", nil)
	if remote.Code != http.StatusBadRequest || !strings.Contains(remote.Body.String(), "локальн") {
		t.Fatalf("сетевой источник должен быть отклонён: %d %s", remote.Code, remote.Body.String())
	}
}
