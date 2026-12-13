package catalog

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestUnenrichedFolderPagesLocalBookKeys(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	base := t.TempDir()
	const sourceID, folder = "library", "Подборка"
	root := filepath.Join(base, folder)
	var entries []source.Entry
	var want []string
	for _, format := range []string{"loose", "zip"} {
		for i := range 68 {
			name := fmt.Sprintf("book-%03d.fb2", i)
			locator := source.Locator{Path: filepath.Join(root, name)}
			key := "file:" + folder + "/" + name
			if format == "zip" {
				locator = source.Locator{Archive: filepath.Join(root, "bundle.zip"), Member: name}
				key = "zip:" + folder + "/bundle.zip\x00" + name
			}
			entries = append(entries, source.Entry{SourceID: sourceID, Key: key, Location: locator, Format: "fb2", Metadata: book.Metadata{Title: name}, Availability: "present"})
			want = append(want, ID(sourceID, key))
		}
	}
	entries = append(entries,
		source.Entry{SourceID: sourceID, Key: "file:" + folder + "/missing.fb2", Location: source.Locator{Path: filepath.Join(root, "missing.fb2")}, Format: "fb2", Metadata: book.Metadata{Title: "Недоступная книга"}, Availability: "missing"},
		source.Entry{SourceID: sourceID, Key: "file:" + folder + "/stale.fb2", Location: source.Locator{Path: filepath.Join(base, "Предыдущий источник", folder, "stale.fb2")}, Format: "fb2", Metadata: book.Metadata{Title: "Старый путь"}},
		source.Entry{SourceID: sourceID, Key: "file:" + folder + " 2/another.fb2", Location: source.Locator{Path: filepath.Join(base, folder+" 2", "another.fb2")}, Format: "fb2", Metadata: book.Metadata{Title: "Другая папка"}},
	)
	if err := store.UpsertBatch(ctx, entries, 1); err != nil {
		t.Fatal(err)
	}
	indexed, needsMetadata, err := store.FolderEnrichmentCounts(ctx, sourceID, folder, root)
	if err != nil || indexed != 137 || needsMetadata != int64(len(want)) {
		t.Fatalf("в папке учтено %d книг, к извлечению %d: %v", indexed, needsMetadata, err)
	}
	var after string
	for _, n := range []int{128, 8, 0} {
		ids, cursor, err := store.UnenrichedFolderPage(ctx, sourceID, folder, root, after)
		if err != nil || len(ids) != n || !slices.Equal(ids, want[:n]) {
			t.Fatalf("порция после %q: получено %d из %d ожидаемых записей в нужном порядке, %v", after, len(ids), n, err)
		}
		want, after = want[n:], cursor
	}
}
