package catalog

import (
	"path/filepath"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestVerifiedArchiveVersionSurvivesUnavailability(t *testing.T) {
	for _, tc := range []struct {
		name, unavailable, next, metadataState string
		legacy                                 bool
		wantText                               int64
	}{
		{name: "unchanged after disconnect", unavailable: "missing", next: ":initial", metadataState: "enriched", wantText: 1},
		{name: "changed after disconnect", unavailable: "missing", next: ":changed", metadataState: "basic"},
		{name: "unchanged after failed inspection", unavailable: "error", next: ":initial", metadataState: "enriched", wantText: 1},
		{name: "first valid version after legacy missing", unavailable: "missing", next: ":initial", metadataState: "basic", legacy: true},
		{name: "first valid version after legacy error", unavailable: "error", next: ":initial", metadataState: "basic", legacy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, root := t.Context(), t.TempDir()
			store, err := Open(ctx, filepath.Join(root, "catalog.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			const sourceID, key, member = "shelf", "123", "123.fb2"
			archive := filepath.Join(root, "archive.zip")
			metadata := book.Metadata{Title: "Книга"}
			entry := source.Entry{SourceID: sourceID, Key: key, Location: source.Locator{Archive: archive, Member: member}, Format: "fb2", Metadata: metadata, Availability: "present"}
			if err := store.UpsertBatch(ctx, []source.Entry{entry}, 1); err != nil {
				t.Fatal(err)
			}
			id := ID(sourceID, key)
			if err := store.SetMetadata(ctx, id, metadata, false); err != nil {
				t.Fatal(err)
			}
			members := map[string]bool{member: true}
			check := func(state, version string) {
				t.Helper()
				if err := store.CheckArchiveVersion(ctx, sourceID, archive, state, members, version); err != nil {
					t.Fatal(err)
				}
			}
			text := func(want int64) {
				t.Helper()
				hits, err := store.SearchText(ctx, "полярник", TextScope{}, []string{"fb2"}, 10, 0)
				if err != nil || hits.Total != want {
					t.Fatalf("полнотекстовый индекс: %d результатов вместо %d, %v", hits.Total, want, err)
				}
			}
			if tc.legacy {
				if _, err := store.db.ExecContext(ctx, `INSERT INTO text_archive_versions(source_id,path,version) VALUES(?,?,?)`, sourceID, archive, tc.unavailable+":unverified"); err != nil {
					t.Fatal(err)
				}
			} else {
				check("", ":initial")
				targets, err := store.TextTargets(ctx, TextScope{}, []string{id}, []string{"fb2"}, 1)
				if err != nil || len(targets) != 1 {
					t.Fatalf("не найдена книга для индекса: %+v %v", targets, err)
				}
				saved, err := store.SaveTextIndex(ctx, targets[0], "fixture", []TextPart{{Body: "полярник"}})
				if err != nil || !saved {
					t.Fatalf("не сохранён текст книги: %v", err)
				}
				text(1)
			}
			check(tc.unavailable, tc.unavailable+":unverified")
			text(0)
			check("", tc.next)
			item, err := store.Get(ctx, id)
			if err != nil || item.Availability != "present" || item.MetadataState != tc.metadataState || item.Metadata.Title != metadata.Title {
				t.Fatalf("состояние после подключения: %+v %v", item, err)
			}
			text(tc.wantText)
			if tc.legacy {
				if err := store.SetMetadata(ctx, id, metadata, false); err != nil {
					t.Fatal(err)
				}
				check(tc.unavailable, tc.unavailable+":unverified")
				check("", tc.next)
				item, err := store.Get(ctx, id)
				if err != nil || item.MetadataState != "enriched" {
					t.Fatalf("устаревшая отметка вызвала повторное чтение: %+v %v", item, err)
				}
			}
		})
	}
}
