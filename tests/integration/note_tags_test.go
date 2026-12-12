package integration

import (
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/source"
	"net/http"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAnnotationTagsAcrossRestartSearchAndExport(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	app := newApp(t, dir)
	entry := source.Entry{SourceID: "fixture", Key: "book", Format: "txt"}
	if err := app.Catalog.UpsertBatch(t.Context(), []source.Entry{entry}, 0); err != nil {
		t.Fatal(err)
	}
	bookID := catalog.ID(entry.SourceID, entry.Key)
	api := httpapi.New(app)
	path := "/api/v1/books/" + bookID + "/annotations"
	var note catalog.Annotation
	decodeResponse(t, apiRequest(t, api, http.MethodPost, path, map[string]any{
		"kind": "note", "text": "Наблюдение", "tags": []string{" Экспедиция ", "экспедиция", "中文"},
	}), &note)
	var other catalog.Annotation
	decodeResponse(t, apiRequest(t, api, http.MethodPost, path, map[string]any{"kind": "note", "text": "Другая запись"}), &other)
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	api = httpapi.New(newApp(t, dir))
	var result struct {
		Items []struct {
			ID   string
			Tags []string
		}
	}
	decodeResponse(t, apiRequest(t, api, http.MethodGet, "/api/v1/annotations?tag="+url.QueryEscape("ЭКСПЕДИЦИЯ"), nil), &result)
	if len(result.Items) != 1 || result.Items[0].ID != note.ID || !reflect.DeepEqual(result.Items[0].Tags, []string{"Экспедиция", "中文"}) {
		t.Fatalf("поиск по тегу после перезапуска: %+v", result)
	}
	edit := "/api/v1/annotations/" + note.ID
	decodeResponse(t, apiRequest(t, api, http.MethodPatch, edit, map[string]any{"kind": "note", "text": "Исправлено", "tags": []string{"Личное"}}), &note)
	response := apiRequest(t, api, http.MethodGet, "/api/v1/annotations/export?format=markdown", nil)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Теги: Личное") {
		t.Fatalf("тег не экспортирован: HTTP %d %s", response.Code, response.Body)
	}
}

func TestAnnotationExportKeepsSearchKindAndTag(t *testing.T) {
	app := newApp(t, t.TempDir())
	books := []source.Entry{{SourceID: "study", Key: "book-1", Format: "txt"}, {SourceID: "course", Key: "book-2", Format: "txt"}}
	if err := app.Catalog.UpsertBatch(t.Context(), books, 0); err != nil {
		t.Fatal(err)
	}
	api := httpapi.New(app)
	fixtures := []struct {
		book            int
		kind, tag, text string
		included        bool
	}{
		{0, "note", "экспедиция", "Маяк на берегу", true},
		{1, "note", "экспедиция", "Маяк на карте", true},
		{0, "bookmark", "экспедиция", "Маяк в закладке", false},
		{1, "note", "личное", "Маяк в личных записях", false},
		{0, "note", "экспедиция", "Другой материал", false},
	}
	want := make(map[string]bool)
	for _, fixture := range fixtures {
		book := books[fixture.book]
		path := "/api/v1/books/" + catalog.ID(book.SourceID, book.Key) + "/annotations"
		var note catalog.Annotation
		decodeResponse(t, apiRequest(t, api, http.MethodPost, path, catalog.Annotation{Kind: fixture.kind, Text: fixture.text, Tags: []string{fixture.tag}}), &note)
		want[note.ID] = fixture.included
	}
	query := url.Values{"q": {"МАЯК"}, "kind": {"note"}, "tag": {"ЭКСПЕДИЦИЯ"}}
	query.Set("format", "json")
	var exported []catalog.Annotation
	decodeResponse(t, apiRequest(t, api, http.MethodGet, "/api/v1/annotations/export?"+query.Encode(), nil), &exported)
	if len(exported) != 2 || !want[exported[0].ID] || !want[exported[1].ID] {
		t.Fatalf("в JSON попали записи вне фильтра: %+v", exported)
	}
	query.Set("format", "markdown")
	markdown := apiRequest(t, api, http.MethodGet, "/api/v1/annotations/export?"+query.Encode(), nil)
	if markdown.Code != http.StatusOK || markdown.Header().Get("Content-Type") != "text/markdown; charset=utf-8" {
		t.Fatalf("ошибка экспорта Markdown: HTTP %d", markdown.Code)
	}
	for _, fixture := range fixtures {
		if strings.Contains(markdown.Body.String(), fixture.text) != fixture.included {
			t.Fatalf("Markdown применил фильтр неверно для записи %q", fixture.text)
		}
	}
	decodeResponse(t, apiRequest(t, api, http.MethodGet, "/api/v1/annotations/export?format=json", nil), &exported)
	if len(exported) != len(fixtures) {
		t.Fatalf("экспорт без фильтров вернул %d заметок", len(exported))
	}
}
