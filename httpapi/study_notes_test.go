package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/service"
	"libreshelf/source"
)

func TestStudyNoteLostResponseAndCompetingEdits(t *testing.T) {
	ctx := t.Context()
	app, err := service.New(ctx, service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	shelf, err := app.Catalog.SaveCollection(ctx, catalog.Collection{Name: "Конспекты"})
	if err != nil {
		t.Fatal(err)
	}
	entry := source.Entry{SourceID: "fixtures", Key: "atlas", Format: "epub", Metadata: book.Metadata{Title: "Атлас", Authors: []string{"Анна Лесная"}}}
	if err := app.Catalog.UpsertBatch(ctx, []source.Entry{entry}, 1); err != nil {
		t.Fatal(err)
	}
	makeCitation := func(quote string) catalog.Annotation {
		t.Helper()
		a, err := app.Catalog.AddAnnotation(ctx, catalog.ID(entry.SourceID, entry.Key), catalog.Annotation{
			Kind: "highlight", Position: book.Position{Chapter: 2, Quote: quote},
		})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	digest := func(quote string) string {
		sum := sha256.Sum256([]byte(quote))
		return hex.EncodeToString(sum[:])
	}
	a := makeCitation("Маяк на западном берегу\nДальний свет")
	b := makeCitation("Карта восточного берега")
	c := makeCitation("Описание гавани")
	root := "/api/v1/collections/" + shelf.ID + "/study-notes"
	handler := New(app)
	var drop atomic.Bool
	dropped := make(chan int, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == http.MethodPost || r.Method == http.MethodPatch) && drop.CompareAndSwap(true, false) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, r)
			dropped <- response.Code
			panic(http.ErrAbortHandler)
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	send := func(method, path string, m catalog.StudyNoteMutation) (*http.Response, error) {
		t.Helper()
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, method, server.URL+path, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-LibreShelf-Client", "web")
		return server.Client().Do(req)
	}
	check := func(method, path string, m catalog.StudyNoteMutation, status int, result any) {
		t.Helper()
		response, err := send(method, path, m)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != status || json.NewDecoder(response.Body).Decode(result) != nil {
			t.Fatalf("HTTP %d, ожидался %d: %+v", response.StatusCode, status, result)
		}
	}
	start := catalog.StudyNoteMutation{
		NoteID: catalog.NewID(), OperationID: catalog.NewID(), Title: "Наблюдения", Body: "Исходный текст",
		CitationID: a.ID, CitationSHA256: digest(a.Position.Quote),
	}
	loseResponse := func(method, path string, m catalog.StudyNoteMutation) {
		t.Helper()
		drop.Store(true)
		if response, err := send(method, path, m); err == nil {
			response.Body.Close()
			t.Fatal("Потерянный ответ неожиданно дошёл до клиента")
		}
		select {
		case code := <-dropped:
			if code != http.StatusOK {
				t.Fatalf("Сохранение до обрыва ответа вернуло HTTP %d", code)
			}
		default:
			t.Fatal("Сервер не обработал запрос")
		}
	}
	loseResponse(http.MethodPost, root, start)
	selectedQuote := a.Position.Quote
	a.Position.Quote = "Цитата перепривязана после сохранения"
	if _, err := app.Catalog.UpdateAnnotation(ctx, a.ID, a); err != nil {
		t.Fatal(err)
	}
	path := root + "/" + start.NoteID
	var created catalog.StudyNote
	check(http.MethodPost, root, start, http.StatusOK, &created)
	if created.ID != start.NoteID || created.Revision != 1 || len(created.Citations) != 1 || created.Citations[0].Quote != selectedQuote {
		t.Fatalf("Повтор изменил создание или утверждённую цитату: %+v", created)
	}
	conflict := map[string]string{}
	check(http.MethodPatch, path, start, http.StatusConflict, &conflict)
	changed := start
	changed.Body = "Другое содержимое операции"
	check(http.MethodPost, root, changed, http.StatusConflict, &conflict)
	first := catalog.StudyNoteMutation{
		OperationID: catalog.NewID(), Title: created.Title, Body: "Текст первого устройства", Revision: created.Revision,
		CitationID: b.ID, CitationSHA256: digest(b.Position.Quote),
	}
	second := catalog.StudyNoteMutation{
		OperationID: catalog.NewID(), Title: created.Title, Body: "Текст второго устройства", Revision: created.Revision,
		CitationID: c.ID, CitationSHA256: digest(c.Position.Quote),
	}
	loseResponse(http.MethodPatch, path, first)
	var replayed catalog.StudyNote
	check(http.MethodPatch, path, first, http.StatusOK, &replayed)
	if replayed.Revision != 2 || len(replayed.Citations) != 2 || replayed.Citations[1].Quote != b.Position.Quote {
		t.Fatalf("Повтор правки продублировал цитату: %+v", replayed)
	}
	check(http.MethodPatch, path, second, http.StatusConflict, &conflict)
	if conflict["code"] != "study_note_conflict" {
		t.Fatalf("Нет ошибки несовпавшей версии: %+v", conflict)
	}
	check(http.MethodPost, root, start, http.StatusOK, &created)
	if created.Revision != 1 || created.Body != start.Body || len(created.Citations) != 1 {
		t.Fatalf("Повтор создания изменил исходное подтверждение: %+v", created)
	}
	quoteConflict := catalog.StudyNoteMutation{
		NoteID: catalog.NewID(), OperationID: catalog.NewID(), Title: "Новый конспект", Body: "Сохранённый черновик",
		CitationID: a.ID, CitationSHA256: digest(selectedQuote),
	}
	check(http.MethodPost, root, quoteConflict, http.StatusConflict, &conflict)
	if conflict["code"] != "study_quote_conflict" {
		t.Fatalf("Нет ошибки изменившейся цитаты: %+v", conflict)
	}
	var saved catalog.StudyNote
	check(http.MethodGet, path, catalog.StudyNoteMutation{}, http.StatusOK, &saved)
	if saved.Body != first.Body || saved.Revision != 2 || len(saved.Citations) != 2 || saved.Citations[0].Quote != selectedQuote {
		t.Fatalf("Сервер потерял подтверждённую версию: %+v", saved)
	}
	list, err := app.Catalog.StudyNotes(ctx, shelf.ID, "")
	if err != nil || len(list) != 1 {
		t.Fatalf("Повторы создали дополнительные записи: %+v, %v", list, err)
	}
	mergedBody := first.Body + "\n\n" + second.Body
	merge := second
	merge.OperationID, merge.Revision, merge.Body = catalog.NewID(), saved.Revision, mergedBody
	merge.Title = "Наблюдения двух устройств"
	check(http.MethodPatch, path, merge, http.StatusOK, &saved)
	if saved.Body != mergedBody || saved.Revision != 3 || len(saved.Citations) != 3 || saved.Citations[2].Quote != c.Position.Quote {
		t.Fatalf("Рассмотренное объединение потеряло одну из правок: %+v", saved)
	}
	var oldReceipt catalog.StudyNote
	check(http.MethodPatch, path, first, http.StatusOK, &oldReceipt)
	if oldReceipt.Revision != 2 || oldReceipt.Title != first.Title || oldReceipt.Body != first.Body || len(oldReceipt.Citations) != 2 ||
		oldReceipt.Citations[1].Quote != b.Position.Quote {
		t.Fatalf("Повтор должен вернуть принятую версию первой правки: %+v", oldReceipt)
	}
	changedFirst := first
	changedFirst.Body = "Новые данные с уже принятым идентификатором"
	check(http.MethodPatch, path, changedFirst, http.StatusConflict, &conflict)
	check(http.MethodGet, path, catalog.StudyNoteMutation{}, http.StatusOK, &saved)
	if saved.Body != mergedBody || saved.Title != merge.Title || saved.Revision != 3 || len(saved.Citations) != 3 {
		t.Fatalf("Повтор вернул каталог к более ранней версии: %+v", saved)
	}
}
