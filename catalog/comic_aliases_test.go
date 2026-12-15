package catalog

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestComicAliasesScopeSearchAndDirectory(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const series, variant, literal = "Тихий порт", "Sky Harbor", "North Vol 2"
	rules := map[string][]book.ComicSeriesAlias{"comics": {{Variant: variant, Series: series}, {Variant: literal, Series: series}}}
	store.SetComicSeriesAliasRules(func() map[string][]book.ComicSeriesAlias { return rules })
	entries := []source.Entry{
		{Key: "a", SourceID: "comics", Format: "cbz", Metadata: book.Metadata{Title: "Атлас", Series: series, SeriesVolume: "2", SeriesNumber: "002"}},
		{Key: "b", SourceID: "comics", Format: "cbr", Metadata: book.Metadata{Title: "Буй", Series: series, SeriesVolume: "3", SeriesNumber: "2"}},
		{Key: "c", SourceID: "comics", Format: "cbr", Metadata: book.Metadata{Title: "Ветер Sky Harbor", Series: series, SeriesVolume: "2", SeriesNumber: "2A"}},
		{Key: "d", SourceID: "comics", Format: "fb2", Metadata: book.Metadata{Title: "Гид Sky Harbor"}},
		{Key: "e", SourceID: "comics", Format: "fb2", Metadata: book.Metadata{Title: "Далёкая книга", Series: series, SeriesIndex: 2}},
		{Key: "f", SourceID: "other", Format: "cbz", Metadata: book.Metadata{Title: "Ещё один атлас", Series: series, SeriesVolume: "2", SeriesNumber: "2"}},
		{Key: "g", SourceID: "comics", Format: "cbz", Metadata: book.Metadata{Title: "Другая серия", Series: "Тихий+порт", SeriesVolume: "4", SeriesNumber: "2"}},
	}
	if err := store.UpsertBatch(ctx, entries, 1); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		query  Query
		total  int64
		titles []string
	}{
		{"нормализованный вариант и FTS без дубля", Query{Q: "SKY — HARBOR"}, 4, []string{"Атлас", "Буй", "Ветер Sky Harbor", "Гид Sky Harbor"}},
		{"вторая страница", Query{Q: variant, Limit: 2, Offset: 2}, 4, []string{"Ветер Sky Harbor", "Гид Sky Harbor"}},
		{"точный номер в томе", Query{Q: "Sky Harbor Vol 02 #2"}, 1, []string{"Атлас"}},
		{"номер с буквальным вариантом названия", Query{Q: literal + " #2"}, 2, []string{"Атлас", "Буй"}},
		{"буквальный вариант с отдельно указанным томом", Query{Q: literal + " Vol 3 #2"}, 1, []string{"Буй"}},
		{"номер в двух томах", Query{Q: "Sky Harbor №002"}, 2, []string{"Атлас", "Буй"}},
		{"основное название вне связи", Query{Q: series + " Vol 2 #2"}, 2, []string{"Атлас", "Ещё один атлас"}},
		{"другой источник", Query{Q: variant, SourceID: "other"}, 0, nil},
		{"книжный формат", Query{Q: variant, Formats: []string{"fb2"}}, 1, []string{"Гид Sky Harbor"}},
		{"совпадение по части варианта", Query{Q: "Sky"}, 2, []string{"Ветер Sky Harbor", "Гид Sky Harbor"}},
		{"обычный поиск", Query{Q: "далёкая"}, 1, []string{"Далёкая книга"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.query.Sort = "title"
			page, err := store.Search(ctx, test.query)
			if err != nil {
				t.Fatal(err)
			}
			items, err := store.SearchItems(ctx, test.query)
			if err != nil {
				t.Fatal(err)
			}
			titles := func(records []Record) []string {
				var result []string
				for _, record := range records {
					result = append(result, record.Metadata.Title)
				}
				return result
			}
			if page.Total != test.total || !slices.Equal(titles(page.Items), test.titles) || !slices.Equal(titles(items), test.titles) {
				t.Fatalf("найдено %q и %q (%d), ожидалось %q (%d)", titles(page.Items), titles(items), page.Total, test.titles, test.total)
			}
		})
	}

	directory, err := store.Series(ctx, Query{Q: "SKY — HARBOR"})
	if err != nil || directory.Total != 2 || len(directory.Items) != 2 {
		t.Fatalf("серии по варианту названия: %+v, %v", directory, err)
	}
	for i, expected := range []struct {
		volume string
		count  int64
	}{{"2", 2}, {"3", 1}} {
		item := directory.Items[i]
		if item.Name != series || item.Volume != expected.volume || item.Count != expected.count || item.Group == booksSeriesGroup {
			t.Fatalf("неверная группа серии: %+v", item)
		}
	}
	for _, entry := range []source.Entry{entries[0], entries[4], entries[5], entries[6]} {
		record, err := store.Get(ctx, ID(entry.SourceID, entry.Key))
		var expected []string
		if entry.Key == "a" {
			expected = []string{variant, literal}
		}
		if err != nil || !slices.Equal(record.SeriesAliases, expected) || record.Metadata.Series != entry.Metadata.Series {
			t.Fatalf("псевдонимы изменили карточку %+v: %+v, %v", entry, record, err)
		}
	}
}

func TestComicAliasSearchSeeksExpressionIndex(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rules := map[string][]book.ComicSeriesAlias{"comics": {{Variant: "Sky Harbor", Series: "Тихий порт"}}}
	aliases := confirmedComicMatches(rules, "sky harbor", false)
	for _, tc := range []struct {
		query   string
		literal bool
	}{
		{"Sky Harbor", false},
		{"Sky Harbor #2", false},
		{"Sky Harbor Vol 2 #2", false},
		{"North Vol 2 #2", true},
	} {
		query := tc.query
		t.Run(query, func(t *testing.T) {
			search := Query{Q: query, comicAliasMatches: aliases}
			if tc.literal {
				search.comicAliasMatches, search.comicLiteralAliasMatches = nil, aliases
			}
			where, args, err := scopedWhere(ctx, search)
			if err != nil {
				t.Fatal(err)
			}
			rows, err := store.db.QueryContext(ctx, "EXPLAIN QUERY PLAN SELECT count(*) FROM books b NOT INDEXED"+where, args...)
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
			if !slices.ContainsFunc(plan, func(detail string) bool {
				return strings.Contains(detail, "SEARCH comic USING INDEX books_comic_alias_lookup") && strings.Contains(detail, "source_id=?")
			}) {
				t.Fatalf("поиск варианта сканирует индекс без точной привязки к источнику: %v", plan)
			}
			if !slices.ContainsFunc(plan, func(detail string) bool {
				return strings.Contains(detail, "SEARCH b USING INTEGER PRIMARY KEY (rowid=?)")
			}) {
				t.Fatalf("результаты варианта читают каталог без ограничения по rowid: %v", plan)
			}
		})
	}
}
