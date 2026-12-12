package integration

import (
	"fmt"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/source"
	"math"
	"path/filepath"
	"testing"
)

func TestResumableBatchKeepsRowOrderAndRollsBackWholePortion(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "catalog.sqlite")
	const sourceID, fingerprint = "inpx", "fingerprint"
	open := func() *catalog.Store {
		t.Helper()
		store, err := catalog.Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		return store
	}
	checkCount := func(store *catalog.Store, q string, want int64) {
		t.Helper()
		page, err := store.Search(ctx, catalog.Query{SourceID: sourceID, Q: q})
		if err != nil || page.Total != want {
			t.Fatalf("выдача для %q: %d, ожидалось %d, ошибка %v", q, page.Total, want, err)
		}
	}
	entries := func(start, count int) []source.Entry {
		out := make([]source.Entry, count)
		for i := range out {
			out[i] = source.Entry{SourceID: sourceID, Key: fmt.Sprint(start + i), Format: "fb2", Metadata: book.Metadata{Title: "Запись"}}
		}
		return out
	}
	store := open()
	generation, _, err := store.BeginResumableScan(ctx, sourceID, fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	first := entries(0, 70)
	first[0].Metadata.Title = "Исходный"
	first[1].Key = first[0].Key
	first[1].Metadata.Title = "Обновлённый"
	first[len(first)-1].Metadata.Title = "Хвост"
	cursor := source.ScanCursor{Line: len(first), Entries: len(first)}
	if err := store.UpsertResumableBatch(ctx, first, generation, fingerprint, cursor); err != nil {
		t.Fatal(err)
	}
	checkCount(store, "", 69)
	checkCount(store, "Исходный", 0)
	checkCount(store, "Обновлённый", 1)
	checkCount(store, "Хвост", 1)

	next := entries(len(first), 130)
	last := &next[len(next)-1]
	last.Metadata.SeriesIndex = math.NaN()
	end := source.ScanCursor{Line: len(first) + len(next), Entries: len(first) + len(next)}
	if err := store.UpsertResumableBatch(ctx, next, generation, fingerprint, end); err == nil {
		t.Fatal("SQLite приняла порцию с недопустимыми метаданными")
	}
	checkCount(store, "", 69)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = open()
	gotGeneration, gotCursor, err := store.BeginResumableScan(ctx, sourceID, fingerprint)
	if err != nil || gotGeneration != generation || gotCursor != cursor {
		t.Fatalf("возобновление после сбоя: поколение %d, курсор %+v, ошибка %v", gotGeneration, gotCursor, err)
	}
	last.Metadata.SeriesIndex = 0
	last.Metadata.Title = "Продолжение"
	if err := store.UpsertResumableBatch(ctx, next, gotGeneration, fingerprint, end); err != nil {
		t.Fatal(err)
	}
	checkCount(store, "", 199)
	checkCount(store, "Продолжение", 1)
}
