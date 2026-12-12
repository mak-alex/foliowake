package integration

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/jobs"
	"libreshelf/source"
)

type copiesTransport struct{ called atomic.Bool }

func (t *copiesTransport) RoundTrip(*http.Request) (*http.Response, error) {
	t.called.Store(true)
	return nil, errors.New("проверка локальных копий вызвала сетевое чтение")
}

func TestHTTPBookCopiesUsesExactLocalFileBytes(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	app := newApp(t, filepath.Join(root, "profile"))
	transport := &copiesTransport{}
	if err := app.Resolver.Close(); err != nil {
		t.Fatal(err)
	}
	app.Resolver = source.NewResolver(source.ResolveOptions{HTTPClient: &http.Client{Transport: transport}})
	var zipBytes bytes.Buffer
	archive := zip.NewWriter(&zipBytes)
	const same = `<FictionBook><body><section><p>Первый текст A.</p></section></body></FictionBook>`
	const other = `<FictionBook><body><section><p>Первый текст B.</p></section></body></FictionBook>`
	const sourceID = "copy-source"
	archivePath := filepath.Join(root, "copies.zip")
	common := book.Metadata{Title: "Общее название", Authors: []string{"Иван Иванов", "Анна Петрова"}, Language: "ru"}
	var entries []source.Entry
	for _, file := range []struct{ key, raw string }{{"original", same}, {"identical", same}, {"different", other}, {"deleted", same}, {"unindexed", same}} {
		member := file.key + ".fb2"
		writer, err := archive.Create(member)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(writer, file.raw); err != nil {
			t.Fatal(err)
		}
		metadata := common
		if file.key == "identical" || file.key == "different" {
			metadata.Authors = []string{"Анна Петрова", "Иван Иванов"}
		}
		entries = append(entries, source.Entry{
			SourceID: sourceID, Key: file.key, Format: "fb2", Size: int64(len(same)), Availability: "present", Metadata: metadata,
			Location: source.Locator{Archive: archivePath, Member: member}, IndexDeleted: file.key == "deleted",
		})
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archivePath, zipBytes.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		key, availability string
		location          source.Locator
	}{
		{"remote", "present", source.Locator{URL: "https://example.com/remote.fb2"}},
		{"gone", "missing", source.Locator{Path: filepath.Join(root, "missing.fb2")}},
		{"read-error", "present", source.Locator{Path: filepath.Join(root, "absent.fb2")}},
	} {
		entries = append(entries, source.Entry{SourceID: sourceID, Key: item.key, Format: "fb2", Size: int64(len(same)), Availability: item.availability, Metadata: common, Location: item.location})
	}
	if err := app.Catalog.UpsertBatch(ctx, entries, 1); err != nil {
		t.Fatal(err)
	}
	if err := app.Catalog.UpsertBatch(ctx, entries[:4], 2); err != nil {
		t.Fatal(err)
	}
	if err := app.Catalog.UpsertBatch(ctx, entries[5:], 2); err != nil {
		t.Fatal(err)
	}
	if err := app.Catalog.CompleteScan(ctx, sourceID, 2, true); err != nil {
		t.Fatal(err)
	}
	api := httpapi.New(app)
	path := func(key string) string { return "/api/v1/books/" + catalog.ID(sourceID, key) + "/copies" }
	var result struct {
		Items      []catalog.Record `json:"items"`
		Possible   []catalog.Record `json:"possible"`
		Incomplete bool             `json:"incomplete"`
	}
	decodeResponse(t, apiRequest(t, api, http.MethodGet, path("original"), nil), &result)
	if len(result.Items) != 1 || result.Items[0].ID != catalog.ID(sourceID, "identical") || !result.Incomplete {
		t.Fatalf("результат проверки байтовых копий: %+v", result)
	}
	foundReordered := false
	for _, record := range result.Possible {
		switch record.ID {
		case catalog.ID(sourceID, "different"):
			foundReordered = true
		case catalog.ID(sourceID, "read-error"):
		default:
			t.Fatalf("неподходящий результат сверки метаданных: %+v", record)
		}
	}
	if !foundReordered {
		t.Fatal("совпадение после перестановки авторов не найдено")
	}
	possibleID := catalog.ID(sourceID, "different")
	status := "reading"
	position := book.Position{Fraction: 0.4}
	if _, err := app.Catalog.PatchState(ctx, possibleID, catalog.StatePatch{Status: &status, Position: &position}); err != nil {
		t.Fatal(err)
	}
	before, err := app.Catalog.Facets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if response := apiRequest(t, api, http.MethodPut, path("different")+"/visibility", map[string]bool{"hidden": true}); response.Code != http.StatusNoContent {
		t.Fatalf("скрытие возможной копии: HTTP %d, %s", response.Code, response.Body.String())
	}
	during, err := app.Catalog.Facets(ctx)
	if err != nil || during.Total != before.Total-1 || slices.ContainsFunc(during.Statuses, func(f catalog.Facet) bool { return f.Value == status }) {
		t.Fatalf("скрытая копия влияет на фильтры: %+v, %v", during, err)
	}
	stored, err := app.Catalog.Get(ctx, possibleID)
	if err != nil || stored.State.Position.Fraction != position.Fraction || stored.State.Status != status {
		t.Fatalf("скрытие изменило прогресс: %+v, %v", stored.State, err)
	}
	for _, probe := range []struct {
		ctx    context.Context
		hidden bool
		found  bool
	}{
		{ctx, false, false}, {ctx, true, true}, {catalog.WithProfile(ctx, catalog.NewID()), false, true},
	} {
		page, err := app.Catalog.Search(probe.ctx, catalog.Query{HiddenCopies: probe.hidden})
		if found := slices.ContainsFunc(page.Items, func(record catalog.Record) bool { return record.ID == possibleID }); found != probe.found || err != nil {
			t.Fatalf("видимость возможной копии: скрытые=%t, найден=%t, ошибка=%v", probe.hidden, found, err)
		}
	}
	if response := apiRequest(t, api, http.MethodPut, path("different")+"/visibility", map[string]bool{"hidden": false}); response.Code != http.StatusNoContent {
		t.Fatalf("возврат возможной копии: HTTP %d, %s", response.Code, response.Body.String())
	}
	page, err := app.Catalog.Search(ctx, catalog.Query{})
	if err != nil || !slices.ContainsFunc(page.Items, func(record catalog.Record) bool { return record.ID == possibleID }) {
		t.Fatalf("восстановленная копия отсутствует: %+v, %v", page, err)
	}
	if response := apiRequest(t, api, http.MethodGet, path("remote"), nil); response.Code != http.StatusBadRequest {
		t.Fatalf("проверка удалённого оригинала: HTTP %d", response.Code)
	}
	if transport.called.Load() {
		t.Fatal("проверка копий запустила сетевой запрос")
	}
	if state, err := app.Catalog.Get(ctx, catalog.ID(sourceID, "original")); err != nil || state.State.Status != "unread" {
		t.Fatalf("проверка копий повлияла на чтение: %+v, %v", state.State, err)
	}
}

func TestHiddenCopyIsOmittedFromTextAndNextVolumeButRemainsOnShelf(t *testing.T) {
	ctx := t.Context()
	app := newApp(t, t.TempDir())
	const phrase = "moonstone"
	var ids []string
	for i, name := range []string{"first", "hidden", "third"} {
		record, err := app.ImportBook(ctx, name+".txt", strings.NewReader(name+" "+phrase))
		if err != nil {
			t.Fatal(err)
		}
		metadata := book.Metadata{Title: name, Authors: []string{"Анна Петрова"}, Language: "ru", Series: "Лунная серия", SeriesIndex: float64(i + 1)}
		if err := app.Catalog.SetMetadata(ctx, record.ID, metadata, true); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, record.ID)
	}
	hidden := ids[1]
	shelf, err := app.Catalog.SaveCollection(ctx, catalog.Collection{Name: "Моя полка"})
	if err != nil {
		t.Fatal(err)
	}
	smartShelf, err := app.Catalog.SaveCollection(ctx, catalog.Collection{Name: "Умная полка", Query: "format=txt"})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Catalog.AddToCollection(ctx, shelf.ID, []string{hidden}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Catalog.AddAnnotation(ctx, hidden, catalog.Annotation{Kind: "note", Text: "Заметка скрытой книги"}); err != nil {
		t.Fatal(err)
	}
	if err := app.Catalog.SetCopyHidden(ctx, hidden, true); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(app)
	var filtered catalog.Page[catalog.Record]
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/books?collection_id="+smartShelf.ID+"&hidden_copies=true", nil), &filtered)
	if filtered.Total != 1 || len(filtered.Items) != 1 || filtered.Items[0].ID != hidden {
		t.Fatalf("умная полка потеряла фильтр скрытых копий: %+v", filtered)
	}
	targets, err := app.Catalog.TextTargets(ctx, catalog.TextScope{}, nil, []string{"txt"}, 10)
	if err != nil || len(targets) != 2 || slices.ContainsFunc(targets, func(target catalog.TextTarget) bool { return target.ID == hidden }) {
		t.Fatalf("скрытая запись попала в общий обход: %+v, %v", targets, err)
	}
	var task jobs.Snapshot
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/text-index", map[string]any{"book_ids": ids}), &task)
	if done := awaitJob(t, app, task); done.State != "completed" {
		t.Fatal(done)
	}
	for _, probe := range []struct {
		ctx  context.Context
		want int
	}{{ctx, 2}, {catalog.WithProfile(ctx, catalog.NewID()), 3}} {
		coverage, err := app.TextCoverage(probe.ctx, catalog.TextScope{})
		if err != nil || coverage.Eligible != probe.want || coverage.Indexed != probe.want {
			t.Fatalf("покрытие индекса профиля: %+v, %v", coverage, err)
		}
		page, err := app.SearchText(probe.ctx, phrase, catalog.TextScope{}, 60, 0)
		if err != nil || page.Total != int64(probe.want) || slices.ContainsFunc(page.Items, func(hit catalog.TextHit) bool { return hit.BookID == hidden }) != (probe.want == 3) {
			t.Fatalf("полнотекстовый поиск профиля: %+v, %v", page, err)
		}
	}
	if next, err := app.Catalog.NextInSeries(ctx, ids[0]); err != nil || next == nil || next.ID != ids[2] {
		t.Fatalf("следующий том: %+v, %v", next, err)
	}
	if page, err := app.Catalog.Search(ctx, catalog.Query{CollectionID: shelf.ID}); err != nil || len(page.Items) != 1 || page.Items[0].ID != hidden {
		t.Fatalf("книга недоступна с полки: %+v, %v", page, err)
	}
	if page, err := app.SearchText(ctx, phrase, catalog.TextScope{CollectionID: shelf.ID}, 60, 0); err != nil || len(page.Items) != 1 || page.Items[0].BookID != hidden {
		t.Fatalf("скрытая книга недоступна при поиске по выбранной полке: %+v, %v", page, err)
	}
	if record, err := app.Catalog.Get(ctx, hidden); err != nil || record.ID != hidden {
		t.Fatalf("книга недоступна напрямую: %+v, %v", record, err)
	}
	if notes, err := app.Catalog.Annotations(ctx, hidden, "note", ""); err != nil || len(notes) != 1 || notes[0].Text != "Заметка скрытой книги" {
		t.Fatalf("заметка скрытой книги недоступна: %+v, %v", notes, err)
	}
}
