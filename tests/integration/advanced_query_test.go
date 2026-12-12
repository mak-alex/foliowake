package integration

import (
	"bytes"
	"context"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/service"
	"libreshelf/source"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestAdvancedRulesPreviewAndSmartCollection(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "books")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	fixtures := map[string]book.Metadata{
		"ru.txt":       {Title: "Совпадение по языку", Language: "ru", Year: "2005"},
		"author.text":  {Title: "Совпадение по автору", Language: "en", Authors: []string{"Мира Волна"}, Year: "2020"},
		"old.txt":      {Title: "Книга до диапазона", Language: "ru", Year: "1989"},
		"excluded.txt": {Title: "Исключённый жанр", Language: "ru", Year: "2015", Genres: []string{"drama"}},
		"english.txt":  {Title: "Другой автор", Language: "en", Authors: []string{"Пётр Север"}, Year: "2005"},
		"unknown.txt":  {Title: "Год неизвестен", Language: "ru", Year: "2000-е"},
	}
	for filename := range fixtures {
		if err := os.WriteFile(filepath.Join(folder, filename), []byte("Текст для расширенного поиска"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dataDir := filepath.Join(root, "data")
	app := newApp(t, dataDir)
	scanSource(t, app, source.Definition{Kind: "files", ID: "fixtures", Enabled: true, Path: folder})
	handler := httpapi.New(app)
	for filename, metadata := range fixtures {
		id := catalog.ID("fixtures", "file:"+filename)
		var saved catalog.Record
		decodeResponse(t, apiRequest(t, handler, http.MethodPatch, "/api/v1/books/"+id+"/metadata", metadata), &saved)
	}
	const rules = `{"op":"and","children":[{"op":"or","children":[{"op":"eq","field":"language","value":"ru"},{"op":"eq","field":"author","value":"Мира Волна"}]},{"op":"range","field":"year","min":1990,"max":2020},{"op":"not","children":[{"op":"eq","field":"genre","value":"drama"}]}]}`
	search := func(params url.Values, total int64, itemCount int) catalog.Page[catalog.Record] {
		t.Helper()
		var result catalog.Page[catalog.Record]
		decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/books?"+params.Encode(), nil), &result)
		if result.Total != total || len(result.Items) != itemCount {
			t.Fatalf("неверное покрытие условий: %+v, требуется %d/%d", result, total, itemCount)
		}
		return result
	}
	search(url.Values{"rules": {rules}, "limit": {"1"}}, 2, 1)
	filtered := search(url.Values{"rules": {rules}, "format": {"txt"}}, 1, 1)
	if filtered.Items[0].Metadata.Title != "Совпадение по языку" {
		t.Fatalf("условия пересеклись с обычным фасетом неверно: %+v", filtered.Items)
	}
	search(url.Values{"format": {"text"}}, 1, 1)
	values := url.Values{"rules": {rules}}
	var shelf catalog.Collection
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/collections", catalog.Collection{Name: "Сохранённые условия", Query: values.Encode()}), &shelf)
	if shelf.ID == "" || shelf.Query != values.Encode() {
		t.Fatalf("умная полка не сохранила исходное условие: %+v", shelf)
	}
	deep := `{"op":"eq","field":"language","value":"ru"}`
	for range 9 {
		deep = `{"op":"not","children":[` + deep + `]}`
	}
	for _, invalid := range []string{
		`{"op":"eq","field":"unknown","value":"ru"}`,
		`{"op":"eq","field":"favorite","value":"true"}`,
		`{"op":"range","field":"year","min":2020,"max":1990}`,
		`{"op":"or","children":[]}`,
		`{"op":"eq","field":"language","value":"ru","extra":true}`,
		deep,
	} {
		bad := url.Values{"rules": {invalid}}.Encode()
		if response := apiRequest(t, handler, http.MethodGet, "/api/v1/books?"+bad, nil); response.Code != http.StatusBadRequest {
			t.Errorf("поиск принял неверное условие %s: HTTP %d", invalid, response.Code)
		}
		if response := apiRequest(t, handler, http.MethodPatch, "/api/v1/collections/"+shelf.ID, catalog.Collection{Name: shelf.Name, Query: bad}); response.Code != http.StatusBadRequest {
			t.Errorf("умная полка сохранила неверное условие %s: HTTP %d", invalid, response.Code)
		}
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	app = newApp(t, dataDir)
	handler = httpapi.New(app)
	search(url.Values{"collection_id": {shelf.ID}}, 2, 2)
	search(url.Values{"collection_id": {shelf.ID}, "rules": {`{"op":"match","field":"title","value":"по автор"}`}}, 1, 1)
	var portable bytes.Buffer
	if _, err := app.WriteBackup(context.Background(), &portable); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(t.TempDir(), "restored")
	if _, err := service.RestoreBackup(context.Background(), bytes.NewReader(portable.Bytes()), profile); err != nil {
		t.Fatal(err)
	}
	copy := newApp(t, profile)
	collections, err := copy.Catalog.Collections(context.Background())
	if err != nil || len(collections) != 1 || collections[0].Query != values.Encode() {
		t.Fatalf("копия потеряла расширенные условия: %+v, %v", collections, err)
	}
}
