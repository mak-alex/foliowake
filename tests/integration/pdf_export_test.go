package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/service"
	"libreshelf/source"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func TestExportSelectedPDFAnnotations(t *testing.T) {
	for _, command := range []string{"pdfinfo", "pdftotext"} {
		if _, err := exec.LookPath(command); err != nil {
			t.Skip("для проверки требуется Poppler: " + command)
		}
	}
	original, err := os.ReadFile("../testdata/pdf-annotation-export.pdf")
	if err != nil {
		t.Fatal(err)
	}
	app := newApp(t, t.TempDir())
	root := t.TempDir()
	for _, name := range []string{"mixed", "other"} {
		path := filepath.Join(root, name+".pdf")
		if err := os.WriteFile(path, original, 0600); err != nil {
			t.Fatal(err)
		}
		scanSource(t, app, source.Definition{ID: name, Kind: "files", Enabled: true, Path: path})
	}
	id := catalog.ID("mixed", "file:mixed.pdf")
	otherID := catalog.ID("other", "file:other.pdf")
	handler := httpapi.New(app)
	bookURL := "/api/v1/books/" + id
	var session service.ReadingSession
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, bookURL+"/open", nil), &session)
	if !session.PDFAnnotationExport || session.Pages != 2 {
		t.Fatalf("неверная сессия PDF: %+v", session)
	}
	exportURL := "/api/v1/reader/" + session.ID + "/annotations/pdf"
	save := func(kind, title, text string, p book.Position) catalog.Annotation {
		t.Helper()
		var note catalog.Annotation
		decodeResponse(t, apiRequest(t, handler, http.MethodPost, bookURL+"/annotations", catalog.Annotation{
			Kind: kind, Title: title, Text: text, Color: "green", Position: p,
		}), &note)
		return note
	}
	area := book.Position{ContentID: session.ContentID, Chapter: 1, Page: 2, Region: book.PageRegion{X: .2, Y: .26, Width: .28, Height: .29}}
	square := save("note", "Область", "Комментарий к скану ☀", area)
	selection := book.Position{ContentID: session.ContentID, Page: 1, Quote: "Marked phrase"}
	highlight := save("highlight", "Цитата", "Выбранная фраза — примечание", selection)
	partial := save("highlight", "Часть слова", "", book.Position{ContentID: session.ContentID, Page: 1, Offset: 1, Quote: "arked"})
	note := save("note", "Заметка", "Личная заметка", book.Position{ContentID: session.ContentID, Page: 1})
	excluded := save("note", "Исключённая", "Не экспортировать", book.Position{ContentID: session.ContentID, Page: 1})
	area.ContentID = "old-version"
	stale := save("note", "Устаревшая", "Потребуется новая привязка", area)
	other, err := app.Catalog.AddAnnotation(t.Context(), otherID, catalog.Annotation{Kind: "note", Text: "Вторая книга", Position: selection})
	if err != nil {
		t.Fatal(err)
	}

	invite, err := app.Catalog.CreateInvite(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	member, err := app.Catalog.RegisterProfile(t.Context(), invite.Invite, "reader", "reader@example.test", "long-test-password")
	if err != nil {
		t.Fatal(err)
	}
	memberCtx := catalog.WithProfile(t.Context(), member.Profile.ID)
	memberNote, err := app.Catalog.AddAnnotation(memberCtx, id, catalog.Annotation{Kind: "note", Text: "Чужая запись", Position: selection})
	if err != nil {
		t.Fatal(err)
	}
	request := func(ids ...string) *httptest.ResponseRecorder {
		t.Helper()
		return apiRequest(t, handler, http.MethodPost, exportURL, map[string][]string{"ids": ids})
	}
	for _, ids := range [][]string{{square.ID, stale.ID}, {square.ID, partial.ID}, {other.ID}, {memberNote.ID}, {note.ID, note.ID}} {
		res := request(ids...)
		if res.Code != http.StatusBadRequest || res.Header().Get("Content-Disposition") != "" {
			t.Fatalf("недопустимый набор создал выдачу: HTTP %d %s", res.Code, res.Body)
		}
		if ids[len(ids)-1] == stale.ID && !strings.Contains(res.Body.String(), "не привязана") {
			t.Fatalf("нет объяснения устаревшей аннотации: %s", res.Body)
		}
		if ids[len(ids)-1] == partial.ID && !strings.Contains(res.Body.String(), "целые слова") {
			t.Fatalf("нет объяснения частично выбранного слова: %s", res.Body)
		}
	}
	foreignJSON, _ := json.Marshal(map[string][]string{"ids": {square.ID}})
	foreign := httptest.NewRequest(http.MethodPost, "https://localhost"+exportURL, bytes.NewReader(foreignJSON))
	foreign.RemoteAddr = "127.0.0.1:12345"
	foreign.Header.Set("Authorization", "Bearer "+member.Token)
	foreign.Header.Set("X-LibreShelf-Client", "integration")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, foreign)
	if rec.Code != http.StatusBadRequest || rec.Header().Get("Content-Disposition") != "" {
		t.Fatalf("чужая сессия создала выдачу: HTTP %d %s", rec.Code, rec.Body)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if output, _, err := app.ExportPDFAnnotations(cancelled, session.ID, []string{square.ID}); !errors.Is(err, context.Canceled) || output != nil {
		t.Fatalf("отмена вернула файл или другую ошибку: %v, %v", output, err)
	}

	res := request(highlight.ID, note.ID, square.ID)
	if res.Code != http.StatusOK || res.Header().Get("Content-Type") != "application/pdf" || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("копия: HTTP %d %s", res.Code, res.Body)
	}
	media, disposition, err := mime.ParseMediaType(res.Header().Get("Content-Disposition"))
	if err != nil || media != "attachment" || !strings.HasSuffix(disposition["filename"], " - Foliowake.pdf") {
		t.Fatalf("неверное имя копии: %v %v %v", media, disposition, err)
	}
	result := res.Body.Bytes()
	if len(result) <= len(original) || !bytes.HasPrefix(result, original) {
		t.Fatal("исходные байты заменены при экспорте")
	}
	read := func(raw []byte) map[int]model.PgAnnots {
		t.Helper()
		list, err := api.Annotations(t.Context(), bytes.NewReader(raw), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	annotations := read(result)
	expect := map[string]string{
		"foliowake-" + square.ID: square.Text, "foliowake-" + highlight.ID: highlight.Text,
		"foliowake-" + note.ID: note.Text,
	}
	for _, page := range annotations {
		for _, group := range page {
			for _, annotation := range group.Map {
				if text, ok := expect[annotation.ID()]; ok {
					if annotation.Content() != text {
						t.Fatalf("комментарий %q прочитан как %q", text, annotation.Content())
					}
					delete(expect, annotation.ID())
				}
				if annotation.ID() == "foliowake-"+excluded.ID {
					t.Fatal("в PDF попала невыбранная заметка")
				}
			}
		}
	}
	if len(expect) != 0 || len(annotations[1][model.AnnHighLight].Map) != 1 || len(annotations[1][model.AnnText].Map) != 2 || len(annotations[2][model.AnnSquare].Map) != 1 {
		t.Fatalf("потеряны типы, страницы или заметки: %v; %v", expect, annotations)
	}
	current, err := os.ReadFile(filepath.Join(root, "mixed.pdf"))
	if err != nil || !bytes.Equal(current, original) {
		t.Fatalf("исходный PDF изменился: %v", err)
	}
}
