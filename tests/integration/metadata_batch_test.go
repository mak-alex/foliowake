package integration

import (
	"context"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/source"
	"os"
	"path/filepath"
	"testing"
)

func TestMetadataBatchSkipsDeletedAndResumesAfterReopen(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	file := filepath.Join(root, "book.fb2")
	const description = "Встроенное описание книги."
	content := `<FictionBook><description><title-info><book-title>Книга</book-title><annotation><p>` +
		description + `</p></annotation><lang>ru</lang></title-info></description><body><section><p>Текст книги.</p></section></body></FictionBook>`
	if err := os.WriteFile(file, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, dataDir)
	const sourceID = "inpx"
	const deleted, first, second = "01-del", "02-first", "03-second"
	var entries []source.Entry
	for _, key := range []string{deleted, first, second} {
		entries = append(entries, source.Entry{
			SourceID: sourceID, Key: key, Format: "fb2", Availability: "present",
			Location: source.Locator{Path: file}, Metadata: book.Metadata{Title: key},
			IndexDeleted: key == deleted,
		})
	}
	generation, err := app.Catalog.BeginScan(ctx, sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Catalog.UpsertBatch(ctx, entries, generation); err != nil {
		t.Fatal(err)
	}
	check := func(key, wantState, wantDescription string) {
		t.Helper()
		record, err := app.Catalog.Get(ctx, catalog.ID(sourceID, key))
		if err != nil {
			t.Fatal(err)
		}
		if record.MetadataState != wantState || record.Metadata.Description != wantDescription {
			t.Errorf("книга %s: состояние %q, описание %q", key, record.MetadataState, record.Metadata.Description)
		}
	}
	batch := func(want int64) {
		t.Helper()
		task, err := app.Enrich(sourceID, 1)
		if err != nil {
			t.Fatal(err)
		}
		result := awaitJob(t, app, task)
		if result.State != "completed" || result.Processed != want || result.Total != want {
			t.Fatalf("пакет с лимитом один: %+v", result)
		}
	}
	batch(1)
	check(deleted, "basic", "")
	check(first, "enriched", description)
	check(second, "basic", "")
	prepared, err := os.ReadDir(filepath.Join(dataDir, "cache", "documents"))
	if err != nil || len(prepared) != 0 {
		t.Fatalf("извлечение метаданных заполнило кэш читателя: %v, %v", prepared, err)
	}
	if t.Failed() {
		return
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	app = newApp(t, dataDir)
	batch(1)
	batch(0)
	check(deleted, "basic", "")
	check(second, "enriched", description)
	task, err := app.EnrichBook(catalog.ID(sourceID, deleted))
	if err != nil {
		t.Fatal(err)
	}
	if result := awaitJob(t, app, task); result.State != "completed" {
		t.Fatalf("явное извлечение: %+v", result)
	}
	check(deleted, "enriched", description)
}
