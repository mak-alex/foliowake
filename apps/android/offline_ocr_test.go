package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/pdf"
	"libreshelf/reader"
	"libreshelf/source"
)

type ocrPDFTestHandler struct {
	format.Handler
}

func (ocrPDFTestHandler) Open(_ context.Context, path string) (*book.Document, error) {
	document, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return &book.Document{Format: "pdf", ContentID: fmt.Sprintf("sha256:%x", sha256.Sum256(document)),
		Capabilities: book.Capabilities{Text: true, FixedLayout: true}, Pages: 3,
		Chapters: []book.Chapter{{Blocks: []book.Block{{Text: "Встроенный текст"}}}, {}, {}}}, nil
}

func (ocrPDFTestHandler) ExtractPageText(_ context.Context, _ string, page int) (book.PageText, error) {
	if page == 2 {
		return book.PageText{}, nil
	}
	return book.PageText{Words: []book.PageTextWord{{Text: "Встроенный"}}}, nil
}

func TestPairedPDFOCRUsesOnlyMatchingRemoteReader(t *testing.T) {
	const localID = "11111111111111111111111111111111"
	const remoteID = "22222222222222222222222222222222"
	const token = "reader-ocr-fixture"
	pdfData, err := os.ReadFile("../../format/pdf/testdata/outline.pdf")
	if err != nil {
		t.Fatal(err)
	}
	contentID := fmt.Sprintf("sha256:%x", sha256.Sum256(pdfData))
	otherVersion := "sha256:" + strings.Repeat("a", 64)
	sameVersion := atomic.Bool{}
	sameVersion.Store(true)
	ready := atomic.Bool{}
	ambiguous := atomic.Bool{}
	var jobs, cancelled, opens, explicitReads, locates atomic.Int32
	ocrAnchor := book.Position{ContentID: contentID, Page: 1, Block: 1, Offset: 3, Quote: "Распознанный"}
	firstWord := book.Position{ContentID: contentID, Chapter: 1, Page: 2, Quote: "Распознанный"}
	movedWord := firstWord
	movedWord.Offset = 4
	remoteBook := "/api/v1/books/" + remoteID
	remoteReader := "/api/v1/reader/remote-pdf-session"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("X-LibreShelf-Client") != "android" {
			t.Error("запрос OCR потерял авторизацию устройства")
		}
		switch r.URL.Path {
		case remoteBook + "/open":
			opens.Add(1)
			version := contentID
			if !sameVersion.Load() {
				version = otherVersion
			}
			offlineJSON(w, 200, onlineReader{ID: "remote-pdf-session", BookID: remoteID, ContentID: version,
				Capabilities: book.Capabilities{FixedLayout: true}})
		case remoteBook + "/ocr":
			expected := r.URL.Query().Get("content_id")
			switch r.Method {
			case http.MethodPost:
				var input struct {
					ContentID string `json:"content_id"`
					Language  string `json:"language"`
				}
				if json.NewDecoder(r.Body).Decode(&input) != nil || input.Language != "ru" {
					t.Error("запрос на распознавание потерял параметры")
				}
				expected = input.ContentID
				jobs.Add(1)
			case http.MethodDelete:
				cancelled.Add(1)
			}
			if expected != contentID {
				t.Errorf("на сервер передан иной ContentID: %q", expected)
			}
			offlineJSON(w, 200, map[string]any{"languages": []string{"ru"}, "ready": ready.Load()})
		case remoteReader + "/search", remoteReader + "/pages/1/text":
			if r.URL.Query().Get("ocr") != "true" || !ready.Load() {
				t.Error("Android запросил серверный слой без явного флага или готового OCR")
			}
			explicitReads.Add(1)
			if strings.HasSuffix(r.URL.Path, "/text") {
				offlineJSON(w, 200, book.PageText{Page: 1, Width: 100, Height: 100, Words: []book.PageTextWord{{Text: "Распознанный", XMin: .1, YMin: .2, XMax: .3, YMax: .4}}})
			} else {
				offlineJSON(w, 200, map[string]any{"total": 1, "items": []map[string]any{{"chapter": 0, "block": 0, "text": "Распознанный текст"}}})
			}
		case remoteReader + "/locate":
			var anchor book.Position
			if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" ||
				json.NewDecoder(r.Body).Decode(&anchor) != nil || (anchor != ocrAnchor && anchor != firstWord) || !ready.Load() {
				t.Error("OCR получил неверную позицию или запрос до готовности")
			}
			locates.Add(1)
			if anchor == firstWord {
				if ambiguous.Load() {
					offlineJSON(w, 200, reader.AnnotationLocation{Status: "unresolved", Position: anchor})
					return
				}
				offlineJSON(w, 200, reader.AnnotationLocation{Status: "reattached", Position: movedWord})
				return
			}
			offlineJSON(w, 200, reader.AnnotationLocation{Status: "exact", Position: anchor})
		case remoteReader:
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("лишний запрос: %s %s", r.Method, r.URL)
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
	data := t.TempDir()
	s.local, err = openLocalLibrary(data, "test", false)
	if err != nil {
		t.Fatal(err)
	}
	s.local.reader.Close()
	registry := format.NewRegistry()
	if err := registry.Register(ocrPDFTestHandler{Handler: pdf.New(format.Options{})}); err != nil {
		t.Fatal(err)
	}
	s.local.reader, err = reader.New(registry, source.NewResolver(source.ResolveOptions{}), reader.Options{CacheDir: filepath.Join(data, "ocr-fixture-render")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.local.reader.Close)
	saved := localBook{Record: localRecord{ID: localID, Format: "pdf", DeviceBook: true, State: recordState{Status: "reading"}},
		Bytes: int64(len(pdfData)), ImportTarget: s.local.profileKey, RemoteID: remoteID}
	if err := os.WriteFile(filepath.Join(s.local.bookDir(saved.Record), localBookName(localID, "pdf")), pdfData, 0600); err != nil {
		t.Fatal(err)
	}
	s.local.books[localID] = saved
	s.online.Store(true)

	call := func(method, path, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, s.androidOrigin()+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: HTTP %d вместо %d, %s", method, path, w.Code, status, w.Body)
		}
		return w.Body.String()
	}
	localBook := "/api/v1/books/" + localID
	statusQuery := "?content_id=" + url.QueryEscape(contentID)
	call(http.MethodGet, localBook+"/ocr"+statusQuery, "", 409)
	open := func() string {
		t.Helper()
		var session onlineReader
		result := call(http.MethodPost, localBook+"/open?device=true", "", 200)
		if json.Unmarshal([]byte(result), &session) != nil || session.ID == "" || session.ContentID != contentID {
			t.Fatalf("устройство открыло другой PDF: %s", result)
		}
		return "/api/v1/reader/" + session.ID
	}
	path := open()
	embedded := func(target, query string) {
		t.Helper()
		if got := call(http.MethodGet, target+"/pages/1/text"+query, "", 200); !strings.Contains(got, "Встроенный") {
			t.Fatalf("исходный текст страницы пропал: %s", got)
		}
	}
	embedded(path, "")
	if opens.Load() != 0 {
		t.Fatal("обычное чтение локальной копии открыло серверную сессию")
	}
	locate := func(path string, anchor book.Position, status string) {
		t.Helper()
		body, err := json.Marshal(anchor)
		if err != nil {
			t.Fatal(err)
		}
		result := call(http.MethodPost, path+"/locate", string(body), 200)
		var location reader.AnnotationLocation
		expected := anchor
		if status == "reattached" {
			expected = movedWord
		}
		if json.Unmarshal([]byte(result), &location) != nil || location.Status != status || location.Position != expected {
			t.Fatalf("позиция %s не восстановилась: %s", status, result)
		}
	}
	locate(path, book.Position{ContentID: contentID, Page: 1, Offset: 1}, "exact")
	if opens.Load() != 0 {
		t.Fatal("локальная привязка потребовала сервер")
	}
	locate(path, ocrAnchor, "unresolved")
	if got := call(http.MethodGet, localBook+"/ocr"+statusQuery, "", 200); !strings.Contains(got, "\"ready\":false") {
		t.Fatalf("неготовое OCR выдано за завершённое: %s", got)
	}
	call(http.MethodGet, localBook+"/ocr?content_id="+url.QueryEscape(otherVersion), "", 409)
	call(http.MethodPost, localBook+"/ocr"+statusQuery, fmt.Sprintf("{\"content_id\":%q,\"language\":\"ru\"}", otherVersion), 409)
	call(http.MethodPost, localBook+"/ocr"+statusQuery, fmt.Sprintf("{\"content_id\":%q,\"language\":\"ru\"}", contentID), 200)
	embedded(path, "?ocr=true")
	if got := call(http.MethodGet, path+"/search?q=Встроенный&ocr=true", "", 200); !strings.Contains(got, "\"total\":1") {
		t.Fatalf("поиск до готовности OCR потерял встроенный текст: %s", got)
	}
	ready.Store(true)
	locate(path, ocrAnchor, "exact")
	locate(path, firstWord, "reattached")
	ambiguous.Store(true)
	locate(path, firstWord, "unresolved")
	bookmark := book.Position{ContentID: contentID, Chapter: 1, Page: 2}
	locate(path, bookmark, "exact")
	locate(path, book.Position{ContentID: contentID, Page: 1, Quote: "Встроенный"}, "exact")
	locate(path, book.Position{ContentID: contentID, Chapter: 2, Page: 3, Quote: "Встроенный"}, "exact")
	otherAnchor := ocrAnchor
	otherAnchor.ContentID = otherVersion
	locate(path, otherAnchor, "unresolved")
	embedded(path, "")
	if got := call(http.MethodGet, path+"/search?q=Распознанный&ocr=true", "", 200); !strings.Contains(got, "Распознанный") {
		t.Fatalf("готовый серверный OCR недоступен в поиске: %s", got)
	}
	var layer book.PageText
	result := call(http.MethodGet, path+"/pages/1/text?ocr=true", "", 200)
	if json.Unmarshal([]byte(result), &layer) != nil || len(layer.Words) != 1 || layer.Words[0].Text != "Распознанный" || layer.Words[0].XMin != .1 || layer.Words[0].YMax != .4 {
		t.Fatalf("координаты OCR не прошли через Android: %s", result)
	}
	call(http.MethodDelete, localBook+"/ocr"+statusQuery, "", 200)
	if jobs.Load() != 1 || cancelled.Load() != 1 || explicitReads.Load() != 2 || opens.Load() != 1 {
		t.Fatal("лишняя задача или запрос к серверному слою")
	}

	s.online.Store(false)
	locate(path, ocrAnchor, "unresolved")
	locate(path, firstWord, "exact")
	embedded(path, "?ocr=true")
	call(http.MethodGet, localBook+"/ocr"+statusQuery, "", 503)
	s.online.Store(true)
	sameVersion.Store(false)
	unmatched := open()
	call(http.MethodDelete, path, "", 204)
	locate(unmatched, ocrAnchor, "unresolved")
	embedded(unmatched, "?ocr=true")
	call(http.MethodGet, localBook+"/ocr"+statusQuery, "", 409)
	if explicitReads.Load() != 2 {
		t.Fatal("с устройства запросили OCR другой версии PDF")
	}
	sameVersion.Store(true)
	saved.ImportTarget = "другой профиль"
	s.local.books[localID] = saved
	opened := opens.Load()
	otherProfile := open()
	locate(otherProfile, ocrAnchor, "unresolved")
	embedded(otherProfile, "?ocr=true")
	call(http.MethodGet, localBook+"/ocr"+statusQuery, "", 404)
	if opens.Load() != opened || locates.Load() != 3 {
		t.Fatal("локальный PDF связали с другим профилем или версией")
	}
}
