package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"libreshelf/book"
)

func TestNarrationRoutesCachedBookThroughPairedServer(t *testing.T) {
	const bookID = "aabbccdd11223344556677889900aaaa"
	const token = "123456789abcdefghijklmnopqrstuvwx"
	const requestBody = `{"chapter":0,"block":0,"start":0,"end":5,"voice":"voice01"}`
	var activeReader atomic.Bool
	var ready atomic.Bool
	var mismatch atomic.Bool
	var busy atomic.Bool
	var opens atomic.Int32
	var audio atomic.Int32
	var accepted atomic.Pointer[string]
	var closes atomic.Int32
	var contentID atomic.Pointer[string]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("потеряна авторизация домашнего сервера")
		}
		switch r.URL.Path {
		case "/api/v1/health":
			offlineJSON(w, 200, map[string]any{"version": "test", "ready": ready.Load()})
		case "/api/v1/reading/continue":
			offlineJSON(w, 200, emptyOfflinePage())
		case "/api/v1/books/" + bookID:
			offlineJSON(w, 200, localRecord{ID: bookID, Format: "txt", State: recordState{Status: "reading"}})
		case "/api/v1/books/" + bookID + "/download":
			_, _ = io.WriteString(w, "Проверка озвучки. Следующая фраза.")
		case "/api/v1/books/" + bookID + "/open":
			id := ""
			if value := contentID.Load(); value != nil {
				id = *value
			}
			if mismatch.Load() {
				id = "other-version"
			}
			opens.Add(1)
			activeReader.Store(true)
			offlineJSON(w, 200, map[string]any{"id": "test-remote-reader", "book_id": bookID, "content_id": id, "capabilities": book.Capabilities{Text: true}})
		case "/api/v1/narration/voices":
			_, _ = io.WriteString(w, `{"voices":[{"id":"voice01","label":"Голос"}]}`)
		case "/api/v1/reader/test-remote-reader/narration":
			audio.Add(1)
			format := r.Header.Get("Accept")
			accepted.Store(&format)
			if !activeReader.Load() {
				http.NotFound(w, r)
				return
			}
			if busy.Load() {
				http.Error(w, "Плеер временно занят", http.StatusServiceUnavailable)
				return
			}
			body, _ := io.ReadAll(r.Body)
			if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" || string(body) != requestBody {
				t.Error("диапазон книги или формат запроса изменён")
			}
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = io.WriteString(w, "RIFFsample")
		case "/api/v1/reader/test-remote-reader":
			closes.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := newReaderSession(t.Context(), pairing{origin: origin, token: token}, server.Client())
	t.Cleanup(s.close)
	s.local, err = openLocalLibrary(t.TempDir(), "test", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.local.reader.Close)
	request := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, s.androidOrigin()+path, strings.NewReader(body))
		req.Header.Set("Accept", "audio/ogg, audio/wav")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: %d вместо %d, %s", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	if got := request(http.MethodGet, "/api/v1/narration/voices", "", 200).Body.String(); !strings.Contains(got, `"voices":[]`) {
		t.Fatalf("в автономном режиме список голосов должен быть пуст: %s", got)
	}
	ready.Store(true)
	if err := s.probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	var opened struct {
		ID        string `json:"id"`
		ContentID string `json:"content_id"`
	}
	if err := json.Unmarshal(request(http.MethodPost, "/api/v1/books/"+bookID+"/open", `{}`, 200).Body.Bytes(), &opened); err != nil || opened.ID == "" || opened.ContentID == "" {
		t.Fatalf("локальная книга не открыта: %+v, %v", opened, err)
	}
	publicationVersion := opened.ContentID
	contentID.Store(&publicationVersion)
	if opens.Load() != 0 {
		t.Fatal("дистанционный сеанс появился до запроса озвучки")
	}
	route := "/api/v1/reader/" + opened.ID
	got := request(http.MethodPost, route+"/narration", requestBody, 200)
	if got.Header().Get("Content-Type") != "audio/wav" || got.Body.String() != "RIFFsample" {
		t.Fatalf("звук не получен: %s", got.Body.String())
	}
	if format := *accepted.Load(); format != "audio/ogg, audio/wav" {
		t.Fatalf("формат обычного устройства изменён: %s", format)
	}
	s.compatibilityAudio = true
	request(http.MethodPost, route+"/narration", requestBody, 200)
	if format := *accepted.Load(); format != "audio/wav" {
		t.Fatalf("для BOOX требуется поток WAV, запрошено %s", format)
	}
	if opens.Load() != 1 || audio.Load() != 2 {
		t.Fatal("дистанционный сеанс не использован повторно")
	}
	activeReader.Store(false)
	request(http.MethodPost, route+"/narration", requestBody, 200)
	if opens.Load() != 2 || audio.Load() != 4 {
		t.Fatal("истёкшая дистанционная сессия не восстановлена")
	}
	busy.Store(true)
	request(http.MethodPost, route+"/narration", requestBody, 503)
	if !s.online.Load() {
		t.Fatal("занятость озвучки повлияла на доступ к библиотеке")
	}
	busy.Store(false)
	request(http.MethodDelete, route, "", 204)
	if closes.Load() != 1 {
		t.Fatal("дистанционный сеанс не закрыт")
	}
	mismatch.Store(true)
	if err := json.Unmarshal(request(http.MethodPost, "/api/v1/books/"+bookID+"/open", `{}`, 200).Body.Bytes(), &opened); err != nil {
		t.Fatal(err)
	}
	route = "/api/v1/reader/" + opened.ID
	request(http.MethodPost, route+"/narration", requestBody, 409)
	if opens.Load() != 3 || audio.Load() != 5 {
		t.Fatal("озвучка использовала отличающуюся редакцию")
	}
	ready.Store(false)
	if err := s.probe(t.Context()); err == nil {
		t.Fatal("устройство не перешло в автономный режим")
	}
	request(http.MethodPost, route+"/narration", requestBody, 503)
	if opens.Load() != 3 || audio.Load() != 5 {
		t.Fatal("озвучка должна учитывать доступность сети до обращения к серверу")
	}
}
