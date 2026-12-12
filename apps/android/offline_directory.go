package main

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/source"
)

type localAuthorEntry struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type localSeriesEntry struct {
	Name      string `json:"name"`
	Author    string `json:"author"`
	Language  string `json:"language"`
	Group     string `json:"series_group"`
	Volume    string `json:"volume,omitempty"`
	Publisher string `json:"publisher,omitempty"`
	Example   string `json:"example_title,omitempty"`
	Count     int64  `json:"count"`
}

func localSeriesGroup(record localRecord) string {
	if !format.IsComic(record.Format) {
		return "books"
	}
	if record.SeriesGroup != "" {
		return record.SeriesGroup
	}
	return source.ComicSeriesGroup(record.Metadata, record.SourceID, record.Location)
}

func (record localRecord) withSeriesGroup() localRecord {
	if group := localSeriesGroup(record); group != "books" {
		record.SeriesGroup = group
	}
	return record
}

func (record localRecord) matchesSeriesAlias(key string) bool {
	return key != "" && format.IsComic(record.Format) && slices.ContainsFunc(record.SeriesAliases, func(alias string) bool {
		return book.ComicSeriesNameKey(alias) == key
	})
}

func localIssueKey(m book.Metadata) string { return book.ComicIssueKey(m.SeriesNumber, m.SeriesIndex) }

func compareLocalIssue(a, b localRecord) int {
	x, y := localIssueKey(a.Metadata), localIssueKey(b.Metadata)
	if x == "" && y != "" {
		return 1
	}
	if x != "" && y == "" {
		return -1
	}
	return cmp.Or(cmp.Compare(x, y), cmp.Compare(strings.ToLower(a.Metadata.Title), strings.ToLower(b.Metadata.Title)), cmp.Compare(a.ID, b.ID))
}

type localDirectoryPage[T any] struct {
	Items  []T   `json:"items"`
	Total  int64 `json:"total"`
	Limit  int   `json:"limit"`
	Offset int   `json:"offset"`
}

func leadLocalAuthor(metadata book.Metadata) string {
	if len(metadata.Authors) == 0 {
		return ""
	}
	return metadata.Authors[0]
}

func compareLocalSeries(a, b localRecord) int {
	x, y := a.Metadata, b.Metadata
	if result := cmp.Or(cmp.Compare(x.Series, y.Series), cmp.Compare(leadLocalAuthor(x), leadLocalAuthor(y)), cmp.Compare(x.Language, y.Language)); result != 0 {
		return result
	}
	return compareLocalVolume(a, b)
}

func compareLocalVolume(a, b localRecord) int {
	x, y := a.Metadata, b.Metadata
	if x.SeriesIndex > 0 && y.SeriesIndex <= 0 {
		return -1
	}
	if x.SeriesIndex <= 0 && y.SeriesIndex > 0 {
		return 1
	}
	return cmp.Or(cmp.Compare(max(0, x.SeriesIndex), max(0, y.SeriesIndex)), cmp.Compare(strings.ToLower(x.Title), strings.ToLower(y.Title)), cmp.Compare(a.ID, b.ID))
}

func directoryPage[T any](items []T, query url.Values) localDirectoryPage[T] {
	limit := boundedInt(query.Get("limit"), 60, 1, 200)
	offset := boundedInt(query.Get("offset"), 0, 0, 1_000_000)
	return localDirectoryPage[T]{
		Items: items[min(offset, len(items)):min(offset+limit, len(items))],
		Total: int64(len(items)), Limit: limit, Offset: offset,
	}
}

func (s *readerSession) localDirectory(w http.ResponseWriter, r *http.Request, series bool) {
	query := r.URL.Query()
	words := strings.Fields(strings.ToLower(query.Get("q")))
	aliasKey := book.ComicSeriesNameKey(query.Get("q"))
	query.Del("q")
	matches := func(name string) bool {
		lower := strings.ToLower(name)
		return strings.TrimSpace(name) != "" && !slices.ContainsFunc(words, func(word string) bool {
			return !strings.Contains(lower, word)
		})
	}
	books := s.local.localBooks(query, false)
	if series {
		counts := map[localSeriesEntry]int64{}
		examples := map[localSeriesEntry]string{}
		for _, record := range books {
			m := record.Metadata
			if m.Series != "" && (matches(m.Series) || record.matchesSeriesAlias(aliasKey)) {
				item := localSeriesEntry{Name: m.Series, Author: leadLocalAuthor(m), Language: m.Language, Group: localSeriesGroup(record)}
				if item.Group != "books" {
					item.Author, item.Volume, item.Publisher = "", m.SeriesVolume, m.Publisher
					if title := examples[item]; title == "" || m.Title < title {
						examples[item] = m.Title
					}
				}
				counts[item]++
			}
		}
		items := make([]localSeriesEntry, 0, len(counts))
		for item, count := range counts {
			item.Example = examples[item]
			item.Count = count
			items = append(items, item)
		}
		slices.SortFunc(items, func(a, b localSeriesEntry) int {
			return cmp.Or(compareDirectoryName(a.Name, b.Name), compareDirectoryName(a.Author, b.Author), cmp.Compare(a.Language, b.Language),
				cmp.Compare(len(a.Volume), len(b.Volume)), cmp.Compare(a.Volume, b.Volume), cmp.Compare(a.Publisher, b.Publisher), cmp.Compare(a.Group, b.Group))
		})
		offlineJSON(w, 200, directoryPage(items, query))
		return
	}
	counts := map[string]int64{}
	for _, record := range books {
		seen := map[string]bool{}
		for _, author := range record.Metadata.Authors {
			if !seen[author] && matches(author) {
				counts[author]++
				seen[author] = true
			}
		}
	}
	items := make([]localAuthorEntry, 0, len(counts))
	for author, count := range counts {
		items = append(items, localAuthorEntry{Name: author, Count: count})
	}
	slices.SortFunc(items, func(a, b localAuthorEntry) int { return compareDirectoryName(a.Name, b.Name) })
	offlineJSON(w, 200, directoryPage(items, query))
}

func compareDirectoryName(a, b string) int {
	return cmp.Or(cmp.Compare(strings.ToLower(a), strings.ToLower(b)), cmp.Compare(a, b))
}

func (l *localLibrary) nextLocalSeries(record localRecord) *localRecord {
	m := record.Metadata
	if m.Series == "" {
		return nil
	}
	group := localSeriesGroup(record)
	if group != "books" {
		key := localIssueKey(m)
		if key == "" {
			return nil
		}
		for _, item := range l.localBooks(url.Values{"series": {m.Series}, "series_group": {group}, "sort": {"series"}}, false) {
			if localIssueKey(item.Metadata) > key {
				return &item
			}
		}
		return nil
	}
	if m.SeriesIndex <= 0 {
		return nil
	}
	items := l.localBooks(url.Values{
		"series": {m.Series}, "series_group": {group}, "series_author": {leadLocalAuthor(m)}, "series_language": {m.Language}, "sort": {"series"},
	}, false)
	for _, item := range items {
		if item.Metadata.SeriesIndex > m.SeriesIndex {
			return &item
		}
	}
	return nil
}
