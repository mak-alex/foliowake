package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

func TestFolioInkGuideURL(t *testing.T) {
	const site = "https://mak-alex.github.io/folioink/"
	const wiki = "https://github.com/mak-alex/folioink/wiki/"
	for _, address := range []string{site, site + "ru/", site + "kk/", wiki + "RU-FolioWake", wiki + "EN-FolioWake", wiki + "KK-FolioWake"} {
		if !folioInkGuideURL(address) {
			t.Errorf("не открывается %q", address)
		}
	}
	for _, address := range []string{site + "?profile=1", site + "#token", site + "../", wiki + "Home", wiki + "EN-FolioWake/edit", "https://mak-alex.github.io.example.org/folioink/"} {
		if folioInkGuideURL(address) {
			t.Errorf("недопустимая ссылка %q", address)
		}
	}
}

func TestCrashIssueURLOnlyAllowsTheFoliowakeBugForm(t *testing.T) {
	const base = "https://github.com/mak-alex/foliowake/issues/new"
	const query = "?template=bug.yml&title=Crash&version=0.3.2&environment=Android&result=Crash&attachments=diagnostics"
	for _, tc := range []struct {
		address string
		allow   bool
	}{
		{base + query, true},
		{base, false},
		{base + query + "&title=Duplicate", false},
		{base + query + "&redirect=https://example.org", false},
		{base + query + "#fragment", false},
		{base + query + strings.Repeat("a", 2500), false},
		{"https://github.com.example.org/mak-alex/foliowake/issues/new" + query, false},
		{"https://github.com/another/project/issues/new" + query, false},
		{"https://github.com:443/mak-alex/foliowake/issues/new" + query, false},
	} {
		u, err := url.Parse(tc.address)
		if err != nil || crashIssueURL(u) != tc.allow {
			t.Errorf("неожиданный результат проверки %q: %v", tc.address, err)
		}
	}
}

func TestGatewayKeepsSessionWhenLibraryScreenIsReplaced(t *testing.T) {
	s := newReaderSession(t.Context(), pairing{}, nil)
	defer s.close()
	var g gateway
	first, replacement := new(mygo.Page), new(mygo.Page)
	g.attach(first, s)
	g.attach(replacement, s)
	g.detach(first)
	if g.session != s || g.page != replacement || s.ctx.Err() != nil {
		t.Fatal("замена экрана закрыла действующий сеанс")
	}
	g.detach(replacement)
	select {
	case <-s.ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("закрытие действующего экрана не завершило сеанс")
	}
}

func TestAndroidSearchKeepsLocalAndServerPagesDistinct(t *testing.T) {
	var expired atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if query.Has("search_scope") || query.Has("device") ||
			!(r.URL.Path == "/api/v1/books" && query.Get("q") == "Comet" || r.URL.Path == "/api/v1/reading/continue" && query.Get("q") == "") {
			t.Errorf("сервер получил неожиданный запрос: %s", r.URL)
		}
		if expired.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		offlineJSON(w, http.StatusOK, map[string]any{"items": []localRecord{{ID: strings.Repeat("b", 32)}}})
	}))
	t.Cleanup(server.Close)
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := newReaderSession(t.Context(), pairing{origin: origin, accountID: "test-profile"}, server.Client())
	t.Cleanup(s.close)
	s.local, err = openLocalLibrary(t.TempDir(), "test-profile", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.local.reader.Close)
	local := discoveryFixture("a", "Local Comet", "en", "", "", 0)
	local.Record.DeviceBook, local.ImportTarget, local.RemoteID = true, s.local.profileKey, strings.Repeat("b", 32)
	local.Record.State.Status = "reading"
	storeDiscoveryFixture(t, s.local, local, true)
	unread := discoveryFixture("c", "Not started", "en", "", "", 0)
	storeDiscoveryFixture(t, s.local, unread, true)
	s.online.Store(true)

	request := func(path string, status int) []localRecord {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, s.androidOrigin()+"/api/v1/"+path, nil)
		s.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("ожидался HTTP %d, получен %d: %s", status, w.Code, w.Body.String())
		}
		var page struct{ Items []localRecord }
		if status == http.StatusOK && json.Unmarshal(w.Body.Bytes(), &page) != nil {
			t.Fatalf("ожидалась страница книг: %s", w.Body.String())
		}
		return page.Items
	}

	if got := request("books?q=Comet&device=true&search_scope=device", http.StatusOK); len(got) != 1 ||
		got[0].ID != local.Record.ID || got[0].SearchRemoteID != local.RemoteID {
		t.Fatalf("устройство не вернуло файл и привязку: %+v", got)
	}
	if got := request("books?q=Comet&search_scope=server", http.StatusOK); len(got) != 1 || got[0].ID != local.RemoteID {
		t.Fatalf("серверная страница не отделена от устройства: %+v", got)
	}
	if got := request("reading/continue?device=true&search_scope=device", http.StatusOK); len(got) != 1 ||
		got[0].ID != local.Record.ID || got[0].SearchRemoteID != local.RemoteID {
		t.Fatalf("продолжение чтения на устройстве потеряло фильтр или привязку: %+v", got)
	}
	if got := request("reading/continue?search_scope=server", http.StatusOK); len(got) != 1 || got[0].ID != local.RemoteID {
		t.Fatalf("продолжение чтения на сервере подменено локальной страницей: %+v", got)
	}
	expired.Store(true)
	request("books?q=Comet&search_scope=server", http.StatusForbidden)
	request("books?q=Comet&search_scope=server", http.StatusServiceUnavailable)
	request("reading/continue?search_scope=server", http.StatusServiceUnavailable)
	if got := request("books?q=Comet", http.StatusOK); len(got) != 1 || got[0].ID != local.Record.ID || got[0].SearchRemoteID != "" {
		t.Fatalf("обычная библиотека потеряла офлайн-подстановку: %+v", got)
	}
}

func TestAndroidDeviceSearchAcceptsSpellingOffline(t *testing.T) {
	s := newReaderSession(t.Context(), pairing{}, nil)
	t.Cleanup(s.close)
	var err error
	s.local, err = openLocalLibrary(t.TempDir(), "local", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.local.reader.Close)
	for i, fixture := range []struct{ title, language string }{
		{"И проснётся", "ru"}, {"Comet", "en"}, {"A Comat", "en"}, {"A Cometland", "en"}, {"Қазақстан", "kk"}, {"Северо-восток", "ru"},
		{"The Comet Observatory", "en"}, {"A Comet Near Observatory", "en"},
	} {
		item := discoveryFixture("abcdef12"[i:i+1], fixture.title, fixture.language, "", "", 0)
		storeDiscoveryFixture(t, s.local, item, true)
	}
	for _, tc := range []struct{ query, titles string }{
		{"И проснетс", "И проснётся"}, {"b ghjcytncz", "И проснётся"},
		{"cmoet", "A Comet Near Observatory|Comet|The Comet Observatory"},
		{"Comet", "A Comet Near Observatory|Comet|The Comet Observatory|A Cometland|A Comat"},
		{"Comet Observatory", "The Comet Observatory|A Comet Near Observatory"},
		{"Қазақтсан", "Қазақстан"}, {"северо – восток", "Северо-восток"},
		{"Co", "A Comat|A Comet Near Observatory|A Cometland|Comet|The Comet Observatory"}, {"cca", ""},
	} {
		req := httptest.NewRequest(http.MethodGet, s.androidOrigin()+"/api/v1/books?"+url.Values{
			"q": {tc.query}, "search_scope": {"device"}, "device": {"true"}, "sort": {"title"},
		}.Encode(), nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		var page struct{ Items []localRecord }
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &page) != nil {
			t.Fatalf("поиск %q: HTTP %d: %s", tc.query, w.Code, w.Body.String())
		}
		var names []string
		for _, item := range page.Items {
			names = append(names, item.Metadata.Title)
		}
		if got := strings.Join(names, "|"); got != tc.titles {
			t.Errorf("поиск %q: %q, ожидалось %q", tc.query, got, tc.titles)
		}
	}
}

func TestAndroidNotesKeepDeviceResultsAndPendingChanges(t *testing.T) {
	var requests, bookRequests atomic.Int32
	remoteID := strings.Repeat("c", 32)
	bookPath := "/api/v1/books/" + remoteID + "/annotations"
	confirmed := localAnnotation{ID: "edited", BookID: remoteID, Kind: "note", Text: "Новая запись", UpdatedAt: 10}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == bookPath:
			bookRequests.Add(1)
			offlineJSON(w, http.StatusOK, annotationPage{Items: []localAnnotation{confirmed}})
			return
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/annotations/deleted":
			w.WriteHeader(http.StatusNoContent)
			return
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/annotations/edited":
			offlineJSON(w, http.StatusOK, confirmed)
			return
		}
		requests.Add(1)
		if r.URL.Path != "/api/v1/annotations" || r.URL.Query().Has("notes_scope") || r.URL.Query().Get("q") != "Маяк" {
			t.Errorf("сервер получил неожиданный запрос: %s", r.URL)
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(server.Close)
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	session := newReaderSession(t.Context(), pairing{origin: origin, accountID: "notes-profile"}, server.Client())
	t.Cleanup(session.close)
	session.local, err = openLocalLibrary(t.TempDir(), "notes-profile", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.local.reader.Close)
	session.online.Store(true)

	saved := discoveryFixture("a", "Тестовая книга", "ru", "", "", 0)
	saved.Record.DeviceBook, saved.ImportTarget, saved.RemoteID = true, session.local.profileKey, remoteID
	saved.Notes, err = json.Marshal(annotationPage{Items: []localAnnotation{
		{ID: "kept", Kind: "note", Text: "Маяк на устройстве"},
		{ID: "edited", Kind: "note", Text: "Новая запись", UpdatedAt: 3},
	}})
	if err != nil {
		t.Fatal(err)
	}
	saved.NoteChanges = map[string]localNoteChange{"deleted": {Base: 1, Delete: true, Revision: 2}, "edited": {Base: 1, Revision: 3}}
	storeDiscoveryFixture(t, session.local, saved, true)
	cached := discoveryFixture("c", "Другая копия", "ru", "", "", 0)
	cached.Notes, err = json.Marshal(annotationPage{Items: []localAnnotation{
		{ID: "deleted", Kind: "note", Text: "Маяк удалён на другой копии", UpdatedAt: 1},
		{ID: "edited", Kind: "note", Text: "Маяк до редактирования", UpdatedAt: 1},
		{ID: "control", Kind: "note", Text: "Маяк в выбранной книге", UpdatedAt: 1},
	}})
	if err != nil {
		t.Fatal(err)
	}
	storeDiscoveryFixture(t, session.local, cached, true)
	unrelated := discoveryFixture("d", "Другая книга", "ru", "", "", 0)
	unrelated.NoteChanges = map[string]localNoteChange{"control": {Delete: true, Revision: 4}}
	storeDiscoveryFixture(t, session.local, unrelated, true)

	read := func(path string, status int) annotationPage {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, session.androidOrigin()+path, nil)
		session.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("ожидался HTTP %d, получен %d: %s", status, w.Code, w.Body.String())
		}
		var page annotationPage
		if status == http.StatusOK && json.Unmarshal(w.Body.Bytes(), &page) != nil {
			t.Fatalf("ожидались заметки: %s", w.Body.String())
		}
		return page
	}
	request := func(scope string, status int, bookID ...string) annotationPage {
		t.Helper()
		query := url.Values{"q": {"Маяк"}, "kind": {"note"}, "notes_scope": {scope}}
		if len(bookID) != 0 {
			query.Set("book_id", bookID[0])
		}
		return read("/api/v1/annotations?"+query.Encode(), status)
	}
	for _, online := range []bool{true, false} {
		session.online.Store(online)
		got := request("device", http.StatusOK)
		if len(got.Items) != 1 || got.Items[0].ID != "kept" || !slices.Equal(got.PendingIDs, []string{"control", "deleted", "edited"}) {
			t.Fatalf("выдача устройства потеряла локальные изменения: %+v", got)
		}
		scoped := request("device", http.StatusOK, cached.Record.ID)
		if len(scoped.Items) != 1 || scoped.Items[0].ID != "control" || !slices.Equal(scoped.PendingIDs, []string{"deleted", "edited"}) {
			t.Fatalf("выдача книги не учла правки на её соседней копии: %+v", scoped)
		}
		plain := read(bookPath, http.StatusOK)
		if len(plain.Items) != 1 || plain.Items[0].ID != "control" {
			t.Fatalf("карточка книги вернула устаревшие заметки после переподключения: %+v", plain)
		}
	}
	if bookRequests.Load() != 0 {
		t.Fatal("карточка запросила сервер до синхронизации изменений")
	}
	session.online.Store(true)
	session.syncLocalNote(saved.Record.ID, "deleted")
	session.syncLocalNote(saved.Record.ID, "edited")
	if synced := read(bookPath, http.StatusOK); bookRequests.Load() != 1 || len(synced.Items) != 1 || synced.Items[0].UpdatedAt != confirmed.UpdatedAt {
		t.Fatalf("карточка не обновила заметки с сервера после синхронизации: %+v", synced)
	}
	if requests.Load() != 0 {
		t.Fatal("запрос заметок устройства отправлен на сервер")
	}
	session.online.Store(true)
	request("server", http.StatusForbidden)
	request("server", http.StatusServiceUnavailable)
	if requests.Load() != 1 {
		t.Fatalf("запросы к серверу: %d", requests.Load())
	}
}

func TestAndroidManualShelfKeepsScopedFilesAndPendingChanges(t *testing.T) {
	shelfID, remoteID, removedRemoteID := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)
	smartID := strings.Repeat("8", 32)
	const token = "123456789abcdefghijklmnopqrstuvwx"
	var reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		if r.URL.Path != "/api/v1/books" || r.URL.Query().Get("collection_id") != shelfID ||
			r.URL.Query().Has("search_scope") || r.Header.Get("Authorization") != "Bearer "+token {
			t.Errorf("некорректный запрос коллекции: %s", r.URL)
		}
		offlineJSON(w, http.StatusOK, map[string]any{"items": []localRecord{{ID: remoteID}, {ID: removedRemoteID}}})
	}))
	t.Cleanup(server.Close)
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	open := func(profile string) *readerSession {
		t.Helper()
		s := newReaderSession(t.Context(), pairing{origin: origin, token: token, accountID: profile}, server.Client())
		s.local, err = openLocalLibrary(data, profile, true)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.close)
		t.Cleanup(s.local.reader.Close)
		return s
	}
	s := open("first")
	local := discoveryFixture("d", "Сохранённая книга", "ru", "", "", 0)
	local.Record.DeviceBook, local.ImportTarget, local.RemoteID = true, s.local.profileKey, remoteID
	storeDiscoveryFixture(t, s.local, local, true)
	removed := discoveryFixture("e", "Удалённая с полки книга", "ru", "", "", 0)
	removed.Record.DeviceBook, removed.ImportTarget, removed.RemoteID = true, s.local.profileKey, removedRemoteID
	storeDiscoveryFixture(t, s.local, removed, true)
	other := discoveryFixture("f", "Книга вне полки", "ru", "", "", 0)
	storeDiscoveryFixture(t, s.local, other, true)
	nextPage := discoveryFixture("9", "Ящики с книгами", "en", "", "", 0)
	storeDiscoveryFixture(t, s.local, nextPage, true)
	shelf := shelfSnapshot{Collection: localCollection{ID: shelfID, Name: "Ручная полка"},
		Members: map[string]bool{remoteID: true, removedRemoteID: true, nextPage.Record.ID: true}, Changes: map[string]bool{removed.Record.ID: false}}
	if err := s.local.putShelfLocked(shelfID, &shelf); err != nil {
		t.Fatal(err)
	}
	smart := shelfSnapshot{Collection: localCollection{ID: smartID, Name: "Умная полка", Query: "collection_id=" + shelfID + "&language=ru"}}
	if err := s.local.putShelfLocked(smartID, &smart); err != nil {
		t.Fatal(err)
	}
	s = open("first")
	s.online.Store(true)
	type shelfResult struct {
		Items       []localRecord
		Removed     []string `json:"removed_members"`
		OnDeviceIDs []string `json:"on_device_ids"`
	}
	list := func(s *readerSession, collectionID, params string) shelfResult {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, s.androidOrigin()+"/api/v1/books?collection_id="+collectionID+"&"+params, nil))
		var page shelfResult
		if err := json.Unmarshal(w.Body.Bytes(), &page); w.Code != http.StatusOK || err != nil {
			t.Fatalf("не удалось открыть полку: %d %s", w.Code, w.Body.String())
		}
		return page
	}
	localPage := list(s, shelfID, "device=true&search_scope=device&limit=1&sort=title")
	if len(localPage.Items) != 1 || localPage.Items[0].ID != local.Record.ID ||
		localPage.Items[0].SearchRemoteID != remoteID || !slices.Contains(localPage.Removed, removedRemoteID) ||
		!slices.Contains(localPage.OnDeviceIDs, nextPage.Record.ID) || reads.Load() != 0 {
		t.Fatalf("устройство не вернуло локальное членство после запуска: %+v", localPage)
	}
	smartPage := list(s, smartID, "device=true&search_scope=device&sort=title")
	if len(smartPage.Items) != 1 || smartPage.Items[0].ID != local.Record.ID ||
		!slices.Contains(smartPage.Removed, removedRemoteID) || reads.Load() != 0 {
		t.Fatalf("умная полка потеряла условия членства: %+v", smartPage)
	}
	remotePage := list(s, shelfID, "search_scope=server")
	if len(remotePage.Items) != 2 || remotePage.Items[0].ID != remoteID || reads.Load() != 1 {
		t.Fatalf("серверная выдача была заменена локальной: %+v", remotePage)
	}
	second := open("second")
	foreign := list(second, shelfID, "device=true&search_scope=device")
	if len(foreign.Items) != 0 || len(foreign.Removed) != 0 || len(foreign.OnDeviceIDs) != 0 || reads.Load() != 1 {
		t.Fatalf("членство внутренней полки видно в другом профиле: %+v", foreign)
	}
	foreignSmart := list(second, smartID, "device=true&search_scope=device")
	if len(foreignSmart.Items) != 0 || len(foreignSmart.Removed) != 0 {
		t.Fatalf("фильтр полки доступен другому профилю: %+v", foreignSmart)
	}
}

func TestAndroidCachedShelvesSurviveSlowRefreshEditAndLogout(t *testing.T) {
	id, newID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	type round struct {
		started, release chan struct{}
		items            []localCollection
	}
	plans := make(chan round, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/collections":
			select {
			case next := <-plans:
				close(next.started)
				select {
				case <-next.release:
					offlineJSON(w, http.StatusOK, shelfPage{Items: next.items})
				case <-r.Context().Done():
				}
			default:
				t.Errorf("список полок обошёл локальный кэш")
				w.WriteHeader(http.StatusBadGateway)
			}
		case "/api/v1/collections/members":
			offlineJSON(w, http.StatusOK, map[string][]string{})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	open := func(profile string) *readerSession {
		t.Helper()
		s := newReaderSession(t.Context(), pairing{origin: origin, accountID: profile}, server.Client())
		s.local, err = openLocalLibrary(data, profile, true)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.close)
		t.Cleanup(s.local.reader.Close)
		return s
	}
	previous := open("first")
	cached := localCollection{ID: id, Name: "Сохранённая полка"}
	if err := previous.local.putShelfLocked(id, &shelfSnapshot{Collection: cached, Base: &cached}); err != nil {
		t.Fatal(err)
	}
	s := open("first")
	s.online.Store(true)
	s.offlineWrites.Store(true)
	request := func(session *readerSession, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		session.ServeHTTP(w, httptest.NewRequest(method, session.androidOrigin()+path, strings.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: HTTP %d %s", method, path, w.Code, w.Body.String())
		}
		return w
	}
	assertList := func(session *readerSession, revision uint64, names ...string) {
		t.Helper()
		var page struct {
			Items    []localCollectionView `json:"items"`
			Revision uint64                `json:"shelf_revision"`
		}
		w := request(session, http.MethodGet, "/api/v1/collections", "")
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || page.Revision != revision || len(page.Items) != len(names) {
			t.Fatalf("неверная ревизия списка полок: %+v (%v)", page, err)
		}
		for i, name := range names {
			if page.Items[i].Name != name {
				t.Fatalf("чужой или устаревший список полок: %+v", page)
			}
		}
	}
	startRefresh := func(items ...localCollection) (chan struct{}, chan bool) {
		t.Helper()
		next := round{started: make(chan struct{}), release: make(chan struct{}), items: items}
		plans <- next
		done := make(chan bool, 1)
		go func() { done <- s.refreshShelves() }()
		select {
		case <-next.started:
		case <-time.After(2 * time.Second):
			t.Fatal("сервер не получил запрос фонового обновления")
		}
		return next.release, done
	}
	finish := func(release chan struct{}, done chan bool, want bool) {
		t.Helper()
		close(release)
		select {
		case changed := <-done:
			if changed != want {
				t.Fatalf("фоновое обновление подтвердилось: %t (ожидалось %t)", changed, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("обновление полок не завершилось")
		}
	}
	stale := localCollection{ID: id, Name: "Устаревшая полка"}
	release, done := startRefresh(stale)
	assertList(s, 0, cached.Name)
	s.online.Store(false)
	assertList(s, 0, cached.Name)
	request(s, http.MethodPatch, "/api/v1/collections/"+id, `{"name":"Моя правка"}`)
	finish(release, done, false)
	assertList(s, 1, "Моя правка")

	s.online.Store(true)
	fresh := localCollection{ID: newID, Name: "Новая полка"}
	release, done = startRefresh(stale, fresh)
	finish(release, done, true)
	assertList(s, 2, "Моя правка", fresh.Name)
	assertList(open("first"), 0, "Моя правка", fresh.Name)

	release, done = startRefresh(stale)
	s.close()
	finish(release, done, false)
	assertList(open("second"), 0)
	assertList(open("first"), 0, "Моя правка", fresh.Name)
}

func TestGatewayKeepsTokenUpstreamAndPreservesReaderRequests(t *testing.T) {
	const token = "123456789abcdefghijklmnopqrstuvwx"
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/settings" {
			if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
				t.Error("при проверке сервера переданы данные входа")
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		calls.Add(1)
		if r.Host != "192.168.1.12:19560" || r.Header.Get("Authorization") != "Bearer "+token ||
			r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || r.Header.Get("Cookie") != "" {
			t.Error("запрос к серверу содержит непредусмотренные заголовки или адрес")
		}
		switch r.URL.Path {
		case "/api/v1/health":
			_, _ = io.WriteString(w, `{"version":"0.1.0","ready":true}`)
		case "/api/v1/books/book/state":
			data, _ := io.ReadAll(r.Body)
			if r.Method != http.MethodPatch || string(data) != `{"favorite":true}` ||
				r.Header.Get("X-LibreShelf-Client") != "android" || r.Header.Get("Content-Type") != "application/json" {
				t.Error("изменение состояния не прошло через посредника")
			}
			_, _ = io.WriteString(w, "{}")
		case "/api/v1/books/book/download":
			if r.Header.Get("Range") != "bytes=0-2" {
				t.Error("потерян диапазон содержимого")
			}
			w.Header().Set("Content-Range", "bytes 0-2/50")
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Set-Cookie", "example=ignored")
			w.Header().Set("X-LibreShelf-Access", "reader")
			w.Header().Set("X-LibreShelf-Cover-State", "ready")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = io.WriteString(w, "PDF")
		case "/api/v1/books/redirect":
			http.Redirect(w, r, "https://example.invalid/", http.StatusFound)
		case "/api/v1/books/expired":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			t.Error("недопустимый маршрут достиг сервера")
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	client := lanClient()
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "192.168.1.12:19560" {
			t.Errorf("сетевое обращение к неожиданному адресу %q", address)
		}
		return (&net.Dialer{}).DialContext(ctx, network, upstream.Listener.Addr().String())
	}
	pair, err := parsePairing("192.168.1.12:19560", token)
	if err != nil {
		t.Fatal(err)
	}
	session := newReaderSession(t.Context(), pair, client)
	defer session.close()
	if err := session.probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, session.androidOrigin()+path, strings.NewReader(body))
		r.Header["origin"] = []string{session.androidOrigin()}
		r.Header["sec-fetch-site"] = []string{"same-origin"}
		r.Header["cookie"] = []string{"example=ignored"}
		r.Header["authorization"] = []string{"untrusted-client-value"}
		r.Header["content-type"] = []string{"application/json"}
		r.Header["x-libreshelf-client"] = []string{"untrusted-client-value"}
		r.Header["range"] = []string{"bytes=0-2"}
		w := httptest.NewRecorder()
		session.ServeHTTP(w, r)
		return w
	}
	if code := request(http.MethodPatch, "/api/v1/books/book/state", `{"favorite":true}`).Code; code != 200 {
		t.Fatalf("позиция или состояние не сохраняется: HTTP %d", code)
	}
	pdf := request(http.MethodGet, "/api/v1/books/book/download", "")
	if pdf.Code != http.StatusPartialContent || pdf.Body.String() != "PDF" || pdf.Header().Get("Content-Range") == "" || pdf.Header().Get("Set-Cookie") != "" ||
		pdf.Header().Get("X-LibreShelf-Access") != "reader" || pdf.Header().Get("X-LibreShelf-Cover-State") != "ready" {
		t.Fatal("ответ с диапазоном PDF не сохранил только необходимые данные")
	}
	redirect := request(http.MethodGet, "/api/v1/books/redirect", "")
	if redirect.Code != http.StatusBadGateway || redirect.Header().Get("Location") != "" {
		t.Fatal("перенаправление сервера принято")
	}
	expired := request(http.MethodGet, "/api/v1/books/expired", "")
	if expired.Code != http.StatusForbidden || !strings.Contains(expired.Body.String(), "session_expired") {
		t.Fatal("истёкший токен оставил ввод credentials внутри WebView")
	}
	foreign := httptest.NewRequest(http.MethodGet, session.androidOrigin()+"/api/v1/health", nil)
	foreign.Header["origin"] = []string{"https://example.invalid"}
	blocked := httptest.NewRecorder()
	session.ServeHTTP(blocked, foreign)
	if blocked.Code != http.StatusForbidden || session.readerNavigation(session.appOrigin()+"/api/v1/books/book/download") {
		t.Fatal("внешний источник или навигация к ответу API разрешены")
	}
	for _, blocked := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/maintenance/enrich"},
		{http.MethodGet, "/api/v1/books/book/metadata/history"},
	} {
		disallowed := request(blocked.method, blocked.path, "")
		var answer map[string]string
		if disallowed.Code != http.StatusNotFound || calls.Load() != 5 ||
			json.Unmarshal(disallowed.Body.Bytes(), &answer) != nil || answer["code"] != "route_unavailable" || answer["error"] == "" {
			t.Fatalf("маршрут %s: HTTP %d, запросов %d, ответ %q", blocked.path, disallowed.Code, calls.Load(), disallowed.Body.String())
		}
	}
}

func TestGatewayEndpointFailurePreservesUsableServerConnection(t *testing.T) {
	for _, test := range []struct {
		name, path     string
		upstream, want int
		online         bool
	}{
		{"ошибка подборки", "/api/v1/discovery?lane=genres", http.StatusInternalServerError, http.StatusInternalServerError, true},
		{"срок запроса подборки", "/api/v1/discovery?lane=genres", 0, http.StatusGatewayTimeout, true},
		{"медленный каталог", "/api/v1/books", 0, http.StatusGatewayTimeout, true},
		{"не готовы источники", "/api/v1/sources", http.StatusServiceUnavailable, http.StatusServiceUnavailable, true},
		{"отказ авторизации", "/api/v1/discovery?lane=genres", http.StatusUnauthorized, http.StatusServiceUnavailable, false},
		{"потеря связи", "/api/v1/discovery?lane=genres", -1, http.StatusServiceUnavailable, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if test.upstream == 0 {
					<-r.Context().Done()
					return
				}
				w.WriteHeader(test.upstream)
			}))
			defer server.Close()
			if test.upstream < 0 {
				server.Close()
			}
			origin, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			session := newReaderSession(t.Context(), pairing{origin: origin, token: strings.Repeat("p", 40)}, lanClient())
			defer session.close()
			session.local, err = openLocalLibrary(t.TempDir(), "test", false)
			if err != nil {
				t.Fatal(err)
			}
			session.online.Store(true)
			ctx := t.Context()
			if test.upstream == 0 {
				bounded, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
				ctx = bounded
			}
			r := httptest.NewRequestWithContext(ctx, http.MethodGet, session.androidOrigin()+test.path, nil)
			w := httptest.NewRecorder()
			session.ServeHTTP(w, r)
			if w.Code != test.want || session.online.Load() != test.online {
				t.Fatalf("HTTP %d, соединение %t; ожидались HTTP %d, соединение %t", w.Code, session.online.Load(), test.want, test.online)
			}
		})
	}
}

func TestAndroidBackgroundFailureKeepsHomeAndNotesAvailable(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusServiceUnavailable)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/health":
			offlineJSON(w, 200, map[string]any{"ready": true, "version": "0.3.7"})
		case "/api/v1/collections":
			if status.Load() == 0 {
				<-r.Context().Done()
				return
			}
			w.WriteHeader(int(status.Load()))
		case "/api/v1/books", "/api/v1/reading/continue", "/api/v1/annotations":
			if r.URL.Path == "/api/v1/annotations" && status.Load() == -1 {
				<-r.Context().Done()
				return
			}
			if r.URL.Query().Has("search_scope") || r.URL.Query().Has("notes_scope") {
				t.Error("device scope leaked into upstream request")
			}
			if r.URL.Path == "/api/v1/annotations" {
				offlineJSON(w, 200, annotationPage{Items: []localAnnotation{{ID: "remote", Kind: "note", Text: "Маяк на сервере"}}})
			} else {
				offlineJSON(w, 200, map[string]any{"items": []localRecord{discoveryFixture("b", "Remote book", "en", "", "", 0).Record}})
			}
		default:
			t.Errorf("unexpected request: %s", r.URL)
		}
	}))
	defer server.Close()
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := newReaderSession(t.Context(), pairing{origin: origin, token: strings.Repeat("p", 40)}, server.Client())
	defer s.close()
	if s.local, err = openLocalLibrary(t.TempDir(), "test", false); err != nil {
		t.Fatal(err)
	}
	defer s.local.reader.Close()
	local := discoveryFixture("a", "Local book", "ru", "", "", 0)
	local.Notes, err = json.Marshal(annotationPage{Items: []localAnnotation{{ID: "local", Kind: "note", Text: "Маяк на устройстве"}}})
	if err != nil {
		t.Fatal(err)
	}
	storeDiscoveryFixture(t, s.local, local, true)
	request := func(path string, want int, text string) {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, s.androidOrigin()+path, nil))
		if w.Code != want || want == http.StatusOK && !strings.Contains(w.Body.String(), text) {
			t.Fatalf("%s: HTTP %d, want %d: %s", path, w.Code, want, w.Body)
		}
	}
	check := func(want int) {
		t.Helper()
		request("/api/v1/books?search_scope=server", want, "Remote book")
		request("/api/v1/reading/continue?search_scope=server", want, "Remote book")
		request("/api/v1/annotations?notes_scope=server&q=Маяк&kind=note", want, "Маяк на сервере")
		request("/api/v1/annotations?notes_scope=device&q=Маяк&kind=note", http.StatusOK, "Маяк на устройстве")
	}
	if err := s.probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s.refreshShelves() || !s.online.Load() {
		t.Fatal("collection failure incorrectly made the home server unavailable")
	}
	check(http.StatusOK)
	// Client-level transport timeout while the enclosing request context is still active.
	status.Store(0)
	s.client.Timeout = 100 * time.Millisecond
	if s.refreshShelves() || !s.online.Load() {
		t.Fatal("collection timeout incorrectly made the home server unavailable")
	}
	status.Store(-1)
	request("/api/v1/annotations?notes_scope=server", http.StatusGatewayTimeout, "")
	if !s.online.Load() {
		t.Fatal("notes timeout incorrectly made the home server unavailable")
	}
	s.client.Timeout = 0
	status.Store(http.StatusServiceUnavailable)
	if err := s.probe(t.Context()); err != nil || !s.online.Load() {
		t.Fatalf("healthy server did not confirm connectivity after timeout: %v", err)
	}
	check(http.StatusOK)
	// A rejected token still disables remote access, while device notes remain accessible.
	status.Store(http.StatusUnauthorized)
	if s.refreshShelves() || s.online.Load() {
		t.Fatal("token rejection did not mark the connection unavailable")
	}
	check(http.StatusServiceUnavailable)
	if err := s.probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	check(http.StatusOK)
}
