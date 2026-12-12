package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"libreshelf/book"
)

func TestRejectedImportsDoNotBlockQueueOrLoseOriginals(t *testing.T) {
	const remoteID = "01020304050607080900112233445566"
	const contents = "Книга остаётся на устройстве, даже если сервер не принимает оригинал."
	var lock sync.Mutex
	var acceptAll, denyHealth bool
	var uploaded, rejected int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			lock.Lock()
			denied := denyHealth
			lock.Unlock()
			if denied {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "test", "ready": true, "offline_writes": true})
			return
		}
		if r.URL.Path != "/api/v1/imports/books" {
			t.Errorf("неожиданный запрос %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		form, err := r.MultipartReader()
		if err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		part, err := form.NextPart()
		if err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		data, err := io.ReadAll(part)
		if err != nil || !strings.HasPrefix(string(data), contents) {
			t.Errorf("неполный оригинал: %d, %v", len(data), err)
		}
		lock.Lock()
		defer lock.Unlock()
		if !acceptAll && strings.HasPrefix(part.FileName(), "comic") {
			rejected++
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []localRecord{}, "problems": []string{"пример отказа со служебным путём"}})
			return
		}
		uploaded++
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []localRecord{{ID: remoteID, Format: "txt"}}})
	}))
	defer upstream.Close()
	origin, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := newReaderSession(t.Context(), pairing{origin: origin}, upstream.Client())
	t.Cleanup(s.close)
	s.local, err = openLocalLibrary(t.TempDir(), "test", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.local.reader.Close)
	path := filepath.Join(t.TempDir(), "file")
	names := []string{"comic 1.txt", "comic 2.txt", "comic 3.txt", "comic 4.txt", "book.txt"}
	ids := make([]string, 0, len(names))
	for _, name := range names {
		if err := os.WriteFile(path, []byte(contents+"\n\n"+name), 0600); err != nil {
			t.Fatal(err)
		}
		id, err := s.importLocal(t.Context(), path, name)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	s.syncOffline()
	s.syncOffline()
	s.syncOffline()
	lock.Lock()
	failures, successes := rejected, uploaded
	lock.Unlock()
	if failures != 4 || successes != 1 {
		t.Fatalf("очередь: %d отказов, %d успешных отправок", failures, successes)
	}
	for _, id := range ids[:4] {
		b, ok := s.local.get(id)
		if !ok || b.RemoteID != "" || s.local.localPath(b) == "" {
			t.Fatalf("оригинал потерян после отказа: %+v", b)
		}
	}
	status := httptest.NewRecorder()
	s.localStatus(status, httptest.NewRequest("GET", "/android/status", nil))
	var value struct{ Imports map[string]int }
	if err := json.Unmarshal(status.Body.Bytes(), &value); err != nil || value.Imports["pending"] != 4 ||
		value.Imports["rejected"] != 4 || value.Imports["sent"] != 1 || strings.Contains(status.Body.String(), "служебным") {
		t.Fatalf("состояние импорта: %s; %v", status.Body, err)
	}

	lock.Lock()
	denyHealth = true
	lock.Unlock()
	s.syncOffline()
	status = httptest.NewRecorder()
	s.localStatus(status, httptest.NewRequest("GET", "/android/status", nil))
	value.Imports = nil
	if err := json.Unmarshal(status.Body.Bytes(), &value); err != nil || value.Imports["auth"] != 1 ||
		value.Imports["pending"] != 4 || s.online.Load() {
		t.Fatalf("отказ при проверке входа: %s; %v", status.Body, err)
	}
	lock.Lock()
	acceptAll, denyHealth = true, false
	lock.Unlock()
	for id, issue := range s.local.importFailed {
		issue.retry = time.Time{}
		s.local.importFailed[id] = issue
	}
	s.syncOffline()
	lock.Lock()
	successes = uploaded
	lock.Unlock()
	if successes != len(names) || len(s.local.importFailed) != 0 {
		t.Fatalf("повторная отправка: %d, %+v", successes, s.local.importFailed)
	}
}

func TestDeviceImportProgressWaitsForValidatedServerConfirmation(t *testing.T) {
	const remoteID = "11020304050607080900112233445566"
	contents := strings.Repeat("Этот файл доступен на устройстве.\n", 1200)
	received := make(chan struct{})
	result := make(chan bool)
	stop := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		form, err := r.MultipartReader()
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		part, err := form.NextPart()
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		data, err := io.ReadAll(part)
		if err != nil || part.FormName() != "files" || string(data) != contents || r.ContentLength <= int64(len(data)) {
			t.Errorf("оригинал или обрамление формы: %d, %d, %v", len(data), r.ContentLength, err)
		}
		select {
		case received <- struct{}{}:
		case <-stop:
			return
		}
		select {
		case accept := <-result:
			if !accept {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []localRecord{{ID: remoteID, Format: "txt"}}})
		case <-stop:
		}
	}))
	defer server.Close()
	defer close(stop)
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := newReaderSession(t.Context(), pairing{origin: origin}, server.Client())
	t.Cleanup(s.close)
	dir := t.TempDir()
	s.local, err = openLocalLibrary(dir, "primary", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.local.reader.Close)
	path := filepath.Join(t.TempDir(), "book.txt")
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	id, err := s.importLocal(t.Context(), path, "Оригинал.txt")
	if err != nil {
		t.Fatal(err)
	}
	status := func() (map[string]int, *deviceImportProgress) {
		t.Helper()
		response := httptest.NewRecorder()
		s.localStatus(response, httptest.NewRequest(http.MethodGet, "/android/status", nil))
		var snapshot struct {
			Imports  map[string]int
			Progress *deviceImportProgress `json:"import_progress"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil || response.Code != http.StatusOK {
			t.Fatalf("снимок отправки: %s; %v", response.Body, err)
		}
		return snapshot.Imports, snapshot.Progress
	}
	for _, accept := range []bool{false, true} {
		if ids := s.pendingImports(); len(ids) != 1 || ids[0] != id {
			t.Fatalf("очередь: %v", ids)
		}
		done := make(chan string, 1)
		go func() { done <- s.syncDeviceImport(id) }()
		select {
		case <-received:
		case <-time.After(5 * time.Second):
			t.Fatal("сервер не получил оригинал")
		}
		imports, progress := status()
		b, _ := s.local.get(id)
		if progress == nil || progress.BookID != id || progress.Title != b.Record.Metadata.Title ||
			progress.Bytes != int64(len(contents)) || progress.Total != progress.Bytes ||
			imports["active"] != 1 || imports["pending"] != 1 || imports["sent"] != 0 || b.RemoteID != "" {
			t.Fatalf("до подтверждения: %+v, %+v, %s", imports, progress, b.RemoteID)
		}
		result <- accept
		reason := <-done
		imports, progress = status()
		if accept {
			if reason != "" || progress != nil || imports["active"] != 0 || imports["pending"] != 0 || imports["sent"] != 1 {
				t.Fatalf("после подтверждения: %+v, %+v, %s", imports, progress, reason)
			}
		} else {
			if reason != "retry" || progress != nil || imports["pending"] != 1 || imports["retry"] != 1 || imports["sent"] != 0 {
				t.Fatalf("после временного отказа: %+v, %+v, %s", imports, progress, reason)
			}
			if ids := s.pendingImports(); len(ids) != 0 {
				t.Fatalf("повтор без задержки: %v", ids)
			}
			s.local.mu.Lock()
			failure := s.local.importFailed[id]
			failure.retry = time.Time{}
			s.local.importFailed[id] = failure
			s.local.mu.Unlock()
		}
	}
	reopened, err := openLocalLibrary(dir, "primary", false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.reader.Close()
	if b, ok := reopened.get(id); !ok || b.RemoteID != remoteID || reopened.localPath(b) == "" {
		t.Fatalf("подтверждение и локальный оригинал после перезапуска: %+v", b)
	}
}

func TestSyncedImportsCoalesceAfterFilteringWithoutChangingLocalBooks(t *testing.T) {
	const profile, otherProfile = "primary-profile", "another-profile"
	remoteID := strings.Repeat("a", 32)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/imports/books" {
			t.Errorf("неожиданный запрос: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		offlineJSON(w, http.StatusOK, map[string]any{
			"items": []map[string]any{{"id": remoteID, "format": "txt", "duplicate": true}},
		})
	}))
	t.Cleanup(upstream.Close)
	origin, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	session := newReaderSession(t.Context(), pairing{origin: origin}, upstream.Client())
	t.Cleanup(session.close)
	data := t.TempDir()
	open := func(key string) *localLibrary {
		t.Helper()
		library, err := openLocalLibrary(data, key, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(library.reader.Close)
		return library
	}
	session.local = open(profile)
	older := discoveryFixture("1", "Первый экземпляр маяка", "ru", "", "", 0)
	older.Record.State = recordState{Status: "reading", Position: book.Position{Fraction: .25}, Favorite: true, UpdatedAt: 10}
	older.Notes = json.RawMessage(`{"items":[{"id":"проверочный","text":"Заметка первого экземпляра"}]}`)
	newer := discoveryFixture("2", "Второй экземпляр маяка", "ru", "", "", 0)
	newer.Record.State = recordState{Status: "reading", Position: book.Position{Fraction: .75}, UpdatedAt: 20}
	for _, item := range []*localBook{&older, &newer} {
		item.Record.DeviceBook, item.ImportName, item.ImportTarget = true, "Маяк.txt", profile
		storeDiscoveryFixture(t, session.local, *item, true)
	}
	if items := session.local.localBooks(nil, false); len(items) != 2 {
		t.Fatalf("неотправленные файлы должны отображаться отдельно: %+v", items)
	}
	for _, item := range []localBook{older, newer} {
		if reason := session.syncDeviceImport(item.Record.ID); reason != "" {
			t.Fatalf("синхронизация %s: %s", item.Record.ID, reason)
		}
	}
	library := open(profile)
	assertCard := func(query url.Values, continued bool, expected localRecord) {
		t.Helper()
		items := library.localBooks(query, continued)
		if len(items) != 1 || items[0].ID != expected.ID || items[0].State != expected.State {
			t.Fatalf("фильтр %v: ожидалась книга %s, получено %+v", query, expected.ID, items)
		}
		if query.Get("search_scope") == "device" && items[0].SearchRemoteID != remoteID {
			t.Fatalf("поиск потерял подтверждённую привязку: %+v", items[0])
		}
	}
	assertCard(nil, false, newer.Record)
	assertCard(nil, true, newer.Record)
	assertCard(url.Values{"favorite": {"true"}}, false, older.Record)
	assertCard(url.Values{"q": {"Первый"}, "search_scope": {"device"}}, false, older.Record)
	library.shelves["test-shelf"] = shelfSnapshot{Collection: localCollection{ID: "test-shelf"},
		Changes: map[string]bool{older.Record.ID: true}}
	assertCard(url.Values{"collection_id": {"test-shelf"}}, false, older.Record)

	for _, item := range []localBook{older, newer} {
		stored, ok := library.get(item.Record.ID)
		if !ok || stored.RemoteID != remoteID || stored.Record.State != item.Record.State ||
			string(stored.Notes) != string(item.Notes) || library.localPath(stored) == "" {
			t.Fatalf("изменились локальный файл, прогресс или заметки: %+v", stored)
		}
	}
	anotherEdition := discoveryFixture("3", "Другое издание маяка", "ru", "", "", 0)
	anotherEdition.Record.DeviceBook, anotherEdition.ImportTarget, anotherEdition.RemoteID = true, profile, strings.Repeat("b", 32)
	storeDiscoveryFixture(t, library, anotherEdition, true)
	anotherTarget := discoveryFixture("4", "Маяк в другом профиле", "ru", "", "", 0)
	anotherTarget.Record.DeviceBook, anotherTarget.ImportTarget, anotherTarget.RemoteID = true, otherProfile, remoteID
	storeDiscoveryFixture(t, library, anotherTarget, true)
	if items := open(profile).localBooks(nil, false); len(items) != 2 {
		t.Fatalf("потерялось отдельное издание или появился другой профиль: %+v", items)
	}
	if items := open(otherProfile).localBooks(nil, false); len(items) != 1 || items[0].ID != anotherTarget.Record.ID {
		t.Fatalf("другой профиль получил чужие книги: %+v", items)
	}
}

func TestDeviceImportRetriesAndSynchronizesOnlyToClaimedProfile(t *testing.T) {
	const remoteID = "01020304050607080900112233445566"
	const contents = "Книга без подключения.\n\nВы нашли продолжение."
	state := recordState{Status: "unread"}
	var lock sync.Mutex
	var online bool
	var uploads int
	var shelf localCollection
	var member string
	var note localAnnotation
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		defer lock.Unlock()
		if !online {
			w.WriteHeader(503)
			return
		}
		record := localRecord{ID: remoteID, State: state, Format: "txt"}
		switch r.URL.Path {
		case "/api/v1/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "test", "ready": true, "offline_writes": true})
		case "/api/v1/imports/books":
			if r.Header.Get("Authorization") != "Bearer first-profile-token" {
				t.Error("книга отправлена другому читателю")
				w.WriteHeader(403)
				return
			}
			form, err := r.MultipartReader()
			if err != nil {
				t.Error(err)
				return
			}
			part, err := form.NextPart()
			if err != nil {
				t.Error(err)
				return
			}
			data, err := io.ReadAll(part)
			if err != nil || part.FormName() != "files" || part.FileName() != "Книга.txt" || string(data) != contents {
				t.Errorf("оригинал: %s, %s, %v", part.FileName(), data, err)
			}
			uploads++
			if uploads == 1 {
				w.WriteHeader(503)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []localRecord{record}})
		case "/api/v1/books/" + remoteID + "/state":
			var p localPatch
			if json.NewDecoder(r.Body).Decode(&p) != nil || p.Position == nil || p.Base == nil || *p.Base != state.Position || p.Status == nil || *p.Status != "reading" || p.StateUpdatedAtBase == nil || *p.StateUpdatedAtBase != state.UpdatedAt {
				t.Errorf("сервер должен получить позицию и статус с проверкой исходного состояния: %+v", p)
				w.WriteHeader(409)
				return
			}
			state.Position, state.Status, state.UpdatedAt = *p.Position, *p.Status, 1
			record.State = state
			_ = json.NewEncoder(w).Encode(record)
		case "/api/v1/books/" + remoteID + "/annotations":
			if r.Method == http.MethodPost {
				if err := json.NewDecoder(r.Body).Decode(&note); err != nil || !validBookID(note.ID) || note.BookID != remoteID {
					t.Errorf("заметка отправлена без своей книги: %+v (%v)", note, err)
					w.WriteHeader(400)
					return
				}
				note.UpdatedAt = 3
				_ = json.NewEncoder(w).Encode(note)
				return
			}
			items := []localAnnotation{}
			if note.ID != "" {
				items = append(items, note)
			}
			_ = json.NewEncoder(w).Encode(annotationPage{Items: items})
		case "/api/v1/collections":
			if r.Method == http.MethodPost {
				var payload struct {
					localCollection
					Absent bool `json:"expected_absent"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || !payload.Absent || !validBookID(payload.ID) {
					t.Errorf("полка отправлена без проверки идентификатора: %+v (%v)", payload, err)
					w.WriteHeader(400)
					return
				}
				if shelf.ID != "" {
					w.WriteHeader(409)
					return
				}
				shelf = payload.localCollection
				_ = json.NewEncoder(w).Encode(shelf)
				return
			}
			items := []localCollection{}
			if shelf.ID != "" {
				items = append(items, shelf)
			}
			_ = json.NewEncoder(w).Encode(shelfPage{Items: items})
		case "/api/v1/collections/members":
			items := map[string][]string{}
			if member != "" {
				items[shelf.ID] = []string{member}
			}
			_ = json.NewEncoder(w).Encode(items)
		default:
			if shelf.ID != "" && r.URL.Path == "/api/v1/collections/"+shelf.ID+"/books" {
				var payload struct {
					IDs []string `json:"book_ids"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.IDs) != 1 || payload.IDs[0] != remoteID {
					t.Errorf("в полке неправильный идентификатор книги: %+v (%v)", payload, err)
					w.WriteHeader(400)
					return
				}
				member = remoteID
				_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
				return
			}
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	open := func(p pairing) *readerSession {
		t.Helper()
		session, err := newOfflineSession(t.Context(), p, server.Client(), data)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(session.close)
		return session
	}
	request := func(s *readerSession, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, s.androidOrigin()+path, strings.NewReader(body)))
		if w.Code != want {
			t.Fatalf("%s %s: %d, %s", method, path, w.Code, w.Body.String())
		}
		return w
	}
	local := open(pairing{})
	path := filepath.Join(t.TempDir(), "temporary")
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	id, err := local.importLocal(t.Context(), path, "Книга.txt")
	if err != nil {
		t.Fatal(err)
	}
	position := book.Position{Block: 1, Fraction: .5, ContentID: "document"}
	p, _ := json.Marshal(map[string]any{"position": position, "status": "reading"})
	request(local, "PATCH", "/api/v1/books/"+id+"/state", string(p), 200)
	noteResponse := request(local, "POST", "/api/v1/books/"+id+"/annotations", `{"kind":"note","text":"С телефона"}`, 200)
	var localNote localAnnotation
	if err := json.Unmarshal(noteResponse.Body.Bytes(), &localNote); err != nil || !validBookID(localNote.ID) {
		t.Fatalf("заметка: %s (%v)", noteResponse.Body, err)
	}
	request(local, "PATCH", "/api/v1/annotations/"+localNote.ID, `{"text":"С телефона после правки"}`, 200)
	shelfResponse := request(local, "POST", "/api/v1/collections", `{"name":"Офлайн-полка"}`, 200)
	var localShelf localCollectionView
	if err := json.Unmarshal(shelfResponse.Body.Bytes(), &localShelf); err != nil || !validBookID(localShelf.ID) || !localShelf.SyncPending {
		t.Fatalf("полка: %s (%v)", shelfResponse.Body, err)
	}
	request(local, "POST", "/api/v1/collections/"+localShelf.ID+"/books", `{"book_ids":["`+id+`"]}`, 200)
	if w := request(local, "GET", "/api/v1/books?collection_id="+localShelf.ID, "", 200); !strings.Contains(w.Body.String(), id) {
		t.Fatal(w.Body.String())
	}
	local.close()
	first := pairing{origin: origin, token: "first-profile-token", accountID: "first-profile"}
	profile := open(first)
	lock.Lock()
	online = true
	lock.Unlock()
	profile.syncOffline()
	profile.close()
	profile = open(first)
	profile.syncOffline()
	profile.syncOffline()
	lock.Lock()
	if uploads != 2 || state.Position != position || state.Status != "reading" {
		lock.Unlock()
		t.Fatalf("синхронизация оригинала: %d, %+v", uploads, state)
	}
	if note.ID != localNote.ID || note.Text != "С телефона после правки" || shelf.ID != localShelf.ID || member != remoteID {
		lock.Unlock()
		t.Fatalf("синхронизация персональных данных: %+v, %+v, %s", note, shelf, member)
	}
	online = false
	lock.Unlock()
	profile.online.Store(false)
	notePath := "/api/v1/annotations/" + localNote.ID
	var linked localAnnotation
	noteBody := request(profile, "GET", notePath, "", 200).Body.Bytes()
	if err := json.Unmarshal(noteBody, &linked); err != nil || linked.ID != localNote.ID || linked.BookID != id {
		t.Fatalf("ссылка на заметку после перезапуска: %s (%v)", noteBody, err)
	}
	var shelves struct {
		Items []localCollectionView `json:"items"`
	}
	shelfList := request(profile, "GET", "/api/v1/collections", "", 200)
	if err := json.Unmarshal(shelfList.Body.Bytes(), &shelves); err != nil || len(shelves.Items) != 1 ||
		shelves.Items[0].ID != localShelf.ID || shelves.Items[0].SyncPending {
		t.Fatalf("синхронизированная полка всё ещё помечена локальной: %s (%v)", shelfList.Body, err)
	}
	if w := request(profile, "GET", "/api/v1/books?device=true", "", 200); !strings.Contains(w.Body.String(), id) {
		t.Fatal(w.Body.String())
	}
	profile.close()
	other := open(pairing{origin: origin, token: "second-profile-token", accountID: "second-profile"})
	if w := request(other, "GET", notePath, "", 404); strings.Contains(w.Body.String(), linked.Text) {
		t.Fatal("ссылка раскрыла запись другого профиля")
	}
	if w := request(other, "GET", "/api/v1/books?device=true", "", 200); strings.Contains(w.Body.String(), id) {
		t.Fatal("оригинал виден в другом профиле")
	}
	if w := request(other, "GET", "/api/v1/collections", "", 200); strings.Contains(w.Body.String(), localShelf.ID) {
		t.Fatal("личная полка видна в другом профиле")
	}
}
