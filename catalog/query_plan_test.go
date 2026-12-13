package catalog

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestCatalogCountAvoidsReadingBookRecords(t *testing.T) {
	ctx := WithProfile(t.Context(), "device")
	store, err := Open(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, q := range []Query{{}, {Languages: []string{"ru", "en"}}} {
		where, args, err := scopedWhere(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var id, parent, unused int
		var detail string
		if err := store.db.QueryRowContext(ctx, `EXPLAIN QUERY PLAN SELECT count(*) FROM books b`+where, args...).Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(detail, "COVERING INDEX books_visible_count") {
			t.Fatalf("подсчёт для языков %v обращается к строкам книг: %s", q.Languages, detail)
		}
	}
}

func TestFolderScopeReadsIndexedSubtree(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	store, err := Open(ctx, filepath.Join(root, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx, err = WithLocalFolderScope(ctx, source.Definition{ID: "books", Kind: "files", Path: root}, "Подборки/Комиксы")
	if err != nil {
		t.Fatal(err)
	}
	where, args, err := scopedWhere(ctx, Query{SourceID: "books"})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := store.db.QueryContext(ctx, `EXPLAIN QUERY PLAN SELECT count(*) FROM books b`+where, args...)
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
	if strings.Count(strings.Join(plan, "\n"), "source_id=? AND source_key>? AND source_key<?") != 2 {
		t.Fatalf("подсчёт подпапки не использует оба индексных диапазона: %v", plan)
	}
}

func TestBookFacetCountsUseCoveringIndexWithoutSorting(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	query, args := restrictHiddenCopies(WithProfile(ctx, "device"), strings.TrimSuffix(bookFacetCountsSQL, bookFacetCountsGroup), []any{"device"}, false)
	rows, err := store.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query+bookFacetCountsGroup, args...)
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
	if len(plan) == 0 || !strings.Contains(plan[0], "COVERING INDEX books_facet_values") || strings.Contains(strings.Join(plan, "\n"), "TEMP B-TREE") {
		t.Fatalf("фильтры читают строки каталога или сортируют их: %v", plan)
	}
}

func TestScopedFacetsChooseBookAccessBySourceCoverage(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	store, err := Open(ctx, filepath.Join(root, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	wide := source.Definition{ID: "wide", Kind: "files", Path: filepath.Join(root, "Books")}
	narrow := source.Definition{ID: "narrow", Kind: "files", Path: filepath.Join(root, "Comics")}
	entry := func(def source.Definition, key, genre string, locator source.Locator, deleted bool) source.Entry {
		return source.Entry{SourceID: def.ID, Key: key, Format: "fb2", Metadata: book.Metadata{
			Title: key, Language: "ru", Genres: []string{genre},
		}, Location: locator, IndexDeleted: deleted}
	}
	public := []source.Entry{
		entry(wide, "loose", "books", source.Locator{Path: filepath.Join(wide.Path, "loose.fb2")}, false),
		entry(wide, "archive", "books", source.Locator{Archive: filepath.Join(wide.Path, "pack.zip"), Member: "book.fb2"}, false),
		entry(wide, "stale", "excluded", source.Locator{Path: filepath.Join(wide.Path+"-old", "old.fb2")}, false),
		entry(wide, "remote", "excluded", source.Locator{URL: "https://example.invalid/remote.fb2"}, false),
		entry(wide, "deleted", "excluded", source.Locator{Path: filepath.Join(wide.Path, "deleted.fb2")}, true),
		entry(narrow, "comic", "comics", source.Locator{Path: filepath.Join(narrow.Path, "comic.fb2")}, false),
	}
	if err := store.UpsertBatch(ctx, public, 1); err != nil {
		t.Fatal(err)
	}
	private := entry(wide, "private", "excluded", source.Locator{Path: filepath.Join(wide.Path, "private.fb2")}, false)
	if err := store.UpsertBatch(WithProfile(ctx, "other-device"), []source.Entry{private}, 1); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		def    source.Definition
		cursor string
		genre  Facet
	}{
		{wide, "NOT INDEXED", Facet{"books", "books", 2}},
		{narrow, "INDEXED BY books_archive", Facet{"comics", "comics", 1}},
	} {
		t.Run(tt.def.ID, func(t *testing.T) {
			guest := WithLocalSourceScope(t.Context(), []source.Definition{tt.def})
			from, err := store.facetBookSource(guest)
			if err != nil || from != "FROM books b "+tt.cursor {
				t.Fatalf("неверный план обхода: %q, %v", from, err)
			}
			facets, err := store.Facets(guest)
			if err != nil || facets.Total != tt.genre.Count || !reflect.DeepEqual(facets.Genres, []Facet{tt.genre}) ||
				!reflect.DeepEqual(facets.Sources, []Facet{{tt.def.ID, tt.def.ID, tt.genre.Count}}) {
				t.Fatalf("неверная область фасетов источника: %+v, %v", facets, err)
			}
		})
	}
}
