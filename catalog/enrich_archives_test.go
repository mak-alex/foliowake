package catalog

import (
	"fmt"
	"libreshelf/book"
	"libreshelf/source"
	"path/filepath"
	"slices"
	"testing"
)

func TestUnenrichedArchivesUsesDistinctZIPsWithoutChangingTheSample(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	type candidate struct {
		archive string
		member  int
		failed  bool
	}
	entries := []source.Entry{}
	byID := map[string]candidate{}
	add := func(archive string, member int, availability string, deleted bool) string {
		key := fmt.Sprintf("key-%d", len(entries))
		entries = append(entries, source.Entry{SourceID: "local", Key: key, Format: "fb2", Availability: availability,
			IndexDeleted: deleted, Location: source.Locator{Archive: archive, Member: fmt.Sprintf("%d.fb2", member)}, Metadata: book.Metadata{Title: key}})
		id := ID("local", key)
		byID[id] = candidate{archive: archive, member: member}
		return id
	}
	for _, member := range []int{101, 100, 2, 10, 200, 300, 400, 500, 600, 700, 800} {
		add("A.zip", member, "present", false)
	}
	for _, member := range []int{99, 3} {
		add("B.zip", member, "present", false)
	}
	for _, member := range []int{200, 3, 21} {
		add("C.zip", member, "unknown", false)
	}
	lastBasic := add("E.zip", 1, "present", false)
	failed := add("A.zip", 1, "present", false)
	byID[failed] = candidate{archive: "A.zip", member: 1, failed: true}
	excluded := []string{
		add("A.zip", 0, "missing", false),
		add("A.zip", 0, "present", true),
		add("B.zip", 0, "remote", false),
		add("", 0, "present", false),
		add("D.zip", 0, "present", false),
	}
	entries[len(entries)-1].Location.URL = "https://example.invalid/book.fb2"
	if err := store.UpsertBatch(ctx, entries, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkMetadataFailed(ctx, failed); err != nil {
		t.Fatal(err)
	}

	var baseline []string
	for workers := 1; workers <= 3; workers++ {
		lanes, err := store.UnenrichedArchives(ctx, "local", 9, workers)
		if err != nil || len(lanes) != workers {
			t.Fatalf("число полос из %d доступных: %v, %v", workers, lanes, err)
		}
		var selected []string
		archiveOwners := map[string]int{}
		members := map[string][]int{}
		for laneID, lane := range lanes {
			for _, id := range lane {
				c := byID[id]
				if owner, ok := archiveOwners[c.archive]; ok && owner != laneID {
					t.Fatalf("архив %s распределён по нескольким полосам", c.archive)
				}
				if c.failed || slices.Contains(excluded, id) || slices.Contains(selected, id) {
					t.Fatalf("в порцию попала недопустимая или повторная запись %s", id)
				}
				archiveOwners[c.archive] = laneID
				members[c.archive] = append(members[c.archive], c.member)
				selected = append(selected, id)
			}
		}
		if len(selected) != 9 || len(members) != 3 || !slices.Equal(members["A.zip"], []int{2, 10, 100, 101}) ||
			!slices.Equal(members["B.zip"], []int{3, 99}) || !slices.Equal(members["C.zip"], []int{3, 21, 200}) {
			t.Fatalf("не выдержаны квоты и порядок членов: %v", members)
		}
		slices.Sort(selected)
		if workers == 1 {
			baseline = selected
		} else if !slices.Equal(baseline, selected) {
			t.Fatalf("число исполнителей изменило состав выборки")
		}
	}
	lanes, err := store.UnenrichedArchives(ctx, "local", 17, 1)
	if err != nil || len(lanes) != 1 || len(lanes[0]) != 17 || lanes[0][16] != lastBasic || slices.Contains(lanes[0], failed) {
		t.Fatalf("при заполнении порции новый архив пропущен ради повтора: %v, %v", lanes, err)
	}
	lanes, err = store.UnenrichedArchives(ctx, "local", 30, 1)
	if err != nil || len(lanes) != 1 || len(lanes[0]) != 18 || lanes[0][17] != failed {
		t.Fatalf("повторные попытки должны идти после новых записей: %v, %v", lanes, err)
	}
	lanes, err = store.UnenrichedArchives(ctx, "nonexistent", 9, 3)
	if err != nil || len(lanes) != 0 {
		t.Fatalf("пустой источник сформировал порцию: %v, %v", lanes, err)
	}
}
