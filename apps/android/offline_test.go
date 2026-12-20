package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"libreshelf/book"
	"libreshelf/config"
)

func TestAndroidFacetsDistinguishServerAndDevice(t *testing.T) {
	const facetsURL = "/api/v1/facets"
	reachable := atomic.Bool{}
	reachable.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !reachable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/api/v1/health":
			io.WriteString(w, `{"version":"test","ready":true}`)
		case facetsURL:
			io.WriteString(w, `{"total":2,"genres":[{"value":"history","count":2}],"languages":[{"value":"en","count":2}],"formats":[{"value":"epub","count":2}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	session := newReaderSession(t.Context(), pairing{origin: origin}, server.Client())
	defer session.close()
	session.local, err = openLocalLibrary(t.TempDir(), "test", false)
	if err != nil {
		t.Fatal(err)
	}
	defer session.local.reader.Close()

	path := filepath.Join(t.TempDir(), "книга.fb2")
	const fixture = `<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><description><title-info><genre>love_contemporary</genre><book-title>Локальная книга</book-title><lang>ru</lang></title-info></description><body><section><p>Текст книги.</p></section></body></FictionBook>`
	if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	id, err := session.importLocal(t.Context(), path, "книга.fb2")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		online, device          bool
		total                   int64
		genre, language, format string
	}{
		{true, false, 2, "history", "en", "epub"},
		{true, true, 1, "love_contemporary", "ru", "fb2"},
		{false, false, 1, "love_contemporary", "ru", "fb2"},
		{true, false, 2, "history", "en", "epub"},
	} {
		reachable.Store(want.online)
		if err := session.probe(t.Context()); (err == nil) != want.online {
			t.Fatalf("доступность сервера %t: %v", want.online, err)
		}
		w := httptest.NewRecorder()
		endpoint := session.androidOrigin() + facetsURL
		if want.device {
			endpoint += "?device=true"
		}
		session.ServeHTTP(w, httptest.NewRequest(http.MethodGet, endpoint, nil))
		type facetCount struct {
			Value string
			Label string
			Count int64
		}
		var result struct {
			Genres, Languages, Formats []facetCount
			Total                      int64
			Offline                    bool
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != http.StatusOK {
			t.Fatalf("фасеты: %d, %s, %v", w.Code, w.Body.String(), err)
		}
		matches := func(items []facetCount, value string) bool {
			return len(items) == 1 && items[0].Value == value && items[0].Count == want.total
		}
		if result.Offline != (!want.online || want.device) || result.Total != want.total || !matches(result.Genres, want.genre) ||
			!matches(result.Languages, want.language) || !matches(result.Formats, want.format) {
			t.Fatalf("доступность сервера %t: %s", want.online, w.Body.String())
		}
		if !want.online {
			if result.Genres[0].Label != "Современные любовные романы" {
				t.Fatalf("название локального жанра: %q", result.Genres[0].Label)
			}
			books := httptest.NewRecorder()
			session.ServeHTTP(books, httptest.NewRequest(http.MethodGet, session.androidOrigin()+"/api/v1/books?genre=love_contemporary&language=ru&format=fb2", nil))
			if books.Code != http.StatusOK || !strings.Contains(books.Body.String(), id) {
				t.Fatalf("фильтр локальной книги: %d, %s", books.Code, books.Body.String())
			}
		}
	}
}

func TestOfflineReaderSurvivesRestartAndSynchronizesPosition(t *testing.T) {
	const id = "aabbccdd11223344556677889900aaaa"
	const file = `<?xml version="1.0"?><FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><description><title-info><book-title>Offline book</book-title><lang>ru</lang></title-info></description><body><section><title><p>First</p></title><p>Opening.</p></section><section><title><p>Second</p></title><p>Offline passage.</p></section></body></FictionBook>`
	var lock sync.Mutex
	reachable := true
	var remote book.Position
	remoteStatus := "reading"
	var writes int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		defer lock.Unlock()
		if !reachable {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		record := map[string]any{"id": id, "format": "fb2", "metadata": map[string]any{"title": "Offline book"}, "availability": "present", "state": map[string]any{"status": remoteStatus, "position": remote}}
		switch r.URL.Path {
		case "/api/v1/health":
			json.NewEncoder(w).Encode(map[string]any{"version": "test", "ready": true, "offline_writes": true})
		case "/api/v1/reading/continue":
			json.NewEncoder(w).Encode(map[string]any{"items": []any{record}})
		case "/api/v1/books/" + id:
			json.NewEncoder(w).Encode(record)
		case "/api/v1/books/" + id + "/download":
			io.WriteString(w, file)
		case "/api/v1/books/" + id + "/state":
			var patch localPatch
			if err := json.NewDecoder(r.Body).Decode(&patch); err != nil || patch.Base != nil && *patch.Base != remote {
				w.WriteHeader(http.StatusConflict)
				return
			}
			if patch.Position != nil {
				remote = *patch.Position
			}
			if patch.Status != nil {
				remoteStatus = *patch.Status
			}
			writes++
			record["state"] = map[string]any{"status": remoteStatus, "position": remote}
			json.NewEncoder(w).Encode(record)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	pair := pairing{origin: origin, token: strings.Repeat("a", 32)}
	data := t.TempDir()
	open := func(p pairing) *readerSession {
		t.Helper()
		s, err := newOfflineSession(t.Context(), p, server.Client(), data)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.close)
		return s
	}
	request := func(s *readerSession, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, s.androidOrigin()+path, strings.NewReader(body))
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d, body: %s", method, path, w.Code, w.Body.String())
		}
		return w
	}
	s := open(pairing{})
	request(s, http.MethodGet, "/api/v1/settings", "", 200)
	request(s, http.MethodGet, "/api/v1/books", "", 200)
	s.close()
	s = open(pair)
	if err = s.probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	first := request(s, http.MethodPost, "/api/v1/books/"+id+"/open", `{}`, 200)
	var reading struct {
		ID      string        `json:"id"`
		Content string        `json:"content_id"`
		Pos     book.Position `json:"position"`
	}
	if err = json.Unmarshal(first.Body.Bytes(), &reading); err != nil || reading.ID == "" || reading.Content == "" {
		t.Fatalf("reading: %s (%v)", first.Body.String(), err)
	}
	lock.Lock()
	reachable = false
	lock.Unlock()
	chapter := request(s, http.MethodGet, "/api/v1/reader/"+reading.ID+"/chapters/1", "", 200)
	if !strings.Contains(chapter.Body.String(), "Offline passage.") {
		t.Fatal(chapter.Body.String())
	}
	position := book.Position{Chapter: 1, Fraction: .5, ContentID: reading.Content}
	body, _ := json.Marshal(map[string]book.Position{"position": position, "position_base": {}})
	request(s, http.MethodPatch, "/api/v1/books/"+id+"/state", string(body), 200)
	s.close()
	s = open(pair)
	local := request(s, http.MethodGet, "/api/v1/books?status=reading", "", 200)
	if !strings.Contains(local.Body.String(), id) {
		t.Fatal(local.Body.String())
	}
	second := request(s, http.MethodPost, "/api/v1/books/"+id+"/open", `{}`, 200)
	if err = json.Unmarshal(second.Body.Bytes(), &reading); err != nil || reading.Pos.Chapter != 1 {
		t.Fatalf("position: %s (%v)", second.Body.String(), err)
	}
	lock.Lock()
	reachable = true
	lock.Unlock()
	s.syncOffline()
	lock.Lock()
	if remote != position || writes != 1 {
		lock.Unlock()
		t.Fatalf("remote: %+v, writes: %d", remote, writes)
	}
	reachable = false
	lock.Unlock()
	another := position
	another.Offset = 7
	body, _ = json.Marshal(map[string]book.Position{"position": another, "position_base": position})
	request(s, http.MethodPatch, "/api/v1/books/"+id+"/state", string(body), 200)
	otherDevice := position
	otherDevice.Offset = 11
	lock.Lock()
	remote, reachable = otherDevice, true
	lock.Unlock()
	s.syncOffline()
	if conflicts := request(s, http.MethodGet, "/android/conflicts", "", 200).Body.String(); !strings.Contains(conflicts, id) || !strings.Contains(conflicts, `"format":"fb2"`) || !strings.Contains(conflicts, `"offset":11`) || !strings.Contains(conflicts, `"offset":7`) {
		t.Fatalf("обе позиции должны сохраняться: %s", conflicts)
	}
	lock.Lock()
	if remote != otherDevice || writes != 1 {
		lock.Unlock()
		t.Fatal("Автоматическая синхронизация перезаписала более новую позицию")
	}
	lock.Unlock()
	request(s, http.MethodPost, "/android/conflicts/"+id, `{"keep":"local"}`, 200)
	s.syncOffline()
	lock.Lock()
	confirmed, confirmedWrites := remote, writes
	reachable = false
	lock.Unlock()
	if confirmed != another || confirmedWrites != 2 {
		t.Fatalf("не подтверждён выбор позиции: %+v, запись %d", confirmed, confirmedWrites)
	}
	request(s, http.MethodPatch, "/api/v1/books/"+id+"/state", `{"status":"unread","status_base":"finished"}`, http.StatusConflict)
	removed := request(s, http.MethodPatch, "/api/v1/books/"+id+"/state", `{"status":"unread","status_base":"reading"}`, http.StatusOK)
	var cached struct {
		localRecord
		Pending bool `json:"state_pending"`
	}
	if err := json.Unmarshal(removed.Body.Bytes(), &cached); err != nil || cached.State.Status != "unread" || cached.State.Position != another || !cached.Pending {
		t.Fatalf("снятие статуса изменило сохранённую позицию: %+v (%v)", cached.State, err)
	}
	s.online.Store(false)
	stats := request(s, http.MethodGet, "/api/v1/stats", "", http.StatusOK)
	if !strings.Contains(stats.Body.String(), `"reading":0`) {
		t.Fatalf("офлайн-счётчик сохранил прежний статус: %s", stats.Body)
	}
	status := request(s, http.MethodGet, "/android/status", "", http.StatusOK)
	if !strings.Contains(status.Body.String(), `"pending_book_states":["`+id+`"]`) {
		t.Fatalf("не отображена отложенная синхронизация статуса: %s", status.Body)
	}
	lock.Lock()
	reachable = true
	lock.Unlock()
	s.syncOffline()
	status = request(s, http.MethodGet, "/android/status", "", http.StatusOK)
	if !strings.Contains(status.Body.String(), `"pending_book_states":[]`) {
		t.Fatalf("синхронизация статуса осталась в очереди: %s", status.Body)
	}
	lock.Lock()
	defer lock.Unlock()
	if remoteStatus != "unread" || remote != another {
		t.Fatalf("сервер сохранил статус %q и позицию %+v", remoteStatus, remote)
	}
}

func TestOfflinePDFGeometrySurvivesRestartAndSync(t *testing.T) {
	for _, mode := range []string{"region", "ink"} {
		t.Run(mode, func(t *testing.T) { testOfflinePDFGeometry(t, mode) })
	}
}

func testOfflinePDFGeometry(t *testing.T, mode string) {
	t.Helper()
	const id = "29fa013ff442436e94f557038fb077ae"
	const token = "region-reader-token"
	const route = "/api/v1/books/" + id
	pdf, err := os.ReadFile("../../tests/testdata/scanned-two-pages.pdf")
	if err != nil {
		t.Fatal(err)
	}
	reachable, supportsInk := atomic.Bool{}, atomic.Bool{}
	reachable.Store(true)
	received := make(chan localAnnotation, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !reachable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/api/v1/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "test", "ready": true, "offline_writes": true, "review_cards": true, "pdf_ink": supportsInk.Load()})
		case route:
			_ = json.NewEncoder(w).Encode(localRecord{ID: id, Format: "pdf", Metadata: book.Metadata{Title: "Скан"}})
		case route + "/download":
			_, _ = w.Write(pdf)
		case route + "/annotations":
			if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+token {
				http.NotFound(w, r)
				return
			}
			var note localAnnotation
			if err := json.NewDecoder(r.Body).Decode(&note); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			select {
			case received <- note:
			default:
				t.Error("область повторно отправлена после подтверждения")
			}
			_ = json.NewEncoder(w).Encode(note)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	open := func(account string) *readerSession {
		t.Helper()
		s, err := newOfflineSession(t.Context(), pairing{origin: origin, token: token, accountID: account}, server.Client(), data)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.close)
		return s
	}
	request := func(s *readerSession, method, path, body string, status int) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, s.androidOrigin()+path, strings.NewReader(body)))
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	s := open("pdf-reader")
	if _, err := s.obtainBook(t.Context(), id, nil); err != nil {
		t.Fatal(err)
	}
	reachable.Store(false)
	s.online.Store(false)
	region := book.Position{ContentID: fmt.Sprintf("sha256:%x", sha256.Sum256(pdf)), Page: 2, Chapter: 1, Fraction: 1,
		Region: book.PageRegion{X: .25, Y: .12, Width: .33, Height: .22}}
	if mode == "ink" {
		region.Region = book.PageRegion{}
		region.Ink = "0,0 425,200 10000,10000"
		invalid := region
		invalid.Ink = "0,0 10001,200"
		payload, _ := json.Marshal(localAnnotation{Kind: "note", Position: invalid})
		request(s, http.MethodPost, route+"/annotations", string(payload), http.StatusBadRequest)
	}
	payload, err := json.Marshal(localAnnotation{Kind: "note", Position: region, Text: "Пометка к скану"})
	if err != nil {
		t.Fatal(err)
	}
	var note localAnnotation
	if err := json.Unmarshal(request(s, http.MethodPost, route+"/annotations", string(payload), 200), &note); err != nil || note.Position != region {
		t.Fatalf("сохранённая область: %+v %v", note, err)
	}
	path := "/api/v1/annotations/" + note.ID
	card := book.ReviewCard{Question: "Что на схеме?", Answer: "Маяк"}
	patch, err := json.Marshal(map[string]any{"text": "Уточнение к скану", "review": card, "updated_at_base": note.UpdatedAt})
	if err != nil {
		t.Fatal(err)
	}
	request(s, http.MethodPatch, path, string(patch), 200)
	request(s, http.MethodPatch, path, string(patch), http.StatusConflict)
	s.close()
	s = open("pdf-reader")
	if err := json.Unmarshal(request(s, http.MethodGet, path, "", 200), &note); err != nil || note.Position != region ||
		note.Text != "Уточнение к скану" || note.Review == nil || *note.Review != card {
		t.Fatalf("область после перезапуска: %+v %v", note, err)
	}
	other := open("another-reader")
	request(other, http.MethodGet, path, "", 404)
	reachable.Store(true)
	if mode == "ink" {
		s.syncOffline()
		select {
		case <-received:
			t.Fatal("сервер без поддержки получил штрих")
		default:
		}
		if saved, ok := s.local.get(id); !ok || len(saved.NoteChanges) != 1 {
			t.Fatal("штрих пропал из очереди при подключении к старому серверу")
		}
		supportsInk.Store(true)
	}
	s.syncOffline()
	select {
	case result := <-received:
		if result.ID != note.ID || result.BookID != id || result.Position != region || result.Text != note.Text ||
			result.Review == nil || *result.Review != card {
			t.Fatalf("область на сервере: %+v", result)
		}
	default:
		t.Fatal("синхронизация области не запущена")
	}
	if saved, ok := s.local.get(id); !ok || len(saved.NoteChanges) != 0 {
		t.Fatal("синхронизированная область осталась в очереди")
	}
}

func TestOfflineDeviceBooksStayAfterPairing(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "temporary-file")
	if err := os.WriteFile(file, []byte("Первая страница\n\nФрагмент автономной книги."), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := newOfflineSession(t.Context(), pairing{}, nil, filepath.Join(dir, "profile"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	id, err := s.importLocal(t.Context(), file, "Книга.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	const settingsPath = "/api/v1/settings"
	readSettings := func(reader *readerSession) config.Config {
		t.Helper()
		w := httptest.NewRecorder()
		reader.ServeHTTP(w, httptest.NewRequest(http.MethodGet, reader.androidOrigin()+settingsPath, nil))
		var settings config.Config
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &settings) != nil {
			t.Fatalf("settings: %d %s", w.Code, w.Body.String())
		}
		return settings
	}
	settings := readSettings(s)
	if settings.Appearance.Language != "system" || s.screenLanguage("en") != "en" {
		t.Fatal(settings.Appearance.Language, s.screenLanguage("en"))
	}
	settings.Appearance.Language = "kk"
	payload, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodPut, s.androidOrigin()+settingsPath, strings.NewReader(string(payload))))
	if w.Code != http.StatusOK {
		t.Fatalf("settings: %d %s", w.Code, w.Body.String())
	}
	if got := s.screenLanguage("en"); got != "kk" {
		t.Fatal(got)
	}
	s.close()
	origin, err := url.Parse("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	paired, err := newOfflineSession(t.Context(), pairing{origin: origin}, lanClient(), filepath.Join(dir, "profile"))
	if err != nil {
		t.Fatal(err)
	}
	defer paired.close()
	if got := readSettings(paired).Appearance.Language; got != "kk" || paired.screenLanguage("en") != "kk" {
		t.Fatal(got, paired.screenLanguage("en"))
	}
	for _, path := range []string{"/api/v1/books?device=true", "/api/v1/books/" + id + "/excerpt"} {
		w := httptest.NewRecorder()
		paired.ServeHTTP(w, httptest.NewRequest(http.MethodGet, paired.androidOrigin()+path, nil))
		want := id
		if strings.HasSuffix(path, "/excerpt") {
			want = "Фрагмент автономной книги."
		}
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
}

func TestOfflineWidgetSettingsAreProfileScoped(t *testing.T) {
	dir := t.TempDir()
	origin, err := url.Parse("https://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	open := func(account string, paired bool) *readerSession {
		t.Helper()
		pair := pairing{}
		if paired {
			pair = pairing{origin: origin, accountID: account}
		}
		s, err := newOfflineSession(t.Context(), pair, lanClient(), dir)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	settings := func(s *readerSession, input *config.Config) config.Config {
		t.Helper()
		method := http.MethodGet
		var body io.Reader
		if input != nil {
			method = http.MethodPut
			data, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			body = strings.NewReader(string(data))
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, s.androidOrigin()+"/api/v1/settings", body))
		var result config.Config
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatalf("settings %s: HTTP %d %s", method, w.Code, w.Body)
		}
		return result
	}
	local := open("", false)
	original := settings(local, nil)
	original.Appearance.Language = "kk"
	original.Library.HomeSections = []string{"recent"}
	settings(local, &original)
	local.close()

	first := open("first", true)
	migrated := settings(first, nil)
	if migrated.Appearance.Language != "kk" || !slices.Equal(migrated.Library.HomeSections, []string{"recent"}) {
		t.Fatalf("не перенесены существующие предпочтения: %+v", migrated.Library)
	}
	migrated.Library.HomeSections = []string{}
	migrated.Library.HiddenDiscovery = []string{"opds", "genres"}
	settings(first, &migrated)
	first.close()

	second := open("second", true)
	other := settings(second, nil)
	if !slices.Equal(other.Library.HomeSections, []string{"recent"}) || len(other.Library.HiddenDiscovery) != 0 {
		t.Fatal("чужие настройки виджетов перешли в другой профиль")
	}
	second.close()

	first = open("first", true)
	defer first.close()
	restored := settings(first, nil)
	if len(restored.Library.HomeSections) != 0 || !slices.Equal(restored.Library.HiddenDiscovery, migrated.Library.HiddenDiscovery) || restored.Appearance.Language != "kk" {
		t.Fatal("настройки первого профиля не восстановились офлайн")
	}
	restored.Library.HiddenDiscovery = []string{}
	if now := settings(first, &restored); len(now.Library.HiddenDiscovery) != 0 {
		t.Fatal("возврат всех виджетов не очистил настройки в текущем сеансе")
	}
	local = open("", false)
	defer local.close()
	if now := settings(local, nil); !slices.Equal(now.Library.HomeSections, original.Library.HomeSections) || len(now.Library.HiddenDiscovery) != 0 {
		t.Fatal("настройки локального профиля изменились при входе в аккаунт")
	}
}

func TestOfflineTXTImportUsesOriginalTitle(t *testing.T) {
	const original = "Дневник. Том 2.TXT"
	for _, tc := range []struct{ name, opdsTitle, title string }{
		{name: "файл устройства", title: "Дневник. Том 2"},
		{name: "OPDS", opdsTitle: "Название из каталога", title: "Название из каталога"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, err := newOfflineSession(t.Context(), pairing{}, nil, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer session.close()
			staged := filepath.Join(t.TempDir(), "0-"+original)
			if err := os.WriteFile(staged, []byte("Текст проверочной книги."), 0600); err != nil {
				t.Fatal(err)
			}
			id, duplicate, err := session.importLocalBook(t.Context(), staged, original, book.Metadata{Title: tc.opdsTitle}, false)
			if err != nil || duplicate || id == "" {
				t.Fatalf("первый импорт: id %q, дубль %t, ошибка %v", id, duplicate, err)
			}
			if found, duplicate, err := session.importLocalBook(t.Context(), staged, "Копия.txt", book.Metadata{}, false); err != nil || !duplicate || found != id {
				t.Fatalf("повторный импорт: id %q, дубль %t, ошибка %v", found, duplicate, err)
			}
			if saved, ok := session.local.get(id); !ok || saved.ImportName != original || saved.Record.Metadata.Title != tc.title {
				t.Fatalf("сохранённое имя %q и название %q, ожидается %q", saved.ImportName, saved.Record.Metadata.Title, tc.title)
			}
		})
	}
}
