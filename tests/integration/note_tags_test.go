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
