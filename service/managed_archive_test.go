package service

import (
	"archive/zip"
	"crypto/rand"
	"encoding/json"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/source"
)

func TestManagedZIPRotationAndRecovery(t *testing.T) {
	dir := t.TempDir()
	publication := make([]byte, 4000)
	if _, err := rand.Read(publication); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(dir, "publication.txt")
	if err := os.WriteFile(input, publication, 0600); err != nil {
		t.Fatal(err)
	}
	const limit = 7000
	first, temp, err := prepareManagedZIP(t.Context(), dir, input, "Автор/Первая.txt", int64(len(publication)), limit, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(temp, first); err != nil {
		t.Fatal(err)
	}
	secondMember := "Автор/Вторая.txt"
	second, temp, err := prepareManagedZIP(t.Context(), dir, input, secondMember, int64(len(publication)), limit, 10)
	if err != nil || first == second {
		t.Fatalf("ZIP должен смениться при достижении предела: %q %q %v", first, second, err)
	}
	if err := os.Rename(temp, second); err != nil {
		t.Fatal(err)
	}
	for _, filename := range []string{first, second} {
		stat, err := os.Stat(filename)
		if err != nil || stat.Size() >= limit {
			t.Fatalf("неверный размер готового ZIP: %v %v", stat, err)
		}
		volume, err := zip.OpenReader(filename)
		if err != nil || len(volume.File) != 1 {
			t.Fatalf("некорректный набор книг в ZIP: %v %v", volume, err)
		}
		_ = volume.Close()
	}
	name := filepath.Base(second)
	entry := source.Entry{Key: managedZIPKey(name, secondMember), SourceID: managedSourceID,
		Location: source.Locator{Archive: name, Member: secondMember}, Format: "txt", Size: int64(len(publication)),
		Metadata: book.Metadata{Title: "Вторая"}, Availability: "present", CRC32: crc32.ChecksumIEEE(publication)}
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(dir, managedJournal)
	if err := os.WriteFile(journal, data, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := catalog.Open(t.Context(), filepath.Join(dir, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for range 2 {
		if err := recoverManagedImport(t.Context(), db, dir); err != nil {
			t.Fatal(err)
		}
	}
	value, err := db.Get(t.Context(), catalog.ID(entry.SourceID, entry.Key))
	if err != nil || value.Location.Archive != second || value.Location.Member != secondMember || value.Metadata.Title != "Вторая" {
		t.Fatalf("прерванная регистрация книги не восстановилась: %+v %v", value, err)
	}
}
