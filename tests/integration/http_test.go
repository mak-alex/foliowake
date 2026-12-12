package integration

import (
	"bytes"
	"encoding/json"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/jobs"
	"libreshelf/service"
	"libreshelf/source"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func apiRequest(t *testing.T, handler http.Handler, method, path string, value any) *httptest.ResponseRecorder {
	t.Helper()
	var body []byte
	var err error
	if value != nil {
		body, err = json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "http://localhost"+path, bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-LibreShelf-Client", "integration")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	return response
}

func decodeResponse(t *testing.T, response *httptest.ResponseRecorder, out any) {
	t.Helper()
	if response.Code < 200 || response.Code >= 300 {
		t.Fatalf("HTTP %d: %s", response.Code, response.Body.String())
	}
	if err := json.Unmarshal(response.Body.Bytes(), out); err != nil {
		t.Fatalf("JSON ответа: %v; %s", err, response.Body.String())
	}
}

func TestOwnerSettingsPreserveOmittedComicAliases(t *testing.T) {
	app := newApp(t, t.TempDir())
	api := httpapi.New(app)
	def, err := app.SaveSource(source.Definition{ID: "comics", Kind: "files", Path: t.TempDir(),
		ComicSeriesAliases: []book.ComicSeriesAlias{{Variant: "Night Coast", Series: "Берег"}}})
	if err != nil {
		t.Fatal(err)
	}
	settings := app.Config()
	settings.Sources[0].ComicSeriesAliases = nil
	decodeResponse(t, apiRequest(t, api, http.MethodPut, "/api/v1/settings", settings), &settings)
	if len(settings.Sources[0].ComicSeriesAliases) != 1 {
		t.Fatalf("старый клиент стёр подтверждённый вариант: %+v", settings.Sources)
	}
	var clear map[string]any
	decodeResponse(t, apiRequest(t, api, http.MethodGet, "/api/v1/settings", nil), &clear)
	clear["sources"].([]any)[0].(map[string]any)["comic_series_aliases"] = []any{}
	decodeResponse(t, apiRequest(t, api, http.MethodPut, "/api/v1/settings", clear), &settings)
	if source, err := app.FindSource(def.ID); err != nil || len(source.ComicSeriesAliases) != 0 {
		t.Fatalf("явная очистка варианта не применилась: %+v, %v", source, err)
	}
}

func TestStalePositionSavePreservesLatestState(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "Позиция.txt")
	if err := os.WriteFile(file, []byte("Заголовок\n\nПервый блок.\n\nВторой блок."), 0600); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "profile")
	app := newApp(t, data)
	api := httpapi.New(app)
	var def source.Definition
	decodeResponse(t, apiRequest(t, api, http.MethodPost, "/api/v1/sources", source.Definition{Kind: "files", Path: file, Enabled: true}), &def)
	var job jobs.Snapshot
	decodeResponse(t, apiRequest(t, api, http.MethodPost, "/api/v1/sources/"+def.ID+"/scan", nil), &job)
	if job = awaitJob(t, app, job); job.State != "completed" {
		t.Fatal(job)
	}
	var page catalog.Page[catalog.Record]
	decodeResponse(t, apiRequest(t, api, http.MethodGet, "/api/v1/books", nil), &page)
	if page.Total != 1 {
		t.Fatalf("получено %d книг", page.Total)
	}
	path := "/api/v1/books/" + page.Items[0].ID
	var session service.ReadingSession
	decodeResponse(t, apiRequest(t, api, http.MethodPost, path+"/open", nil), &session)
	base := page.Items[0].State.Position
	old := book.Position{ContentID: session.ContentID, Block: 1, Fraction: 0.1}
	latest := book.Position{ContentID: session.ContentID, Block: 2, Fraction: 0.4}
	var record catalog.Record
	decodeResponse(t, apiRequest(t, api, http.MethodPatch, path+"/state", map[string]any{"status": "unread"}), &record)
	decodeResponse(t, apiRequest(t, api, http.MethodPatch, path+"/state", map[string]any{"position": latest, "position_base": base}), &record)
	stale := apiRequest(t, api, http.MethodPatch, path+"/state", map[string]any{"position": old, "position_base": base})
	if stale.Code != http.StatusConflict {
		t.Fatalf("устаревшее сохранение: HTTP %d: %s", stale.Code, stale.Body)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	api = httpapi.New(newApp(t, data))
	decodeResponse(t, apiRequest(t, api, http.MethodGet, path, nil), &record)
	if record.State.Position != latest || record.State.Status != "unread" {
		t.Fatalf("после открытия профиля: %+v", record.State)
	}
}

func TestHTTPImportSearchReadAnnotateAndValidation(t *testing.T) {
	root := t.TempDir()
	filename := filepath.Join(root, "Заметки.txt")
	if err := os.WriteFile(filename, []byte("Заметки\n\nПервое наблюдение о языке и чтении.\n\n<script>alert('literal text')</script>\n"), 0600); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, filepath.Join(root, "data"))
	handler := httpapi.New(app)
	var def source.Definition
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/sources", source.Definition{Kind: "files", Path: filename, Enabled: true}), &def)
	var task jobs.Snapshot
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/sources/"+def.ID+"/scan", nil), &task)
	if done := awaitJob(t, app, task); done.State != "completed" {
		t.Fatal(done)
	}
	var page catalog.Page[catalog.Record]
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/books?q=Заметки&limit=10", nil), &page)
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("поиск HTTP: %+v", page)
	}
	id := page.Items[0].ID
	var session service.ReadingSession
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/books/"+id+"/open", nil), &session)
	if session.ContentID == "" || session.ChapterCount == 0 {
		t.Fatal("сессия чтения не создана")
	}
	var chapter book.Chapter
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/reader/"+session.ID+"/chapters/0", nil), &chapter)
	if strings.Contains(strings.ToLower(chapter.HTML), "<script") {
		t.Fatal("текстовая книга содержит исполняемую разметку")
	}
	var search struct {
		Items []any `json:"items"`
		Total int   `json:"total"`
	}
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/reader/"+session.ID+"/search?q=наблюдение", nil), &search)
	if search.Total != 1 || len(search.Items) != 1 {
		t.Fatalf("поиск внутри книги: %+v", search)
	}
	position := book.Position{ContentID: session.ContentID, Chapter: 0, Block: 0, Page: 1, Fraction: 0.35}
	favorite := true
	var record catalog.Record
	decodeResponse(t, apiRequest(t, handler, http.MethodPatch, "/api/v1/books/"+id+"/state", catalog.StatePatch{Favorite: &favorite, Position: &position}), &record)
	if !record.State.Favorite || record.State.Position.Fraction != 0.35 {
		t.Fatal("изменение чтения через HTTP потеряно")
	}
	var annotation catalog.Annotation
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/books/"+id+"/annotations", catalog.Annotation{Kind: "note", Title: "Мысль", Text: "Вернуться к наблюдению", Position: position}), &annotation)
	if annotation.ID == "" || annotation.BookID != id {
		t.Fatal("заметка не создана")
	}
	exported := apiRequest(t, handler, http.MethodGet, "/api/v1/annotations/export?format=json&book_id="+id, nil)
	var notes []catalog.Annotation
	decodeResponse(t, exported, &notes)
	if len(notes) != 1 || notes[0].Text != "Вернуться к наблюдению" {
		t.Fatal("экспорт заметок неполон")
	}
	bad := apiRequest(t, handler, http.MethodPatch, "/api/v1/books/"+id+"/state", map[string]any{"position": map[string]any{"fraction": 1.5}})
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("неверная позиция принята: %d", bad.Code)
	}
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/books/"+id, nil), &record)
	if record.State.Position.Fraction != 0.35 {
		t.Fatal("ошибочная команда изменила прогресс")
	}
	metadata := record.Metadata
	metadata.Title = "<script>Безопасный заголовок</script>"
	decodeResponse(t, apiRequest(t, handler, http.MethodPatch, "/api/v1/books/"+id+"/metadata", metadata), &record)
	cover := apiRequest(t, handler, http.MethodGet, "/api/v1/books/"+id+"/cover", nil)
	if cover.Code != http.StatusOK || !strings.Contains(cover.Header().Get("Content-Type"), "image/svg+xml") || strings.Contains(strings.ToLower(cover.Body.String()), "<script") {
		t.Fatal("типографическая обложка не экранирует заголовок")
	}
	request := httptest.NewRequest(http.MethodPatch, "http://localhost/api/v1/books/"+id+"/state", strings.NewReader(`{"favorite":false}`))
	request.RemoteAddr = "127.0.0.1:12345"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("мутация без заголовка клиента принята: %d", response.Code)
	}
	request = httptest.NewRequest(http.MethodGet, "http://untrusted.invalid/api/v1/health", nil)
	request.RemoteAddr = "127.0.0.1:12345"
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("неразрешённый Host принят: %d", response.Code)
	}
}

func TestHTTPRemoteAccessRevocationUsesPeerAddress(t *testing.T) {
	app := newApp(t, t.TempDir())
	settings := app.Config()
	settings.Server.AllowRemote = true
	settings.Server.Token = "integration-token-with-at-least-24-characters"
	if err := app.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(app)
	request := func(token string) int {
		req := httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/settings", nil)
		req.RemoteAddr = "198.51.100.42:12345"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response.Code
	}
	if code := request(""); code != http.StatusUnauthorized {
		t.Fatalf("удалённый запрос без токена принят: %d", code)
	}
	if code := request(settings.Server.Token); code != http.StatusOK {
		t.Fatalf("разрешённый удалённый запрос отклонён: %d", code)
	}
	settings.Server.AllowRemote = false
	if err := app.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if code := request(""); code != http.StatusForbidden {
		t.Fatalf("отключение удалённого доступа позволило обойти токен подменой Host: %d", code)
	}
	if code := apiRequest(t, handler, http.MethodGet, "/api/v1/settings", nil).Code; code != http.StatusOK {
		t.Fatalf("локальный доступ после отключения удалённого потерян: %d", code)
	}
}
