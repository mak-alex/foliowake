package catalog

import (
	"path/filepath"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestProfileScopeMigratesExistingOwnerData(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "catalog.sqlite")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	entry := source.Entry{SourceID: "library", Key: "book", Format: "txt", Metadata: book.Metadata{Title: "Книга владельца"}}
	id := ID(entry.SourceID, entry.Key)
	if err := store.UpsertBatch(ctx, []source.Entry{entry}, 0); err != nil {
		t.Fatal(err)
	}
	status := "reading"
	if _, err := store.PatchState(ctx, id, StatePatch{Status: &status}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddAnnotation(ctx, id, Annotation{Kind: "note", Text: "Старая заметка"}); err != nil {
		t.Fatal(err)
	}
	shelf, err := store.SaveCollection(ctx, Collection{Name: "Старая полка"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddToCollection(ctx, shelf.ID, []string{id}); err != nil {
		t.Fatal(err)
	}
	_, err = store.db.ExecContext(ctx, `
		DROP INDEX books_account;
		DROP INDEX books_visible_count;
		DROP INDEX annotations_account;
		ALTER TABLE books DROP COLUMN account_id;
		ALTER TABLE annotations DROP COLUMN account_id;
		ALTER TABLE collections DROP COLUMN account_id;
		ALTER TABLE reading_states RENAME TO scoped_states;
		CREATE TABLE reading_states(book_id TEXT PRIMARY KEY REFERENCES books(id),favorite INTEGER NOT NULL DEFAULT 0,
			status TEXT NOT NULL DEFAULT 'unread',rating INTEGER NOT NULL DEFAULT 0,position TEXT NOT NULL DEFAULT '{}',
			fraction REAL NOT NULL DEFAULT 0,updated_at INTEGER NOT NULL);
		INSERT INTO reading_states SELECT book_id,favorite,status,rating,position,fraction,updated_at FROM scoped_states;
		DROP TABLE scoped_states;
		CREATE INDEX reading_status ON reading_states(status);
		CREATE INDEX reading_favorite ON reading_states(favorite,book_id);
	`)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	owner, err := store.Get(ctx, id)
	if err != nil || owner.State.Status != "reading" {
		t.Fatalf("состояние существующей книги: %+v, %v", owner.State, err)
	}
	guest := WithProfile(ctx, NewID())
	planned := "planned"
	member, err := store.PatchState(guest, id, StatePatch{Status: &planned})
	if err != nil || member.State.Status != "planned" {
		t.Fatalf("состояние той же книги в отдельном профиле: %+v, %v", member.State, err)
	}
	owner, err = store.Get(ctx, id)
	if err != nil || owner.State.Status != "reading" {
		t.Fatalf("состояние владельца изменилось: %+v, %v", owner.State, err)
	}
	notes, err := store.Annotations(ctx, id, "", "")
	if err != nil || len(notes) != 1 || notes[0].Text != "Старая заметка" {
		t.Fatalf("заметка после миграции: %+v, %v", notes, err)
	}
	shelves, err := store.Collections(ctx)
	if err != nil || len(shelves) != 1 || shelves[0].ID != shelf.ID || shelves[0].Count != 1 {
		t.Fatalf("полка после миграции: %+v, %v", shelves, err)
	}
}
