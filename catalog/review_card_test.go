package catalog

import (
	"path/filepath"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestReviewCardMigrationAndBackup(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "catalog.sqlite")
	open := func(path string) *Store {
		t.Helper()
		store, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		return store
	}
	store := open(path)
	entry := source.Entry{SourceID: "foreign-language", Key: "atlas", Format: "epub", Metadata: book.Metadata{Title: "Атлас"}}
	if err := store.UpsertBatch(ctx, []source.Entry{entry}, 1); err != nil {
		t.Fatal(err)
	}
	note, err := store.AddAnnotation(ctx, ID(entry.SourceID, entry.Key), Annotation{
		Kind: "note", Title: "Маяк", Text: "Вид с моря", Tags: []string{"курс истории"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, "ALTER TABLE annotations DROP COLUMN review"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	legacy, err := OpenSnapshotSource(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	old, _, err := legacy.PersonalSnapshot(ctx, "", 1<<20)
	_ = legacy.Close()
	if err != nil || len(old.Annotations) != 1 || old.Annotations[0].Review != nil {
		t.Fatalf("старый снимок: %+v, %v", old.Annotations, err)
	}
	store = open(path)
	note.Review = &book.ReviewCard{Question: "Где маяк?", Answer: "На берегу", DueAt: 1790000000000, Step: 2}
	if note, err = store.UpdateAnnotation(ctx, note.ID, note); err != nil {
		t.Fatal(err)
	}
	backup, _, err := store.PersonalSnapshot(ctx, "", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	restored := open(filepath.Join(t.TempDir(), "restored.sqlite"))
	if err := restored.RestorePersonalData(ctx, backup); err != nil {
		t.Fatal(err)
	}
	old.Annotations[0].UpdatedAt = note.UpdatedAt + 1
	if err := restored.MergePersonalData(ctx, old, ""); err != nil {
		t.Fatal(err)
	}
	got, err := restored.GetAnnotation(ctx, note.ID)
	if err != nil || got.Review == nil || *got.Review != *note.Review || got.Text != note.Text || got.Tags[0] != "курс истории" || got.UpdatedAt <= note.UpdatedAt {
		t.Fatalf("снимок потерял карточку или заметку: %+v, %v", got, err)
	}
	other, err := restored.ReviewCards(WithProfile(ctx, "other"), "", "", "", "", "")
	if err != nil || len(other) != 0 {
		t.Fatalf("снимок вернул чужую карточку: %+v, %v", other, err)
	}
}
