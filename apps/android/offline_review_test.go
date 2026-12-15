package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"libreshelf/book"
)

func TestOfflineReviewCardRestartsAndSyncs(t *testing.T) {
	const noteID = "1732aac37bf643cea012790bb5cbce63"
	const route = "/api/v1/annotations/" + noteID
	card := book.ReviewCard{Question: "Где маяк?", Answer: "На берегу.\nДалеко.", DueAt: 2000000000000, Step: 1}
	received := make(chan localAnnotation, 2)
	var supportsCards atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			offlineJSON(w, http.StatusOK, map[string]any{"ready": true, "version": "test", "offline_writes": true, "review_cards": supportsCards.Load()})
			return
		}
		var note localAnnotation
		if r.Method != http.MethodPatch || r.URL.Path != route || json.NewDecoder(r.Body).Decode(&note) != nil {
			http.NotFound(w, r)
			return
		}
		received <- note
		if !supportsCards.Load() {
			note.Review = nil
		}
		note.UpdatedAt = 20
		offlineJSON(w, http.StatusOK, note)
	}))
	t.Cleanup(server.Close)
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	open := func(profile string) *readerSession {
		t.Helper()
		session := newReaderSession(t.Context(), pairing{origin: origin, accountID: profile}, server.Client())
		session.syncReady = make(chan struct{})
		if _, err := openOfflineSession(session, data); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(session.close)
		session.online.Store(false)
		return session
	}
	session := open("review-profile")
	fixture := discoveryFixture("a", "Атлас", "ru", "", "", 0)
	note := localAnnotation{ID: noteID, BookID: fixture.Record.ID, UpdatedAt: 10, Kind: "note", Text: "Источник", Tags: []string{"курс истории"}}
	fixture.Notes, err = json.Marshal(annotationPage{Items: []localAnnotation{note}})
	if err != nil {
		t.Fatal(err)
	}
	storeDiscoveryFixture(t, session.local, fixture, true)
	request := func(s *readerSession, method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(method, s.androidOrigin()+path, strings.NewReader(body))
		s.ServeHTTP(recorder, req)
		if recorder.Code != status {
			t.Fatalf("HTTP %d, ожидался %d: %s", recorder.Code, status, recorder.Body)
		}
		return recorder
	}
	body, _ := json.Marshal(map[string]any{"review": card, "updated_at_base": note.UpdatedAt})
	request(session, http.MethodPatch, route, string(body), http.StatusOK)
	request(session, http.MethodPatch, route, string(body), http.StatusConflict)
	session.close()

	const cards = "/api/v1/annotations?cards=true&notes_scope=device"
	other := open("other-profile")
	if raw := request(other, http.MethodGet, cards, "", http.StatusOK).Body.String(); strings.Contains(raw, noteID) {
		t.Fatalf("Карточка видна в другом профиле: %s", raw)
	}
	other.close()
	session = open("review-profile")
	var page annotationPage
	response := request(session, http.MethodGet, cards, "", http.StatusOK)
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || len(page.Items) != 1 || len(page.PendingIDs) != 1 {
		t.Fatalf("Карточка не восстановилась после перезапуска: %s, %v", response.Body, err)
	}
	saved := page.Items[0]
	if saved.ID != noteID || saved.Review == nil || *saved.Review != card || saved.Text != note.Text ||
		len(saved.Tags) != 1 || saved.Tags[0] != note.Tags[0] {
		t.Fatalf("Неверные данные сохранённой карточки: %+v", saved)
	}
	downloaded := false
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, session.androidOrigin()+"/api/v1/android/notes-export?format=tsv&notes_scope=device", nil)
	session.saveNotesExport(recorder, req, func(path, name string) (string, error) {
		raw, err := os.ReadFile(path)
		if err != nil || name != "foliowake-cards.tsv" || !strings.Contains(string(raw), card.Answer) ||
			!strings.Contains(string(raw), "libreshelf://annotation/"+noteID+"\"\t\"курс_истории") {
			t.Fatalf("Неверная локальная выгрузка %s: %s, %v", name, raw, err)
		}
		downloaded = true
		return path, nil
	})
	if !downloaded || recorder.Code != http.StatusNoContent {
		t.Fatalf("Не открылось сохранение TSV: %s", recorder.Body)
	}
	const serverCards = "/api/v1/annotations?cards=true&notes_scope=server"
	const serverExport = "/api/v1/annotations/export?format=tsv&notes_scope=server"
	request(session, http.MethodGet, serverExport, "", http.StatusServiceUnavailable)
	if err := session.probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	request(session, http.MethodGet, serverCards, "", http.StatusConflict)
	request(session, http.MethodGet, serverExport, "", http.StatusConflict)
	session.syncLocalNotes()
	response = request(session, http.MethodGet, cards, "", http.StatusOK)
	page = annotationPage{}
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || len(page.Items) != 1 || len(page.PendingIDs) != 1 ||
		page.Items[0].Review == nil || *page.Items[0].Review != card || len(received) != 0 {
		t.Fatalf("Старый сервер потерял или принял карточку как правку без карточки: %s, %v", response.Body, err)
	}
	session.close()
	session = open("review-profile")
	supportsCards.Store(true)
	if err := session.probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	session.syncLocalNotes()
	select {
	case synced := <-received:
		if synced.ID != noteID || synced.Review == nil || *synced.Review != card || synced.Text != note.Text {
			t.Fatalf("Неверная синхронизация: %+v", synced)
		}
	default:
		t.Fatal("Карточка не отправлена")
	}
	if session.local.hasPendingNoteChanges(fixture.Record.ID) {
		t.Fatal("Подтверждённая карточка осталась ожидающей отправки")
	}

	note.UpdatedAt = 30
	legacyNotes, err := json.Marshal(annotationPage{Items: []localAnnotation{note}})
	if err != nil {
		t.Fatal(err)
	}
	session.cacheBookNotes(fixture.Record.ID, legacyNotes, session.local.currentNotesRevision())
	session.close()
	session = open("review-profile")
	response = request(session, http.MethodGet, cards, "", http.StatusOK)
	page = annotationPage{}
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || len(page.Items) != 1 || len(page.PendingIDs) != 0 ||
		page.Items[0].UpdatedAt != note.UpdatedAt || page.Items[0].Review == nil || *page.Items[0].Review != card {
		t.Fatalf("Обновление старым сервером изменило сохранённую карточку: %s, %v", response.Body, err)
	}
}
