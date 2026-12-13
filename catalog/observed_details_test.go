package catalog

import (
	"path/filepath"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestObservedDetailsRejectsChangedSourceWithinSameMillisecond(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	store, err := Open(ctx, filepath.Join(root, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entry := source.Entry{
		SourceID: "fixtures", Key: "zip:books.zip\x001.fb2", Format: "fb2", Availability: "present",
		Metadata: book.Metadata{Title: "Запись из каталога"},
		Location: source.Locator{Archive: filepath.Join(root, "books.zip"), Member: "1.fb2"},
	}
	if err := store.UpsertBatch(ctx, []source.Entry{entry}, 1); err != nil {
		t.Fatal(err)
	}
	observed, err := store.Get(ctx, ID(entry.SourceID, entry.Key))
	if err != nil {
		t.Fatal(err)
	}
	// Повторяет входные данные обхода с новой подписью и тем же временем миллисекунды.
	sameMillisecond := strings.Replace(bookUpsertSQL(1), "VALUES"+upsertRowValues, `SELECT
		id,account_id,source_id,source_key,library_id,metadata,title,title_norm,author_text,author_norm,language,genres,
		series,description,format,size,location,archive,member,availability,index_deleted,'новая подпись',
		seen_generation+1,added_at,updated_at FROM books WHERE id=?`, 1)
	if _, err := store.db.ExecContext(ctx, sameMillisecond, observed.ID); err != nil {
		t.Fatal(err)
	}
	stale := book.Metadata{Title: "Устаревшие сведения"}
	if err := store.ApplyObservedDetails(ctx, observed, DetailsChange{Metadata: &stale, MetadataSource: "embedded"}); err != nil {
		t.Fatal(err)
	}
	current, err := store.Get(ctx, observed.ID)
	if err != nil || current.Metadata.Title != entry.Metadata.Title || current.MetadataState != "basic" {
		t.Fatalf("сведения устаревшего наблюдения записаны: %+v %v", current, err)
	}
}
