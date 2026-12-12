package main

import (
	"cmp"
	"context"
	"hash/fnv"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

type localDiscoveryBook struct {
	localRecord
	RemoteID string `json:"remote_id,omitempty"`
	details  bool
}

type localDiscoveryItem struct {
	Book       localDiscoveryBook   `json:"book"`
	Books      []localDiscoveryBook `json:"books,omitempty"`
	Genre      string               `json:"genre,omitempty"`
	GenreLabel string               `json:"genre_label,omitempty"`
}

type localDiscoveryChoice struct {
	item     localDiscoveryItem
	affinity int
	shuffle  uint64
	touched  int64
}

type localDiscoveryHistory struct {
	number  float64
	touched int64
}

func (s *readerSession) localDiscovery(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	query, err := url.ParseQuery(r.URL.RawQuery)
	lane, seed := query.Get("lane"), query.Get("seed")
	if err != nil || lane != "genres" && lane != "series" && lane != "next" || len(seed) > 128 || len(query["language"]) > 20 {
		offlineError(w, http.StatusBadRequest, "invalid_request", "Некорректные параметры подборки")
		return
	}
	page := localDirectoryPage[localDiscoveryItem]{
		Items:  []localDiscoveryItem{},
		Limit:  boundedInt(query.Get("limit"), 12, 1, 50),
		Offset: boundedInt(query.Get("offset"), 0, 0, 1_000_000),
	}
	// Книги с проверенным локальным файлом всегда доступны на устройстве.
	if availability := query.Get("availability"); availability != "" && availability != "present" {
		offlineJSON(w, http.StatusOK, page)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	books, err := s.local.discoveryBooks(ctx)
	if err != nil {
		offlineError(w, 499, "cancelled", "Подборка отменена")
		return
	}
	recommendations := arrangeLocalDiscovery(books, lane, seed, query["language"])
	if ctx.Err() != nil {
		offlineError(w, 499, "cancelled", "Подборка отменена")
		return
	}
	page.Total = int64(len(recommendations))
	library := s.local.preferences.Snapshot().Library
	for _, choice := range recommendations[min(page.Offset, len(recommendations)):min(page.Offset+page.Limit, len(recommendations))] {
		choice.item.GenreLabel = library.GenreLabel(choice.item.Genre)
		page.Items = append(page.Items, choice.item)
	}
	offlineJSON(w, http.StatusOK, page)
}

func (l *localLibrary) discoveryBooks(ctx context.Context) ([]localDiscoveryBook, error) {
	l.mu.Lock()
	snapshot := make([]localBook, 0, len(l.books))
	for _, item := range l.books {
		snapshot = append(snapshot, item)
	}
	l.mu.Unlock()

	selected := make(map[string]localDiscoveryBook, len(snapshot))
	for _, item := range snapshot {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		record := item.Record.withSeriesGroup()
		if record.IndexDeleted || l.localPath(item) == "" {
			continue
		}
		record.Downloaded, record.Availability = true, "present"
		book := localDiscoveryBook{localRecord: record, RemoteID: item.remoteID(),
			details: item.CoverMIME != "" || strings.TrimSpace(record.Metadata.Description) != ""}
		key := book.RemoteID
		if key == "" {
			key = book.ID
		}
		if existing, ok := selected[key]; ok && !preferredLocalCopy(book.localRecord, existing.localRecord) {
			continue
		}
		selected[key] = book
	}
	books := make([]localDiscoveryBook, 0, len(selected))
	for _, book := range selected {
		books = append(books, book)
	}
	return books, nil
}

func preferredLocalCopy(a, b localRecord) bool {
	if a.DeviceBook != b.DeviceBook {
		return a.DeviceBook
	}
	return cmp.Or(cmp.Compare(b.State.UpdatedAt, a.State.UpdatedAt), cmp.Compare(a.ID, b.ID)) < 0
}

func arrangeLocalDiscovery(books []localDiscoveryBook, lane, seed string, languages []string) []localDiscoveryChoice {
	weights := map[string]int{}
	history := map[localSeriesEntry]localDiscoveryHistory{}
	for _, book := range books {
		if !localDiscoveryRead(book) {
			continue
		}
		weight := 2
		if book.State.Status == "reading" {
			weight = 3
		}
		for _, genre := range book.Metadata.Genres {
			if genre != "" {
				weights[genre] += weight
			}
		}
		if book.Metadata.Series != "" {
			key := localDiscoverySeries(book)
			h := history[key]
			history[key] = localDiscoveryHistory{number: max(h.number, book.Metadata.SeriesIndex), touched: max(h.touched, book.State.UpdatedAt)}
		}
	}

	choices := []localDiscoveryChoice{}
	series := map[localSeriesEntry][]localDiscoveryChoice{}
	for _, book := range books {
		if localDiscoveryRead(book) || len(languages) > 0 && !slices.Contains(languages, book.Metadata.Language) {
			continue
		}
		choice := localDiscoveryChoice{item: localDiscoveryItem{Book: book}}
		for _, genre := range book.Metadata.Genres {
			if genre != "" && (choice.item.Genre == "" || weights[genre] > choice.affinity) {
				choice.item.Genre, choice.affinity = genre, weights[genre]
			}
		}
		if seed != "" {
			hash := fnv.New64a()
			_, _ = hash.Write([]byte(seed))
			_, _ = hash.Write([]byte(book.ID))
			choice.shuffle = hash.Sum64()
		}
		if lane == "genres" {
			choices = append(choices, choice)
			continue
		}
		key := localDiscoverySeries(book)
		h, started := history[key]
		if key.Name == "" || lane == "series" && started || lane == "next" && (h.number <= 0 || book.Metadata.SeriesIndex <= h.number) {
			continue
		}
		choice.touched = h.touched
		series[key] = append(series[key], choice)
	}
	for _, volumes := range series {
		slices.SortFunc(volumes, compareDiscoveryVolumes)
		best := volumes[0]
		best.item.Genre = ""
		if lane == "next" {
			number := float64(0)
			for _, volume := range volumes {
				book := volume.item.Book
				if book.Metadata.SeriesIndex != number {
					best.item.Books = append(best.item.Books, book)
					number = book.Metadata.SeriesIndex
					if len(best.item.Books) == 8 {
						break
					}
				}
			}
		}
		choices = append(choices, best)
	}
	slices.SortFunc(choices, func(a, b localDiscoveryChoice) int {
		return cmp.Or(cmp.Compare(b.touched, a.touched), compareDiscoveryDetails(a.item.Book, b.item.Book),
			cmp.Compare(b.affinity, a.affinity), cmp.Compare(a.shuffle, b.shuffle),
			cmp.Compare(b.item.Book.AddedAt, a.item.Book.AddedAt), cmp.Compare(a.item.Book.ID, b.item.Book.ID))
	})
	return choices
}

func localDiscoveryRead(b localDiscoveryBook) bool {
	return b.State.Position.Fraction > 0 || b.State.Status == "reading" || b.State.Status == "finished"
}

func localDiscoverySeries(b localDiscoveryBook) localSeriesEntry {
	m := b.Metadata
	if b.SeriesGroup != "" {
		return localSeriesEntry{Name: m.Series, Group: b.SeriesGroup}
	}
	return localSeriesEntry{Name: m.Series, Author: leadLocalAuthor(m), Language: m.Language}
}

func compareDiscoveryDetails(a, b localDiscoveryBook) int {
	if a.details == b.details {
		return 0
	}
	if a.details {
		return -1
	}
	return 1
}

func compareDiscoveryVolumes(a, b localDiscoveryChoice) int {
	left, right := a.item.Book, b.item.Book
	if left.Metadata.SeriesIndex == right.Metadata.SeriesIndex {
		if details := compareDiscoveryDetails(left, right); details != 0 {
			return details
		}
	}
	return compareLocalVolume(left.localRecord, right.localRecord)
}
