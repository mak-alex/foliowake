package catalog

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"libreshelf/source"
	"libreshelf/source/files"
)

func TestEnumerateFolderINPXUsesIndexedSubtree(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	store, err := Open(ctx, filepath.Join(root, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const sourceID, folder = "library", "Мои книги/Издания"
	loose := func(name, format string) source.Entry {
		return source.Entry{SourceID: sourceID, Key: "file:" + name, Format: format, Size: 10,
			Location: source.Locator{Path: filepath.Join(root, filepath.FromSlash(name))}}
	}
	archived := func(member, format string) source.Entry {
		archive := folder + "/Том 1/archive.zip"
		return source.Entry{SourceID: sourceID, Key: files.ZIPMemberKey(archive, member), Format: format, Size: 20,
			Location: source.Locator{Archive: filepath.Join(root, filepath.FromSlash(archive)), Member: member}}
	}
	regular, comic := loose(folder+"/part.txt", "txt"), loose(folder+"/Том 1/part.cbz", "cbz")
	archiveBook, archiveComic := archived("part.fb2", "fb2"), archived("subdir/part.cbr", "cbr")
	archiveBook.LibraryID = "external-id"
	foreign := loose(folder+"/foreign.txt", "txt")
	foreign.SourceID = "another"
	deleted := loose(folder+"/hidden.txt", "txt")
	deleted.IndexDeleted = true
	if err := store.UpsertBatch(ctx, []source.Entry{
		archiveBook, archiveComic, regular, comic, foreign, deleted,
		loose(folder+" Extra/neighbor.txt", "txt"), loose("Мои книги/parent.txt", "txt"),
	}, 1); err != nil {
		t.Fatal(err)
	}
	member := WithProfile(ctx, NewID())
	private := loose(folder+"/z-private.txt", "txt")
	if err := store.UpsertBatch(member, []source.Entry{private}, 1); err != nil {
		t.Fatal(err)
	}

	check := func(profile context.Context, comics bool, want ...source.Entry) {
		t.Helper()
		var got []source.Entry
		err := store.EnumerateFolderINPX(profile, sourceID, folder, comics, func(entry source.Entry) error {
			got = append(got, entry)
			return nil
		})
		if err != nil || len(got) != len(want) {
			t.Fatalf("выборка подпапки: %+v, ошибка %v", got, err)
		}
		for i, entry := range want {
			id := entry.LibraryID
			if id == "" {
				id = ID(entry.SourceID, entry.Key)
			}
			if got[i].Location != entry.Location || got[i].LibraryID != id || got[i].Format != entry.Format {
				t.Errorf("строка %d: %+v, ожидались %s, %q, %+v", i, got[i], entry.Format, id, entry.Location)
			}
		}
	}
	check(ctx, false, regular, archiveBook)
	check(ctx, true, comic, archiveComic)
	check(member, false, regular, private, archiveBook)
	if err := store.EnumerateFolderINPX(ctx, sourceID, folder+"/../outside", false, nil); !errors.Is(err, source.ErrINPXFolders) {
		t.Fatalf("путь за пределами источника: %v", err)
	}

	query, args := inpxExportQuery(ProfileID(ctx), sourceID, folder, false, bookVisibility)
	rows, err := store.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	var ranges int
	for _, detail := range plan {
		if strings.Contains(detail, "SEARCH") && strings.Contains(detail, "source_id=? AND source_key>? AND source_key<?") {
			ranges++
		}
	}
	if ranges != 2 || slices.ContainsFunc(plan, func(detail string) bool { return strings.HasPrefix(detail, "SCAN books") }) {
		t.Fatalf("поиск подпапки должен читать два диапазона ключей: %v", plan)
	}
}
