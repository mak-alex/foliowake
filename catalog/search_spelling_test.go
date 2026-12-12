package catalog

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestCatalogSearchAcceptsSpellingVariants(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entries := []source.Entry{
		{Key: "ru", Metadata: book.Metadata{Title: "И проснётся"}},
		{Key: "en", Metadata: book.Metadata{Title: "Comet"}},
		{Key: "kk", Metadata: book.Metadata{Title: "Қазақстан"}},
		{Key: "hyphen", Metadata: book.Metadata{Title: "Северо-восток"}},
	}
	for i := range entries {
		entries[i].SourceID, entries[i].Format = "fixture", "epub"
	}
	if err := store.UpsertBatch(ctx, entries, 1); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ query, key string }{
		{"И проснётс", "ru"}, {"И проснетс", "ru"}, {"b ghjcytncz", "ru"},
		{"com", "en"}, {"omets", ""}, {"cmoet", "en"}, {"comt", "en"}, {"comat", "en"}, {"сщьуе", "en"}, {"со", ""},
		{"Қазақст", "kk"}, {"Қазақтсан", "kk"}, {"Казақстан", "kk"},
		{"северо – восток", "hyphen"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			page, err := store.Search(ctx, Query{Q: tc.query})
			if err != nil {
				t.Fatal(err)
			}
			if tc.key == "" && len(page.Items) != 0 || tc.key != "" && (len(page.Items) != 1 || page.Items[0].Key != tc.key) {
				t.Fatalf("поиск %q: ожидалось %q, получено %+v", tc.query, tc.key, page.Items)
			}
		})
	}
}

func TestCatalogSearchRanksMetadataBeforeSpelling(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	records := []source.Entry{
		{Key: "title", Metadata: book.Metadata{Title: "Comet"}},
		{Key: "author", Metadata: book.Metadata{Title: "Author", Authors: []string{"Comet"}}},
		{Key: "series", Metadata: book.Metadata{Title: "Series", Series: "Comet"}},
		{Key: "prefix", Metadata: book.Metadata{Title: "A Cometland"}},
		{Key: "typo", Metadata: book.Metadata{Title: "A Comat"}},
	}
	for i := range records {
		records[i].SourceID, records[i].Format = "fixture", "epub"
	}
	if err := store.UpsertBatch(ctx, records, 1); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertBatch(WithProfile(ctx, "other"), []source.Entry{
		{Key: "hidden", SourceID: "fixture", Format: "epub", Metadata: book.Metadata{Title: "A Comet"}},
	}, 1); err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int{0, 3} {
		page, err := store.Search(ctx, Query{Q: "Comet", Sort: "title", Limit: 3, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, item := range page.Items {
			keys = append(keys, item.Key)
		}
		expected := []string{"author", "title", "series", "prefix", "typo"}
		if page.Total != 5 || !slices.Equal(keys, expected[offset:min(offset+3, len(expected))]) {
			t.Fatalf("порядок поиска с %d: %v, всего %d", offset, keys, page.Total)
		}
	}
}

func TestCatalogSmartShelfSpellingScopesNotesAndText(t *testing.T) {
	ctx := WithProfile(t.Context(), "reader")
	store, err := Open(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entries := []source.Entry{
		{Key: "included", Format: "epub", Metadata: book.Metadata{Title: "Comet"}},
		{Key: "wrong-format", Format: "pdf", Metadata: book.Metadata{Title: "Comet"}},
		{Key: "wrong-title", Format: "epub", Metadata: book.Metadata{Title: "Winter"}},
	}
	for i := range entries {
		entries[i].SourceID, entries[i].Availability = "fixture", "present"
	}
	if err := store.UpsertBatch(ctx, entries, 1); err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if _, err := store.AddAnnotation(ctx, ID(entry.SourceID, entry.Key), Annotation{Kind: "note", Text: entry.Key}); err != nil {
			t.Fatal(err)
		}
	}
	shelf, err := store.SaveCollection(ctx, Collection{Name: "Smart shelf", Query: "q=cmoet&format=epub"})
	if err != nil {
		t.Fatal(err)
	}
	page, err := store.Search(ctx, Query{Q: "cmoet", Formats: []string{"epub"}})
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].Key != "included" {
		t.Fatalf("состав умной полки: %+v, %v", page, err)
	}
	notes, err := store.AnnotationsWithTag(ctx, "", "", "", "", shelf.ID)
	if err != nil || len(notes) != 1 || notes[0].BookID != page.Items[0].ID {
		t.Fatalf("заметки не соответствуют умной полке: %+v, %v", notes, err)
	}
	coverage, err := store.TextCoverage(ctx, TextScope{CollectionID: shelf.ID}, []string{"epub", "pdf"})
	if err != nil || int64(coverage.Eligible) != page.Total {
		t.Fatalf("подсчёт текстового индекса не соответствует умной полке: %+v, %v", coverage, err)
	}
	if _, err := store.AnnotationsWithTag(WithProfile(ctx, "other"), "", "", "", "", shelf.ID); !IsNotFound(err) {
		t.Fatalf("чужая полка доступна: %v", err)
	}
}

func BenchmarkLargeCatalogSpellingSearch(b *testing.B) {
	ctx := b.Context()
	store, err := Open(ctx, filepath.Join(b.TempDir(), "catalog.sqlite"))
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()
	for start := 0; start < 500000; start += 5000 {
		_, err := store.db.ExecContext(ctx, `WITH RECURSIVE seq(i) AS (SELECT ? UNION ALL SELECT i+1 FROM seq WHERE i<?),
			synthetic AS (SELECT i, CASE i%6 WHEN 0 THEN 'Sky Atlas ' WHEN 1 THEN 'Лесные истории ' WHEN 2 THEN 'Әлем кітабы '
				WHEN 3 THEN 'Winter Light ' WHEN 4 THEN 'Новый день ' ELSE 'Дала тарихы ' END || i AS title FROM seq)
			INSERT INTO books(id,source_id,source_key,metadata,title,title_norm,author_text,author_norm,language,genres,series,description,
				format,size,location,availability,source_sig,seen_generation,added_at,updated_at)
			SELECT 'bg-'||i,'synthetic','bg-'||i,json_object('title',title),title,lower(title),'','',
				CASE i%3 WHEN 0 THEN 'en' WHEN 1 THEN 'ru' ELSE 'kk' END,'[]','','',
				'epub',0,'{}','present','',1,1,1 FROM synthetic`, start, start+4999)
		if err != nil {
			b.Fatal(err)
		}
	}
	for i, title := range []string{"И проснётся", "Comet", "Қазақстан"} {
		record := source.Entry{SourceID: "synthetic", Key: fmt.Sprint(i), Format: "epub", Metadata: book.Metadata{Title: title}}
		if err := store.UpsertBatch(ctx, []source.Entry{record}, 1); err != nil {
			b.Fatal(err)
		}
	}
	for _, query := range []string{"И проснетс", "cmoet", "Қазақтсан", "Sk"} {
		b.Run(query, func(b *testing.B) {
			for b.Loop() {
				page, err := store.Search(ctx, Query{Q: query, Limit: 25})
				if err != nil || len(page.Items) == 0 {
					b.Fatalf("%q вернул %d записей: %v", query, len(page.Items), err)
				}
			}
		})
	}
}
