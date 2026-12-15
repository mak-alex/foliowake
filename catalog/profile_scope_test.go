package catalog

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestFacetsCountOnlyBooksVisibleToTheProfile(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	member, other := WithProfile(ctx, NewID()), WithProfile(ctx, NewID())
	public := []source.Entry{
		{SourceID: "public", Key: "one", Format: "fb2", Metadata: book.Metadata{Title: "Первая книга", Language: "ru", Genres: []string{"shared"}}},
		{SourceID: "public", Key: "two", Format: "epub", IndexDeleted: true, Metadata: book.Metadata{Title: "Second book", Language: "en", Genres: []string{"shared"}}},
	}
	private := []source.Entry{
		{SourceID: "member", Key: "one", Format: "fb2", Metadata: book.Metadata{Title: "Книга профиля", Language: "ru", Genres: []string{"own"}}},
	}
	if err := store.UpsertBatch(ctx, public, 1); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertBatch(member, private, 1); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertBatch(other, []source.Entry{
		{SourceID: "other", Key: "one", Format: "mobi", Metadata: book.Metadata{Title: "Басқа кітап", Language: "kk", Genres: []string{"hidden"}}},
	}, 1); err != nil {
		t.Fatal(err)
	}
	status := "reading"
	if _, err := store.PatchState(member, ID(public[0].SourceID, public[0].Key), StatePatch{Status: &status}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Facets(member)
	want := Facets{
		Total: 3, Languages: []Facet{{"ru", "ru", 2}, {"en", "en", 1}},
		Formats:  []Facet{{"fb2", "fb2", 2}, {"epub", "epub", 1}},
		Sources:  []Facet{{"member", "member", 1}, {"public", "public", 2}},
		Genres:   []Facet{{"shared", "shared", 2}, {"own", "own", 1}},
		Statuses: []Facet{{"reading", "reading", 1}, {"unread", "unread", 2}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("неверные фильтры профиля: %+v, ошибка: %v", got, err)
	}
	owner, err := store.Facets(ctx)
	if err != nil || owner.Total != 2 || !reflect.DeepEqual(owner.Sources, []Facet{{"public", "public", 2}}) {
		t.Fatalf("неверные фильтры владельца: %+v, ошибка: %v", owner, err)
	}
}

func TestProfileGenreFacetsExcludePrivateAndHiddenBooksBeforeLimit(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	member, other := WithProfile(ctx, NewID()), WithProfile(ctx, NewID())
	tied := make([]string, 1001)
	for i := range tied {
		tied[i] = fmt.Sprintf("tie-%04d", i)
	}
	for _, entry := range []struct {
		ctx    context.Context
		key    string
		genres []string
	}{
		{ctx, "visible", append([]string{"common"}, tied...)},
		{ctx, "hidden", []string{"common", "a-hidden"}},
		{member, "own", []string{"common", "a-own"}},
		{other, "other", []string{"common", "a-other"}},
	} {
		if err := store.UpsertBatch(entry.ctx, []source.Entry{{
			SourceID: "library", Key: entry.key, Format: "fb2",
			Metadata: book.Metadata{Title: entry.key, Genres: entry.genres},
		}}, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SetCopyHidden(member, ID("library", "hidden"), true); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		ctx  context.Context
		top  []Facet
	}{
		{"owner", ctx, []Facet{{"common", "common", 2}, {"a-hidden", "a-hidden", 1}}},
		{"member", member, []Facet{{"common", "common", 2}, {"a-own", "a-own", 1}}},
		{"other", other, []Facet{{"common", "common", 3}, {"a-hidden", "a-hidden", 1}, {"a-other", "a-other", 1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			facets, err := store.Facets(tc.ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(facets.Genres) != 1000 || !reflect.DeepEqual(facets.Genres[:len(tc.top)], tc.top) {
				t.Fatalf("первые жанры или лимит неверны: %+v", facets.Genres[:min(len(facets.Genres), 3)])
			}
			for i, facet := range facets.Genres[len(tc.top):] {
				if want := (Facet{tied[i], tied[i], 1}); facet != want {
					t.Fatalf("жанр на позиции %d: %+v, ожидался %+v", i+len(tc.top), facet, want)
				}
			}
		})
	}
}

func TestProfileScopeMigratesExistingOwnerData(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "catalog.sqlite")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	entry := source.Entry{SourceID: "library", Key: "book", Format: "txt", Location: source.Locator{Path: filepath.Join(filepath.Dir(path), "book.txt")}, Metadata: book.Metadata{Title: "Книга владельца"}}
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
		DROP INDEX books_facet_values;
		DROP INDEX annotations_account;
		DROP TRIGGER inpx_export_books_insert;
		DROP TRIGGER inpx_export_books_update;
		DROP TRIGGER inpx_export_books_delete;
		DROP TABLE inpx_export_revisions;
		DROP TABLE inpx_export_folder_revisions;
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
	checkINPXRevisions(t, ctx, store, entry.SourceID, INPXRevisions{})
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
