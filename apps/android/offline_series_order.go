package main

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
)

func (s *readerSession) localSeriesOrder(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	name := query.Get("series")
	if strings.TrimSpace(name) == "" {
		offlineError(w, http.StatusBadRequest, "invalid_request", "Укажите название серии")
		return
	}
	filters := url.Values{"series": {name}, "include_deleted": {query.Get("include_deleted")}}
	group := query.Get("series_group")
	comic := group != "" && group != "books"
	if group != "" {
		filters.Set("series_group", group)
	}
	if query.Has("series_author") {
		filters.Set("series_author", query.Get("series_author"))
	}
	if language := query.Get("series_language"); language != "" {
		filters.Set("series_language", language)
	}

	books := s.local.localBooks(filters, false)
	if comic {
		slices.SortFunc(books, compareLocalIssue)
	} else {
		slices.SortFunc(books, compareLocalVolume)
	}
	counts := map[float64]int{}
	repeats := []float64{}
	var start *localRecord
	for i := range books {
		book := &books[i]
		book.Availability = "present"
		if comic {
			if !book.IndexDeleted && start == nil && localIssueKey(book.Metadata) != "" {
				start = book
			}
			continue
		}
		number := book.Metadata.SeriesIndex
		if number <= 0 {
			continue
		}
		counts[number]++
		if counts[number] == 2 {
			repeats = append(repeats, number)
		}
		if !book.IndexDeleted && start == nil {
			start = book
		}
	}
	offlineJSON(w, http.StatusOK, struct {
		localDirectoryPage[localRecord]
		Start           *localRecord `json:"start"`
		RepeatedNumbers []float64    `json:"repeated_numbers"`
	}{directoryPage(books, query), start, repeats})
}
