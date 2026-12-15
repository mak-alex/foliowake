package catalog

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestINPXRevisionsTrackExportChanges(t *testing.T) {
	ctx := t.Context()
	directory := t.TempDir()
	filename := filepath.Join(directory, "catalog.sqlite")
	store, err := Open(ctx, filename)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	entry := source.Entry{SourceID: "shelf", Key: "book", Format: "epub", Size: 5,
		Location: source.Locator{Path: filepath.Join(directory, "book.epub")}, Metadata: book.Metadata{Title: "Книга"}}
	comic := source.Entry{SourceID: entry.SourceID, Key: "comic", Format: "cbr", Size: 5,
		Location: source.Locator{Archive: filepath.Join(directory, "comics.zip"), Member: "comic.cbr"}, Metadata: book.Metadata{Title: "Комикс"}}
	remote := source.Entry{SourceID: entry.SourceID, Key: "remote", Format: "epub",
		Location: source.Locator{URL: "https://example.com/book.epub"}, Metadata: book.Metadata{Title: "Сетевая книга"}}
	checkINPXRevisions(t, ctx, store, entry.SourceID, INPXRevisions{})
	if err := store.UpsertBatch(ctx, []source.Entry{entry, comic, remote}, 1); err != nil {
		t.Fatal(err)
	}
	checkINPXRevisions(t, ctx, store, entry.SourceID, INPXRevisions{Books: 1, Comics: 1})
	entry.Modified = 123
	if err := store.UpsertBatch(ctx, []source.Entry{entry, comic, remote}, 2); err != nil {
		t.Fatal(err)
	}
	id := ID(entry.SourceID, entry.Key)
	if _, err := store.PatchState(ctx, id, StatePatch{StartReading: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddAnnotation(ctx, id, Annotation{Kind: "note", Text: "Личная заметка"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetAvailability(ctx, id, "missing"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetCoverSource(ctx, id, "cover.webp", "image/webp", "embedded"); err != nil {
		t.Fatal(err)
	}
	checkINPXRevisions(t, ctx, store, entry.SourceID, INPXRevisions{Books: 1, Comics: 1})
	current, err := store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	current.Metadata.Title = "Уточнённое название"
	if err := store.SetMetadata(ctx, id, current.Metadata, true); err != nil {
		t.Fatal(err)
	}
	checkINPXRevisions(t, ctx, store, entry.SourceID, INPXRevisions{Books: 2, Comics: 1})
	current.Metadata.CoverID = "внутренняя обложка"
	if err := store.SetMetadata(ctx, id, current.Metadata, true); err != nil {
		t.Fatal(err)
	}
	checkINPXRevisions(t, ctx, store, entry.SourceID, INPXRevisions{Books: 2, Comics: 1})
	comic.Format, comic.Location.Member = "epub", "comic.epub"
	if err := store.UpsertBatch(ctx, []source.Entry{comic}, 2); err != nil {
		t.Fatal(err)
	}
	checkINPXRevisions(t, ctx, store, entry.SourceID, INPXRevisions{Books: 3, Comics: 2})
	comic.IndexDeleted = true
	if err := store.UpsertBatch(ctx, []source.Entry{comic}, 3); err != nil {
		t.Fatal(err)
	}
	checkINPXRevisions(t, ctx, store, entry.SourceID, INPXRevisions{Books: 4, Comics: 2})
	generation, err := store.BeginScan(ctx, entry.SourceID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertBatch(ctx, []source.Entry{comic}, generation); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteScan(ctx, entry.SourceID, generation, true); err != nil {
		t.Fatal(err)
	}
	checkINPXRevisions(t, ctx, store, entry.SourceID, INPXRevisions{Books: 5, Comics: 2})
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, filename)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	checkINPXRevisions(t, ctx, reopened, entry.SourceID, INPXRevisions{Books: 5, Comics: 2})
}

func TestINPXRevisionsIsolateImportsAndRollback(t *testing.T) {
	ctx := t.Context()
	directory := t.TempDir()
	store, err := Open(ctx, filepath.Join(directory, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	member := WithProfile(ctx, NewID())
	other := WithProfile(ctx, NewID())
	shared := source.Entry{SourceID: "managed-books", Key: "zip:shared", Format: "cbz", Size: 5,
		Location: source.Locator{Archive: filepath.Join(directory, "shared.zip"), Member: "shared.cbz"}, Metadata: book.Metadata{Title: "Общий комикс"}}
	private := source.Entry{SourceID: "private-books", Key: "zip:private", Format: "fb2", Size: 5,
		Location: source.Locator{Archive: filepath.Join(directory, "private.zip"), Member: "private.fb2"}, Metadata: book.Metadata{Title: "Личная книга"}}
	if err := store.UpsertBatch(ctx, []source.Entry{shared}, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertBatch(member, []source.Entry{private}, 0); err != nil {
		t.Fatal(err)
	}
	checkINPXRevisions(t, ctx, store, "", INPXRevisions{Comics: 1})
	checkINPXRevisions(t, other, store, "", INPXRevisions{Comics: 1})
	checkINPXRevisions(t, member, store, "", INPXRevisions{Books: 1, Comics: 1})
	checkINPXRevisions(t, member, store, shared.SourceID, INPXRevisions{Comics: 1})
	checkINPXRevisions(t, other, store, private.SourceID, INPXRevisions{})

	batch := make([]source.Entry, 65)
	for i := range batch[:64] {
		batch[i] = private
		batch[i].Key = strconv.Itoa(i)
	}
	if err := store.UpsertBatch(member, batch, 0); err == nil {
		t.Fatal("некорректная порция импорта принята")
	}
	checkINPXRevisions(t, member, store, "", INPXRevisions{Books: 1, Comics: 1})
}

func TestINPXFolderRevisionsReconcileAndFollowMoves(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	filename := filepath.Join(root, "catalog.sqlite")
	store, err := Open(ctx, filename)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	def := source.Definition{ID: "fixture", Kind: "files", Enabled: true, Recursive: true, INPXFolders: []string{"Север", "Север/Серия", "Юг"}}
	comic := func(key string) source.Entry {
		return source.Entry{SourceID: def.ID, Key: key, Format: "cbz", Metadata: book.Metadata{Title: "Выпуск"},
			Location: source.Locator{Archive: filepath.Join(root, "book.zip"), Member: "book.cbz"}}
	}
	upsert := func(ctx context.Context, entries ...source.Entry) {
		t.Helper()
		if err := store.UpsertBatch(ctx, entries, 0); err != nil {
			t.Fatal(err)
		}
	}
	syncFolders := func() {
		t.Helper()
		if err := store.SyncINPXFolderRevisions(ctx, []source.Definition{def}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(folder string, want INPXRevisions) {
		t.Helper()
		if got, err := store.INPXFolderRevisions(ctx, def.ID, folder); err != nil || got != want {
			t.Fatalf("ревизия папки %q: %+v, ожидается %+v, ошибка %v", folder, got, want, err)
		}
	}
	reopen := func() {
		t.Helper()
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		store, err = Open(ctx, filename)
		if err != nil {
			t.Fatal(err)
		}
	}
	upsert(ctx, comic("file:Север/Серия/one.cbz"))
	// Начальная регистрация читает сохранённую общую ревизию прежней версии.
	if _, err := store.db.ExecContext(ctx, `DROP TABLE inpx_export_folder_revisions`); err != nil {
		t.Fatal(err)
	}
	reopen()
	checkINPXRevisions(t, ctx, store, def.ID, INPXRevisions{Comics: 1})
	syncFolders()
	for _, folder := range def.INPXFolders {
		check(folder, INPXRevisions{Comics: 1})
	}
	entry := comic("zip:Север/Серия/two.zip#book.cbz")
	upsert(ctx, entry, comic("file:Севернее/one.cbz"))
	check("Север", INPXRevisions{Comics: 2})
	check("Север/Серия", INPXRevisions{Comics: 2})
	check("Юг", INPXRevisions{Comics: 1})
	upsert(WithProfile(ctx, NewID()), comic("file:Север/Серия/private.cbz"))
	check("Север/Серия", INPXRevisions{Comics: 2})
	if _, err := store.db.ExecContext(ctx, `UPDATE books SET source_key='file:Юг/two.cbz' WHERE id=?`, ID(def.ID, entry.Key)); err != nil {
		t.Fatal(err)
	}
	for _, folder := range def.INPXFolders {
		check(folder, INPXRevisions{Comics: 4})
	}
	def.INPXFolders = []string{"Юг"}
	syncFolders()
	if _, err := store.INPXFolderRevisions(ctx, def.ID, "Север"); !IsNotFound(err) {
		t.Fatalf("удалённая папка осталась зарегистрирована: %v", err)
	}
	text := comic("file:Север/one.fb2")
	text.Format = "fb2"
	upsert(ctx, text)
	reopen()
	def.INPXFolders = []string{"Север", "Юг"}
	syncFolders()
	check("Север", INPXRevisions{Books: 1, Comics: 4})
	check("Юг", INPXRevisions{Comics: 4})
}

func checkINPXRevisions(t *testing.T, ctx context.Context, store *Store, sourceID string, want INPXRevisions) {
	t.Helper()
	got, err := store.INPXRevisions(ctx, sourceID)
	if err != nil || got != want {
		t.Fatalf("поколения INPX для %q: %+v, ожидаются %+v, ошибка %v", sourceID, got, want, err)
	}
}
