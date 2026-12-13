package catalog

import (
	"path/filepath"
	"slices"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestComicDirectorySeparatesEditionsAndOrdersIssues(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	db, err := Open(ctx, filepath.Join(root, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const series = "Космический порт"
	entry := func(name, author, volume, number, publisher, folder, format string) source.Entry {
		return source.Entry{Key: name, SourceID: "local-comics", Format: format, Availability: "present",
			Location: source.Locator{Path: filepath.Join(root, folder, name+"."+format)},
			Metadata: book.Metadata{Title: name, Series: series, SeriesVolume: volume, SeriesNumber: number, Publisher: publisher,
				Authors: []string{author}, Language: "ru", SeriesIndex: book.ComicIssueIndex(number)}}
	}
	rows := []source.Entry{
		entry("E: десятый", "Первый", "0", "10", "Пресса", "original", "cbr"),
		entry("C: вариант", "Второй", "0", "2A", "Пресса", "original", "cbz"),
		entry("B: второй", "Второй", "0", "002", "Пресса", "original", "cbz"),
		entry("A: нулевой", "Первый", "0", "0", "Пресса", "original", "cbr"),
		entry("D: дробный", "Первый", "0", "2.5", "Пресса", "original", "cbz"),
		entry("B: второй вариант записи", "Третий", "0", "2", "Пресса", "original", "cbr"),
		entry("F: ежегодник", "Второй", "0", "Annual 1", "Пресса", "original", "cbz"),
		entry("G: без номера", "Второй", "0", "", "Пресса", "original", "cbr"),
		entry("Другой том", "Первый", "1", "0", "Пресса", "original", "cbz"),
		entry("Одноимённое издание", "Первый", "0", "5", "Пресса", "separate", "cbz"),
		entry("Другое издательство", "Первый", "0", "5", "Издатель", "original", "cbz"),
		entry("Обычная книга", "Первый", "", "1", "", "original", "fb2"),
	}
	if err := db.UpsertBatch(ctx, rows, 1); err != nil {
		t.Fatal(err)
	}
	directory, err := db.Series(ctx, Query{Q: series})
	if err != nil || directory.Total != 5 {
		t.Fatalf("группы каталога: %+v, %v", directory, err)
	}
	first, err := db.Get(ctx, ID("local-comics", "A: нулевой"))
	if err != nil || first.SeriesGroup == "" {
		t.Fatalf("группа выпуска: %+v, %v", first, err)
	}
	for _, group := range directory.Items {
		if group.Group == first.SeriesGroup && (group.Count != 8 || group.Author != "" || group.Volume != "0") {
			t.Fatalf("неверная группа: %+v", group)
		}
	}
	q := Query{Series: series, SeriesGroup: first.SeriesGroup, Sort: "series", Limit: 4}
	ordered, err := db.SeriesOrder(ctx, q)
	issueNames := func(records []Record) (names []string) {
		for _, record := range records {
			names = append(names, record.Metadata.SeriesNumber)
		}
		return names
	}
	if err != nil || ordered.Total != 8 || ordered.Start == nil || ordered.Start.ID != first.ID ||
		!slices.Equal(issueNames(ordered.Items), []string{"0", "002", "2", "2A"}) {
		t.Fatalf("порядок выпуска: %+v, %v", ordered, err)
	}
	q.Offset = 4
	page, err := db.Search(ctx, q)
	if err != nil || page.Total != 8 || !slices.Equal(issueNames(page.Items), []string{"2.5", "10", "Annual 1", ""}) {
		t.Fatalf("поиск внутри тома: %+v, %v", page, err)
	}
	next, err := db.NextInSeries(ctx, ID("local-comics", "B: второй"))
	if err != nil || next == nil || next.Metadata.SeriesNumber != "2A" {
		t.Fatalf("переход к следующему выпуску: %+v, %v", next, err)
	}
	next, err = db.NextInSeries(ctx, ID("local-comics", "E: десятый"))
	if err != nil || next != nil {
		t.Fatalf("выход за пределы нумерованных выпусков тома: %+v, %v", next, err)
	}
}

func TestComicIssueSearchMatchesNumberSeriesAndVolume(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	db, err := Open(ctx, filepath.Join(root, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const series = "Injustice — Year Two"
	const title = "Невидимый пленник"
	rows := []source.Entry{
		{Key: "a", SourceID: "comics", Format: "cbz", Metadata: book.Metadata{Title: title, Series: series, SeriesVolume: "2", SeriesNumber: "002"}},
		{Key: "b", SourceID: "comics", Format: "cbr", Metadata: book.Metadata{Title: "Другой том", Series: series, SeriesVolume: "1", SeriesNumber: "2"}},
		{Key: "c", SourceID: "comics", Format: "cbr", Metadata: book.Metadata{Title: "Другая подсерия", Series: "Injustice — Year Three", SeriesVolume: "2", SeriesNumber: "2"}},
		{Key: "d", SourceID: "comics", Format: "cbz", Metadata: book.Metadata{Title: "Расширенное издание", Series: "Injustice — Year Two Deluxe", SeriesVolume: "2", SeriesNumber: "2"}},
		{Key: "e", SourceID: "comics", Format: "cbr", Metadata: book.Metadata{Title: "Вариант с буквой", Series: series, SeriesVolume: "2", SeriesNumber: "2A"}},
		{Key: "f", SourceID: "books", Format: "fb2", Metadata: book.Metadata{Title: "Injustice Year Two 2", Series: series, SeriesIndex: 2}},
		{Key: "g", SourceID: "books", Format: "fb2", Metadata: book.Metadata{Title: "Практический C# 8"}},
		{Key: "h", SourceID: "comics", Format: "cbz", Metadata: book.Metadata{Title: "Пролог", Series: series, SeriesVolume: "0", SeriesNumber: "0"}},
		{Key: "i", SourceID: "comics", Format: "cbr", Metadata: book.Metadata{Title: "Половина выпуска", Series: series, SeriesVolume: "0", SeriesNumber: "02.50"}},
	}
	if err := db.UpsertBatch(ctx, rows, 1); err != nil {
		t.Fatal(err)
	}
	issue, err := db.Get(ctx, ID("comics", "a"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		q    Query
		want []string
	}{
		{q: Query{Q: "Injustice Year Two #2", Sort: "title"}, want: []string{"Другой том", title}},
		{q: Query{Q: "INJUSTICE Year Two Vol 02 №2"}, want: []string{title}},
		{q: Query{Q: "Injustice Year Two #002", Series: series, SeriesGroup: issue.SeriesGroup}, want: []string{title}},
		{q: Query{Q: "#002a"}, want: []string{"Вариант с буквой"}},
		{q: Query{Q: "Injustice Year Two Vol 0 #000"}, want: []string{"Пролог"}},
		{q: Query{Q: "Injustice Year Two #2.5"}, want: []string{"Половина выпуска"}},
		{q: Query{Q: "Injustice Year Two Vol 3 #2"}},
		{q: Query{Q: "C# 8"}, want: []string{"Практический C# 8"}},
		{q: Query{Q: "невидимый"}, want: []string{title}},
	} {
		t.Run(tc.q.Q, func(t *testing.T) {
			page, err := db.Search(ctx, tc.q)
			if err != nil {
				t.Fatal(err)
			}
			var titles []string
			for _, row := range page.Items {
				titles = append(titles, row.Metadata.Title)
			}
			if !slices.Equal(titles, tc.want) || page.Total != int64(len(tc.want)) {
				t.Fatalf("найдено %q (%d), ожидалось %q", titles, page.Total, tc.want)
			}
		})
	}
}

func TestGuestComicIssueSearchWithoutSourceFilter(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	db, err := Open(ctx, filepath.Join(root, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	shared := filepath.Join(root, "comics")
	entry := source.Entry{Key: "published", SourceID: "comics", Format: "cbr",
		Location: source.Locator{Path: filepath.Join(shared, "issue.cbr")},
		Metadata: book.Metadata{Title: "Выпуск 002", Series: "Injustice — Year Three", SeriesNumber: "002"}}
	hidden := entry
	hidden.Key, hidden.Location.Path = "unpublished", filepath.Join(root, "comics-old", "issue.cbr")
	if err := db.UpsertBatch(ctx, []source.Entry{entry, hidden}, 1); err != nil {
		t.Fatal(err)
	}
	guest := WithLocalSourceScope(ctx, []source.Definition{{ID: entry.SourceID, Kind: "files", Path: shared}})
	page, err := db.Search(guest, Query{Q: "Injustice Year Three #2", Limit: 1})
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != ID(entry.SourceID, entry.Key) {
		t.Fatalf("поиск выпуска в гостевом каталоге: %+v, %v", page, err)
	}
}
