package tui

import (
	"bytes"
	"encoding/json"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/source"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestReadRulesShelfSavedByWeb(t *testing.T) {
	app, _ := newApp(t)
	configuration := app.Config()
	configuration.Library.Languages = []string{"ru"}
	if err := app.SaveSettings(configuration); err != nil {
		t.Fatal(err)
	}
	entries := []source.Entry{
		{SourceID: "local", Key: "en-one", Format: "txt", Availability: "present", Metadata: book.Metadata{Title: "English Matching Book", Language: "en", Year: "2015"}},
		{SourceID: "local", Key: "en-two", Format: "txt", Availability: "present", Metadata: book.Metadata{Title: "English Outside Range", Language: "en", Year: "1980"}},
	}
	if err := app.Catalog.UpsertBatch(t.Context(), entries, 0); err != nil {
		t.Fatal(err)
	}
	query := url.Values{"rules": {`{"op":"and","children":[{"op":"eq","field":"language","value":"en"},{"op":"range","field":"year","min":2000}]}`}}
	encoded, err := json.Marshal(catalog.Collection{Name: "Условия из Web", Query: query.Encode()})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://127.0.0.1/api/v1/collections", bytes.NewReader(encoded))
	request.RemoteAddr = "127.0.0.1:43210"
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-LibreShelf-Client", "web")
	response := httptest.NewRecorder()
	httpapi.New(app).ServeHTTP(response, request)
	if response.Code < 200 || response.Code >= 300 {
		t.Fatalf("сохранение полки через API завершилось с HTTP %d: %s", response.Code, response.Body)
	}
	s, done, _ := runObserved(t, app, 100, 30)
	waitFrame(t, s, "Тестовая книга")
	s.key(tcell.KeyF5)
	waitFrame(t, s, "Условия из Web")
	s.key(tcell.KeyEnter)
	frame := waitFrame(t, s, "English Matching Book")
	if strings.Contains(frame, "English Outside Range") || strings.Contains(frame, "Тестовая книга") {
		t.Fatalf("терминал не применил сохранённые условия:\n%s", frame)
	}
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestCollectionDetectsBibliographyParametersInFirstPosition(t *testing.T) {
	for _, key := range []string{"author", "series", "series_author", "series_language"} {
		value := "Русское значение"
		if key == "series_author" {
			value = ""
		}
		raw := key + "=" + url.QueryEscape(value)
		query, err := collectionQuery(raw, 25)
		if err != nil || query.Q != "" || !query.Values().Has(key) || query.Values().Get(key) != value {
			t.Errorf("не распознан параметр %s: %+v, %v", raw, query, err)
		}
	}
}

func TestTerminalSmartCollectionPreviewsAndSavesRules(t *testing.T) {
	app, _ := newApp(t)
	s, done, _ := runObserved(t, app, 100, 30)
	waitFrame(t, s, "Тестовая книга")
	s.key(tcell.KeyF5)
	waitFrame(t, s, "Полки и сохранённые")
	s.typeText("n")
	waitFrame(t, s, "Умный запрос")
	s.typeText("Терминальные условия")
	s.key(tcell.KeyBacktab)
	s.key(tcell.KeyEnter)
	s.typeText(`{"Rules":{"op":"eq","field":"language","value":"ru"}}`)
	s.key(tcell.KeyCtrlS)
	s.key(tcell.KeyCtrlP)
	waitFrame(t, s, "Предпросмотр · совпадений: 1")
	if shelves, err := app.Catalog.Collections(t.Context()); err != nil || len(shelves) != 0 {
		t.Fatalf("предпросмотр изменил полки: %+v, %v", shelves, err)
	}
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Коллекция сохранена")
	shelves, err := app.Catalog.Collections(t.Context())
	if err != nil || len(shelves) != 1 {
		t.Fatalf("полка не сохранилась: %+v, %v", shelves, err)
	}
	query, err := collectionQuery(shelves[0].Query, 25)
	if err != nil || query.Rules == nil || query.Rules.Op != "eq" || string(query.Rules.Value) != `"ru"` {
		t.Fatalf("не сохранено условие: %+v, %v", query, err)
	}
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}
