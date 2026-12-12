package service

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/source"
)

func TestPortableProfileMovesBooksAndReadingState(t *testing.T) {
	base := t.TempDir()
	before, after := filepath.Join(base, "ssd-before"), filepath.Join(base, "ssd-after")
	archive := filepath.Join(before, "Books", "shelf.zip")
	if err := os.MkdirAll(filepath.Dir(archive), 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, err := z.Create("stored.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("Содержимое книги из переносимого архива")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(before, "LibreShelf")
	app, err := New(t.Context(), Options{DataDir: profile})
	if err != nil {
		t.Fatal(err)
	}
	def := source.Definition{ID: "profile-test", Kind: "files", Name: "Архив", Path: archive, Enabled: true}
	if _, err := app.SaveSource(def); err != nil {
		t.Fatal(err)
	}
	entry := source.Entry{SourceID: def.ID, Key: "stored", Format: "txt", Metadata: book.Metadata{Title: "Переносимая книга"}, Availability: "present", Location: source.Locator{Archive: archive, Member: "stored.txt"}}
	if err := app.Catalog.UpsertBatch(t.Context(), []source.Entry{entry}, 1); err != nil {
		t.Fatal(err)
	}
	id := catalog.ID(def.ID, entry.Key)
	favorite := true
	if _, err := app.Catalog.PatchState(t.Context(), id, catalog.StatePatch{Favorite: &favorite}); err != nil {
		t.Fatal(err)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	marker, err := json.Marshal(portableOrigin{DataDir: profile, VolumeRoot: before})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, portableMarker), marker, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(before, after); err != nil {
		t.Fatal(err)
	}
	moved, err := New(t.Context(), Options{DataDir: filepath.Join(after, "LibreShelf")})
	if err != nil {
		t.Fatal(err)
	}
	defer moved.Close()
	stored, err := moved.FindSource(def.ID)
	if err != nil || stored.Path != filepath.Join(after, "Books", "shelf.zip") {
		t.Fatalf("путь источника после переноса: %q, %v", stored.Path, err)
	}
	record, err := moved.Catalog.Get(t.Context(), id)
	if err != nil || !record.State.Favorite || record.Location.Archive != stored.Path {
		t.Fatalf("запись и состояние после переноса: %+v, %v", record.Location, err)
	}
	if _, err := moved.OpenBook(t.Context(), id); err != nil {
		t.Fatal(err)
	}
}
