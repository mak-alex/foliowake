package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"libreshelf/book"
	"libreshelf/source"
	"libreshelf/web"
)

func TestOfflineComicIssueMetadataRefreshOnReconnect(t *testing.T) {
	const token = "offline-comic-test"
	id, replacedID, manualID := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)
	var comic bytes.Buffer
	writer := zip.NewWriter(&comic)
	page, err := writer.Create("01.png")
	if err != nil {
		t.Fatal(err)
	}
	if err = png.Encode(page, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(comic.Bytes()))
	series := book.Metadata{Series: "Берег", SeriesNumber: "007"}
	location := source.Locator{Path: "/collection/Берег 007.cbz"}
	var offline, detailsAvailable, positionSent atomic.Bool
	queuedID := strings.Repeat("d", 32)
	queuedPosition := book.Position{Page: 2, Fraction: .5}
	var proofCalls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Errorf("запрос без реквизитов профиля: %s", r.URL.Path)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/health":
			health := map[string]any{"ready": true, "version": "0.3.5"}
			if detailsAvailable.Load() && r.URL.Query().Get("comic_issue_details") == "1" {
				requested := r.URL.Query()["comic_alias_book"]
				if len(requested) > comicAliasBatchSize {
					t.Errorf("слишком большая порция выпусков: %d", len(requested))
				}
				found := make(map[string]book.ComicIssueDetails)
				for _, key := range requested {
					switch key {
					case id, replacedID, manualID:
						found[key] = series.ComicIssueDetails()
					}
				}
				health["comic_issue_details"] = found
			}
			_ = json.NewEncoder(w).Encode(health)
		case "/api/v1/books/" + queuedID + "/state":
			var update localPatch
			if r.Method != http.MethodPatch || json.NewDecoder(r.Body).Decode(&update) != nil ||
				update.Position == nil || *update.Position != queuedPosition {
				t.Errorf("неверная отправка сохранённой позиции: %+v", update)
			}
			positionSent.Store(true)
			_ = json.NewEncoder(w).Encode(localRecord{ID: queuedID, State: recordState{Position: queuedPosition}})
		case "/api/v1/books/" + id, "/api/v1/books/" + replacedID:
			if !positionSent.Load() {
				t.Error("сверка файла началась до отправки позиции")
			}
			if r.Method != http.MethodGet || r.Header.Get(web.ComicContentProofHeader) != digest {
				t.Errorf("запрос не сверил контрольную сумму выпуска: %s %s", r.Method, r.URL.Path)
			}
			if proofCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			if r.URL.Path == "/api/v1/books/"+replacedID {
				w.WriteHeader(http.StatusConflict)
				return
			}
			w.Header().Set(web.ComicContentProofHeader, digest)
			_ = json.NewEncoder(w).Encode(localRecord{ID: id, SourceID: "comics", Format: "cbz", Metadata: series, Location: location})
		default:
			t.Errorf("лишний сетевой запрос: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	open := func() *readerSession {
		s := newReaderSession(t.Context(), pairing{origin: origin, token: token}, server.Client())
		s.syncReady = make(chan struct{})
		if _, err := openOfflineSession(s, dataDir); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.close)
		return s
	}
	s := open()
	saved := localBook{Record: localRecord{ID: id, SourceID: "comics", Format: "cbz", Downloaded: true,
		Metadata: book.Metadata{Title: "Выпуск на устройстве", SeriesVolume: "9", Language: "en"},
		State:    recordState{Status: "reading", Rating: 4, Position: book.Position{ContentID: "sha256:" + digest, Page: 1}}},
		Bytes: int64(comic.Len()), Notes: json.RawMessage(`{"items":[{"id":"note","text":"Заметка на устройстве"}]}`)}
	for _, bookID := range []string{id, replacedID, manualID} {
		item := saved
		item.Record.ID = bookID
		if bookID == manualID {
			item.Record.MetadataState = "manual"
		}
		if err := os.WriteFile(filepath.Join(s.local.dir, localBookName(bookID, "cbz")), comic.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		s.local.mu.Lock()
		err := s.local.setLocked(bookID, item)
		s.local.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	const shelf = "my-offline-comics"
	s.local.mu.Lock()
	err = s.local.putShelfLocked(shelf, &shelfSnapshot{Collection: localCollection{ID: shelf, Name: "Комиксы"}, Members: map[string]bool{id: true}})
	s.local.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	s.syncOffline()
	if !s.online.Load() || proofCalls.Load() != 0 {
		t.Fatal("сведения об идентичности появились без поддержки сервера")
	}
	s.local.mu.Lock()
	for index := 1; index <= comicAliasBatchSize; index++ {
		filler := fmt.Sprintf("%032x", index)
		err = s.local.setLocked(filler, localBook{Record: localRecord{ID: filler, Format: "cbz"}})
		if err != nil {
			break
		}
	}
	s.local.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	detailsAvailable.Store(true)
	s.nextAliasRefresh = time.Now().Add(-time.Second)
	s.syncOffline()
	if proofCalls.Load() != 0 || s.comicAliasCursor != fmt.Sprintf("%032x", comicAliasBatchSize) {
		t.Fatal("первая порция не завершилась на последнем запрошенном выпуске")
	}
	s.local.mu.Lock()
	err = s.local.setLocked(queuedID, localBook{Pending: true, Record: localRecord{
		ID: queuedID, Format: "txt", State: recordState{Position: queuedPosition},
	}})
	s.local.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	s.syncOffline()
	s.syncOffline()
	if !positionSent.Load() || proofCalls.Load() != 1 || s.comicProofRetry.id != id || s.comicProofRetry.next.IsZero() {
		t.Fatal("сверка не дождалась повтора после временной ошибки")
	}
	s.comicProofRetry.next = time.Time{}
	s.syncOffline()
	s.syncOffline()
	if proofCalls.Load() != 3 {
		t.Fatalf("ожидались временная ошибка, успешная сверка и отказ для другого исходника: %d", proofCalls.Load())
	}
	s.nextAliasRefresh = time.Now().Add(-time.Second)
	s.syncOffline()
	s.syncOffline()
	if proofCalls.Load() != 3 {
		t.Fatal("плановая проверка повторила сверку несовпавшего исходника")
	}
	s.close()
	s = open()
	offline.Store(true)
	query := url.Values{"device": {"true"}, "search_scope": {"device"}, "q": {"Берег Vol 9 #7"}}
	response := httptest.NewRecorder()
	s.ServeHTTP(response, httptest.NewRequest(http.MethodGet, s.androidOrigin()+"/api/v1/books?"+query.Encode(), nil))
	var results localDirectoryPage[localRecord]
	if err := json.Unmarshal(response.Body.Bytes(), &results); err != nil || response.Code != http.StatusOK ||
		results.Total != 1 || len(results.Items) != 1 || results.Items[0].ID != id {
		t.Fatalf("обновлённый выпуск не найден после запуска без сети: HTTP %d, %s (%v)", response.Code, response.Body.String(), err)
	}
	synced, found := s.local.get(id)
	if !found || synced.Record.State != saved.Record.State || !bytes.Equal(synced.Notes, saved.Notes) ||
		!s.local.shelves[shelf].Members[id] ||
		synced.Record.Metadata.Title != saved.Record.Metadata.Title || synced.Record.Metadata.Language != "en" ||
		synced.Record.SeriesGroup != source.ComicSeriesGroup(synced.Record.Metadata, saved.Record.SourceID, location) {
		t.Fatalf("утрачено состояние или локальное описание выпуска: %+v", synced)
	}
	for _, bookID := range []string{replacedID, manualID} {
		item, found := s.local.get(bookID)
		if !found || item.Record.Metadata.SeriesNumber != "" {
			t.Fatalf("запись без совпавшего исходника или с ручной правкой изменилась: %+v", item)
		}
	}
	response = httptest.NewRecorder()
	s.ServeHTTP(response, httptest.NewRequest(http.MethodPost, s.androidOrigin()+"/api/v1/books/"+id+"/open", nil))
	var opened struct {
		BookID   string        `json:"book_id"`
		Position book.Position `json:"position"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &opened); err != nil || response.Code != http.StatusOK ||
		opened.BookID != id || opened.Position != saved.Record.State.Position {
		t.Fatalf("выпуск не открылся с сохранённой позиции: HTTP %d, %s (%v)", response.Code, response.Body.String(), err)
	}
	filename := s.local.localPath(synced)
	if current, err := os.ReadFile(filename); err != nil || !bytes.Equal(current, comic.Bytes()) {
		t.Fatalf("изменился сохранённый файл: %v", err)
	}
}
