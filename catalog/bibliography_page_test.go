package catalog

import (
	"path/filepath"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestBibliographyPagesKeepScopedTotalsAndReadingFilters(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	db, err := Open(ctx, filepath.Join(root, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	entry := func(src, key, name string) source.Entry {
		return source.Entry{SourceID: src, Key: key, Format: "fb2", Availability: "present",
			Location: source.Locator{Path: filepath.Join(root, key+".fb2")},
			Metadata: book.Metadata{Title: key, Authors: []string{name}, Genres: []string{name}, Series: name}}
	}
	if err := db.UpsertBatch(ctx, []source.Entry{
		entry("public", "book1", "beta"), entry("public", "book2", "alpha"), entry("public", "book3", "alpha"),
		entry("excluded", "book4", "hidden"),
	}, 1); err != nil {
		t.Fatal(err)
	}
	ctx = WithLocalSourceScope(ctx, []source.Definition{{ID: "public", Kind: "files", Path: root}})
	favorite := true
	if _, err := db.PatchState(ctx, ID("public", "book1"), StatePatch{Favorite: &favorite}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		offset int
		fav    *bool
		total  int64
		name   string
		count  int64
	}{
		{0, nil, 2, "alpha", 2}, {1, nil, 2, "beta", 1}, {2, nil, 2, "", 0},
		{0, &favorite, 1, "beta", 1}, {1, &favorite, 1, "", 0},
	} {
		q := Query{LocalOriginals: true, Limit: 1, Offset: tc.offset, Favorite: tc.fav}
		authors, err := db.Authors(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		series, err := db.Series(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		genres, err := db.Genres(ctx, q, nil)
		if err != nil {
			t.Fatal(err)
		}
		if authors.Total != tc.total || genres.Total != tc.total || series.Total != tc.total {
			t.Fatalf("итоги для %+v: %d, %d, %d", tc, authors.Total, genres.Total, series.Total)
		}
		if tc.name == "" {
			if len(authors.Items)+len(series.Items)+len(genres.Items) != 0 {
				t.Fatal("ожидалась пустая страница")
			}
			continue
		}
		if len(authors.Items) != 1 || len(series.Items) != 1 || len(genres.Items) != 1 ||
			authors.Items[0].Name != tc.name || genres.Items[0].Value != tc.name || series.Items[0].Name != tc.name ||
			authors.Items[0].Count != tc.count || genres.Items[0].Count != tc.count || series.Items[0].Count != tc.count {
			t.Fatalf("страница для %+v: %+v, %+v, %+v", tc, authors, genres, series)
		}
	}
}
