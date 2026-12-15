package catalog

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestComicFilenameRepairUsesBoundedPagesAndRollsBackCancelledBatch(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var id, parent, unused int
	var detail string
	err = store.db.QueryRowContext(ctx, "EXPLAIN QUERY PLAN "+comicFilenameRepairPage, "comics", "").Scan(&id, &parent, &unused, &detail)
	if err != nil || !strings.Contains(detail, "SEARCH books USING INDEX books_comic_repair_seek (source_id=? AND source_key>?)") {
		t.Fatalf("ожидался поиск по ключу комикса: %q, %v", detail, err)
	}

	entries := make([]source.Entry, 0, 133)
	for n := range 128 {
		entries = append(entries, source.Entry{
			Key: fmt.Sprintf("a%03d", n), SourceID: "comics", Format: "cbz",
			Metadata: book.Metadata{Title: "Выпуск", Series: "Порт", SeriesVolume: "1", SeriesNumber: "1"},
		})
	}
	for _, key := range []string{"b", "c", "d"} {
		entries = append(entries, source.Entry{
			Key: key, SourceID: "comics", Format: "cbz",
			Metadata: book.Metadata{Title: key}, Location: source.Locator{Path: key + ".cbz"},
		})
	}
	entries = append(entries,
		source.Entry{Key: "a000-fb2", SourceID: "comics", Format: "fb2"},
		source.Entry{Key: "c", SourceID: "other", Format: "cbz", Location: source.Locator{Path: "other.cbz"}},
	)
	if err := store.UpsertBatch(ctx, entries, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, "UPDATE books SET account_id=? WHERE id=?", "member", ID("comics", "d")); err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries[:128] {
		if err := store.SetMetadata(ctx, ID(entry.SourceID, entry.Key), entry.Metadata, true); err != nil {
			t.Fatal(err)
		}
	}

	infer := func(source.Locator, bool) book.Metadata {
		return book.Metadata{Series: "Порт", SeriesNumber: "2"}
	}
	cursor, read, changed, err := store.BackfillComicFilenameBatch(ctx, "comics", "", infer)
	if err != nil || cursor != "a127" || read != 128 || changed != 0 {
		t.Fatalf("неверная первая порция: %q, %d, %d, %v", cursor, read, changed, err)
	}

	cancelled, cancel := context.WithCancel(ctx)
	defer cancel()
	_, _, _, err = store.BackfillComicFilenameBatch(cancelled, "comics", cursor, func(loc source.Locator, aliases bool) book.Metadata {
		if loc.Path == "c.cbz" {
			cancel()
		}
		return infer(loc, aliases)
	})
	if err == nil {
		t.Fatal("отменённая порция завершилась успешно")
	}
	for _, key := range []string{"b", "c"} {
		row, err := store.Get(ctx, ID("comics", key))
		if err != nil || row.Metadata.Series != "" {
			t.Fatalf("частичное изменение выпуска %q: %+v, %v", key, row.Metadata, err)
		}
	}
	cursor, read, changed, err = store.BackfillComicFilenameBatch(ctx, "comics", cursor, infer)
	if err != nil || cursor != "d" || read != 3 || changed != 2 {
		t.Fatalf("повторный запуск: %q, %d, %d, %v", cursor, read, changed, err)
	}
	for _, pair := range []struct{ profile, source, key string }{
		{"member", "comics", "d"}, {"", "other", "c"},
	} {
		row, err := store.Get(WithProfile(ctx, pair.profile), ID(pair.source, pair.key))
		if err != nil || row.Metadata.Series != "" {
			t.Fatalf("выпуск вне области обновления изменился: %+v, %v", row.Metadata, err)
		}
	}

}
