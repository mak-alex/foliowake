package integration

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/source"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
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
	common := book.Metadata{Title: "Общее название", Authors: []string{"Иван Иванов"}, Language: "ru"}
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
		entries = append(entries, source.Entry{
			SourceID: sourceID, Key: file.key, Format: "fb2", Size: int64(len(same)), Availability: "present", Metadata: common,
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
		Incomplete bool             `json:"incomplete"`
	}
	decodeResponse(t, apiRequest(t, api, http.MethodGet, path("original"), nil), &result)
	if len(result.Items) != 1 || result.Items[0].ID != catalog.ID(sourceID, "identical") || !result.Incomplete {
		t.Fatalf("результат проверки байтовых копий: %+v", result)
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
