package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"libreshelf/book"
)

func TestAndroidStudyNoteDraftsSurviveRestartAndMerge(t *testing.T) {
	ctx := t.Context()
	shelf := localCollection{ID: strings.Repeat("a", 32), Name: "Обычная полка"}
	note := book.StudyNote{ID: strings.Repeat("b", 32), CollectionID: shelf.ID, Title: "Конспект", Body: "Исходный текст", Revision: 1}
	bookID := strings.Repeat("c", 32)
	west := localAnnotation{ID: strings.Repeat("d", 32), Kind: "highlight", Position: book.Position{Quote: "Западный берег"}}
	east := localAnnotation{ID: strings.Repeat("e", 32), Kind: "highlight", Position: book.Position{Quote: "Восточный берег"}}
	quotes := map[string]localAnnotation{west.ID: west, east.ID: east}
	var mu sync.Mutex
	current := note
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/api/v1/health":
			offlineJSON(w, 200, map[string]any{"version": "test", "ready": true, "offline_writes": true, "study_note_sync": true})
		case r.URL.Path == "/api/v1/collections":
			offlineJSON(w, 200, shelfPage{Items: []localCollection{shelf}})
		case r.URL.Path == "/api/v1/collections/members":
			offlineJSON(w, 200, map[string][]string{})
		case r.URL.Path == studyPath(shelf.ID, note.ID) && r.Method == http.MethodGet:
			offlineJSON(w, 200, current)
		case r.URL.Path == studyPath(shelf.ID, note.ID) && r.Method == http.MethodPatch:
			var mutation book.StudyNoteMutation
			if err := json.NewDecoder(r.Body).Decode(&mutation); err != nil || mutation.NoteID != note.ID || !validBookID(mutation.OperationID) {
				offlineError(w, 400, "invalid_request", "Некорректная операция")
				return
			}
			if mutation.Revision != current.Revision {
				offlineError(w, 409, "study_note_conflict", "Устаревшая правка")
				return
			}
			current.Title, current.Body = mutation.Title, mutation.Body
			current.Revision++
			if a, ok := quotes[mutation.CitationID]; ok {
				current.Citations = append(current.Citations, book.StudyQuote{AnnotationID: a.ID, Quote: a.Position.Quote})
			}
			offlineJSON(w, 200, current)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	open := func(data, account string) *readerSession {
		t.Helper()
		session := newReaderSession(ctx, pairing{origin: origin, accountID: account}, server.Client())
		session.syncReady = make(chan struct{})
		session, err = openOfflineSession(session, data)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(session.close)
		return session
	}
	request := func(session *readerSession, method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		session.ServeHTTP(w, httptest.NewRequest(method, session.androidOrigin()+path, strings.NewReader(body)))
		if w.Code != status {
			t.Fatalf("%s %s вернуло HTTP %d вместо %d: %s", method, path, w.Code, status, w.Body)
		}
		return w
	}
	read := func(session *readerSession) studyView {
		t.Helper()
		var view studyView
		if err := json.Unmarshal(request(session, http.MethodGet, studyPath(shelf.ID, note.ID), "", 200).Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		return view
	}
	seed := func(session *readerSession, quote localAnnotation) {
		t.Helper()
		if err := session.probe(ctx); err != nil || !session.studyNotesRemote.Load() || !session.refreshShelves() {
			t.Fatalf("Сервер с конспектами недоступен: %v", err)
		}
		raw, err := json.Marshal(annotationPage{Items: []localAnnotation{
			{ID: quote.ID, BookID: bookID, Kind: quote.Kind, UpdatedAt: quote.UpdatedAt, Position: quote.Position},
		}})
		if err != nil {
			t.Fatal(err)
		}
		storeDiscoveryFixture(t, session.local, localBook{Record: localRecord{
			ID: bookID, Metadata: book.Metadata{Title: "Атлас"}, Format: "txt",
		}, Notes: raw}, true)
		if view := read(session); view.Revision != 1 {
			t.Fatalf("Исходный конспект не закэширован: %+v", view)
		}
		session.online.Store(false)
	}
	edit := func(session *readerSession, text, quote string, revision int64, resolve string, status int) {
		t.Helper()
		edit := map[string]any{"title": note.Title, "body": text, "citation_id": quote, "revision": revision, "resolve": resolve}
		if resolve != "" {
			edit["draft_version"] = read(session).DraftVersion
		}
		body, _ := json.Marshal(edit)
		request(session, http.MethodPatch, studyPath(shelf.ID, note.ID), string(body), status)
	}
	oneDir, twoDir := t.TempDir(), t.TempDir()
	one, two := open(oneDir, "reader"), open(twoDir, "reader")
	seed(one, west)
	seed(two, east)
	edit(one, "Запад", east.ID, 1, "", 400)
	edit(one, "Запад", west.ID, 1, "", 200)
	edit(two, "Восток", east.ID, 1, "", 200)
	op := two.local.study.Notes[note.ID].Mutation.OperationID
	edit(two, "Устаревшая правка", "", 1, "", 409)
	latestBody := "Восток после второй правки"
	editBody, _ := json.Marshal(map[string]any{"title": note.Title, "body": latestBody, "revision": 1, "draft_version": op})
	request(two, http.MethodPatch, studyPath(shelf.ID, note.ID), string(editBody), 200)
	request(two, http.MethodPatch, studyPath(shelf.ID, note.ID), string(editBody), 409)
	request(two, http.MethodDelete, "/api/v1/collections/"+shelf.ID, "", 409)
	one.close()
	two.close()
	one, two = open(oneDir, "reader"), open(twoDir, "reader")
	if view := read(two); !view.Pending || view.Body != latestBody || len(view.Citations) != 1 || view.Citations[0].Quote != east.Position.Quote ||
		two.local.study.Notes[note.ID].Mutation.OperationID != op {
		t.Fatalf("Черновик или стабильная операция не пережили перезапуск: %+v", view)
	}
	var localSearch struct {
		Items  []studyView
		Cached bool
	}
	search := studyPath(shelf.ID, "") + "?" + url.Values{"q": {"ВТОРОЙ ПРАВКИ"}}.Encode()
	result := request(two, http.MethodGet, search, "", 200)
	if err := json.Unmarshal(result.Body.Bytes(), &localSearch); err != nil || !localSearch.Cached ||
		len(localSearch.Items) != 1 || localSearch.Items[0].ID != note.ID || !localSearch.Items[0].Pending {
		t.Fatalf("Офлайн-поиск потерял новую правку: %s (%v)", result.Body, err)
	}
	other := open(twoDir, "other")
	request(other, http.MethodGet, studyPath(shelf.ID, note.ID), "", 503)
	other.close()
	for _, session := range []*readerSession{one, two} {
		if err := session.probe(ctx); err != nil {
			t.Fatal(err)
		}
		session.syncStudyNotes()
	}
	if view := read(two); view.Conflict != "study_note_conflict" || view.Remote == nil || view.Remote.Body != "Запад" ||
		view.Body != latestBody || len(view.Citations) != 1 || view.Citations[0].Quote != east.Position.Quote ||
		len(view.Remote.Citations) != 1 || view.Remote.Citations[0].Quote != west.Position.Quote {
		t.Fatalf("Конфликт потерял текст или одну из цитат: %+v", view)
	}
	two.close()
	two = open(twoDir, "reader")
	download := httptest.NewRecorder()
	query := url.Values{"format": {"study-markdown"}, "collection_id": {shelf.ID}, "note_id": {note.ID}}
	req := httptest.NewRequest(http.MethodPost, two.androidOrigin()+"/api/v1/android/notes-export?"+query.Encode(), nil)
	two.saveNotesExport(download, req, func(path, name string) (string, error) {
		raw, err := os.ReadFile(path)
		if err != nil || name != "foliowake-study-note.md" || !strings.Contains(string(raw), east.Position.Quote) ||
			!strings.Contains(string(raw), "libreshelf://annotation/"+east.ID) {
			t.Fatalf("Неверный Markdown локального черновика %s: %s, %v", name, raw, err)
		}
		return path, nil
	})
	if download.Code != http.StatusNoContent {
		t.Fatalf("Не удалось открыть системное сохранение: %s", download.Body)
	}
	edit(two, "Запад и Восток", "", 2, "merge", 200)
	if err := two.probe(ctx); err != nil {
		t.Fatal(err)
	}
	two.syncStudyNotes()
	mu.Lock()
	merged := current
	mu.Unlock()
	if merged.Body != "Запад и Восток" || merged.Revision != 3 || len(merged.Citations) != 2 ||
		merged.Citations[0].Quote != west.Position.Quote || merged.Citations[1].Quote != east.Position.Quote {
		t.Fatalf("После явного объединения не сохранились обе правки: %+v", merged)
	}
	if view := read(two); view.Pending || view.Conflict != "" {
		t.Fatalf("Подтверждённый конспект остался ожидающим: %+v", view)
	}
}

func TestStudyNotesWaitForNewShelf(t *testing.T) {
	var acceptShelf, shelfExists atomic.Bool
	var noteAttempts atomic.Int32
	mutations := make(chan book.StudyNoteMutation, 3)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			offlineJSON(w, 200, map[string]any{"version": "test", "ready": true, "offline_writes": true, "study_note_sync": true})
			return
		}
		if r.URL.Path == "/api/v1/collections" && r.Method == http.MethodPost {
			if !acceptShelf.Load() {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			var shelf localCollection
			if err := json.NewDecoder(r.Body).Decode(&shelf); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			shelfExists.Store(true)
			offlineJSON(w, 200, shelf)
			return
		}
		if strings.Contains(r.URL.Path, "/study-notes") && (r.Method == http.MethodPost || r.Method == http.MethodPatch) {
			noteAttempts.Add(1)
			if !shelfExists.Load() {
				offlineError(w, 404, "not_found", "полка ещё отсутствует")
				return
			}
			var m book.StudyNoteMutation
			if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			mutations <- m
			if noteAttempts.Load() == 1 {
				// Сервер применил создание, но Android ещё не получил подтверждение.
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			path := strings.Split(r.URL.Path, "/")
			offlineJSON(w, 200, book.StudyNote{ID: m.NoteID, CollectionID: path[4], Title: m.Title, Body: m.Body, Revision: m.Revision + 1})
			return
		}
		offlineError(w, 404, "not_found", "не найдено")
	}))
	defer server.Close()
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := newReaderSession(t.Context(), pairing{origin: origin, accountID: "reader"}, server.Client())
	s.syncReady = make(chan struct{})
	s, err = openOfflineSession(s, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.online.Store(false)
	request := func(method, path, body string, out any) {
		t.Helper()
		recorder := httptest.NewRecorder()
		s.ServeHTTP(recorder, httptest.NewRequest(method, s.androidOrigin()+path, strings.NewReader(body)))
		if recorder.Code != 200 || json.Unmarshal(recorder.Body.Bytes(), out) != nil {
			t.Fatalf("%s %s: %d %s", method, path, recorder.Code, recorder.Body)
		}
	}
	var shelf localCollection
	request(http.MethodPost, "/api/v1/collections", `{"name":"Офлайн-курс"}`, &shelf)
	var draft studyView
	request(http.MethodPost, studyPath(shelf.ID, ""), `{"title":"Конспект","body":"Текст черновика"}`, &draft)
	if !draft.Pending {
		t.Fatalf("Не сохранён черновик: %+v", draft)
	}
	initial := draft
	edit, _ := json.Marshal(map[string]any{"title": draft.Title, "body": "Последняя версия офлайн", "revision": draft.Revision, "draft_version": draft.DraftVersion})
	request(http.MethodPatch, studyPath(shelf.ID, draft.ID), string(edit), &draft)
	s.online.Store(true)
	s.syncLocalShelves()
	if shelfExists.Load() || !s.online.Load() {
		t.Fatal("Имитация должна оставить связь без подтверждения полки")
	}
	s.syncStudyNotes()
	acceptShelf.Store(true)
	s.syncLocalShelves()
	if !shelfExists.Load() {
		t.Fatal("Сервер не подтвердил полку со второй попытки")
	}
	s.syncStudyNotes()
	item := s.local.study.Notes[draft.ID]
	if item.Mutation == nil || item.Mutation.Revision != 0 || item.view().Body != draft.Body || len(mutations) != 1 {
		t.Fatalf("Потерянное подтверждение затёрло местную правку: %+v", item.view())
	}
	m := <-mutations
	if m.OperationID != initial.DraftVersion || m.Body != initial.Body || m.Revision != 0 {
		t.Fatalf("Операция создания изменилась перед отправкой: %+v", m)
	}
	if err := s.probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.syncStudyNotes()
	item = s.local.study.Notes[draft.ID]
	if item.Mutation == nil || item.Mutation.Revision != 1 || item.view().Body != draft.Body || len(mutations) != 1 || <-mutations != m {
		t.Fatalf("Повтор изменил создание или потерял местную правку: %+v", item.view())
	}
	s.syncStudyNotes()
	latest := s.local.study.Notes[draft.ID]
	if latest.Mutation != nil || latest.Conflict != "" || latest.Base.Body != draft.Body || latest.Base.Revision != 2 || noteAttempts.Load() != 3 {
		t.Fatalf("Не отправлена последняя правка: %+v, попыток %d", latest.view(), noteAttempts.Load())
	}
	// Удалённая на сервере полка уже проходила подтверждение.
	shelfExists.Store(false)
	var orphan studyView
	request(http.MethodPost, studyPath(shelf.ID, ""), `{"title":"Сохранить черновик","body":"Текст после удаления полки"}`, &orphan)
	s.syncStudyNotes()
	stored := s.local.study.Notes[orphan.ID].view()
	if !stored.Pending || stored.Conflict != "study_note_conflict" || stored.Body != orphan.Body || noteAttempts.Load() != 4 {
		t.Fatalf("Не сохранён черновик при окончательном отказе: %+v", stored)
	}
}

func TestStudyNotesRetiredSessionCannotOverwriteCurrentDraft(t *testing.T) {
	shelf, id := strings.Repeat("a", 32), strings.Repeat("b", 32)
	path := studyPath(shelf, id)
	remote := book.StudyNote{ID: id, CollectionID: shelf, Title: "Конспект", Body: "Исходный текст", Revision: 1}
	var delay atomic.Bool
	inFlight, finish := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(finish) })
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			offlineJSON(w, 200, map[string]any{"version": "test", "ready": true, "offline_writes": true, "study_note_sync": true})
			return
		}
		if r.URL.Path == path && r.Method == http.MethodGet {
			if delay.CompareAndSwap(true, false) {
				close(inFlight)
				select {
				case <-finish:
				case <-r.Context().Done():
				}
			}
			offlineJSON(w, 200, remote)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	defer release()
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	open := func() *readerSession {
		t.Helper()
		s := newReaderSession(t.Context(), pairing{origin: origin, accountID: "reader"}, server.Client())
		s.syncReady = make(chan struct{})
		s, err := openOfflineSession(s, data)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.close)
		return s
	}
	request := func(s *readerSession, method string, body io.Reader) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, s.androidOrigin()+path, body))
		return w
	}
	old := open()
	if err := old.probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	if w := request(old, http.MethodGet, nil); w.Code != 200 {
		t.Fatalf("Не произведено кеширование: %d %s", w.Code, w.Body)
	}
	delay.Store(true)
	retiredRead, retiredWrite := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	go func() { retiredRead <- request(old, http.MethodGet, nil) }()
	select {
	case <-inFlight:
	case <-time.After(2 * time.Second):
		t.Fatal("GET не дошёл до сервера")
	}
	body, writer := io.Pipe()
	defer writer.Close()
	go func() {
		defer body.Close()
		retiredWrite <- request(old, http.MethodPatch, body)
	}()
	if _, err := io.WriteString(writer, "{"); err != nil {
		t.Fatal(err)
	}
	other := book.StudyNote{ID: strings.Repeat("c", 32), CollectionID: strings.Repeat("d", 32), Title: "Другая полка", Revision: 1}
	closed := make(chan struct{})
	func() {
		old.local.mu.Lock()
		defer old.local.mu.Unlock()
		go func() { old.close(); close(closed) }()
		select {
		case <-old.ctx.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("Закрытие не отменило контекст сеанса")
		}
		select {
		case <-closed:
			t.Fatal("Сеанс закрылся до завершения локальной записи")
		case <-time.After(40 * time.Millisecond):
		}
		if err := old.local.putStudyLocked(other.ID, studyDraft{Base: other}); err != nil {
			t.Fatal(err)
		}
	}()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Закрытие сессии заблокировали незавершённые сетевой GET или тело PATCH")
	}
	current := open()
	if found := current.local.study.Notes[other.ID].Base; found.ID != other.ID {
		t.Fatalf("Сессия потеряла завершённую запись другой полки: %+v", found)
	}
	draft := `{"title":"Конспект","body":"Новый офлайн-черновик","revision":1}`
	if w := request(current, http.MethodPatch, strings.NewReader(draft)); w.Code != 200 {
		t.Fatalf("Не сохранён черновик нового сеанса: %d %s", w.Code, w.Body)
	}
	release()
	if _, err := io.WriteString(writer, `"title":"Конспект","body":"Правка старого сеанса","revision":1}`); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	for request, response := range map[string]<-chan *httptest.ResponseRecorder{"GET": retiredRead, "PATCH": retiredWrite} {
		select {
		case w := <-response:
			if w.Code == 200 {
				t.Fatalf("%s закрытого сеанса вернул успех: %s", request, w.Body)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s закрытого сеанса не завершился", request)
		}
	}
	current.close()
	restored := open()
	w := request(restored, http.MethodGet, nil)
	var note studyView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &note) != nil || !note.Pending || note.Body != "Новый офлайн-черновик" {
		t.Fatalf("Старый сеанс затёр новый черновик: %d %s", w.Code, w.Body)
	}
}
