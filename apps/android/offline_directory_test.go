package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"libreshelf/book"
)

func TestOfflineDirectoryFiltersAuthorsAndSeries(t *testing.T) {
	s, err := newOfflineSession(t.Context(), pairing{}, lanClient(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	write := func(id, format string, metadata book.Metadata) {
		t.Helper()
		record := localRecord{ID: strings.Repeat(id, 32), Format: format, Metadata: metadata}
		content := []byte("Книга")
		if err := os.WriteFile(filepath.Join(s.local.bookDir(record), localBookName(record.ID, record.Format)), content, 0600); err != nil {
			t.Fatal(err)
		}
		s.local.mu.Lock()
		defer s.local.mu.Unlock()
		if err := s.local.setLocked(record.ID, localBook{Record: record, Bytes: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
	}
	write("a", "txt", book.Metadata{Title: "Январь", Authors: []string{"Лина Белая", "Роман Север", "Роман Север"}, Series: "Путешествия", SeriesIndex: 1, Language: "ru"})
	write("b", "txt", book.Metadata{Title: "Апрель", Authors: []string{"Лина Белая", "Роман Север"}, Series: "Путешествия", SeriesIndex: 2, Language: "ru"})
	write("c", "txt", book.Metadata{Title: "Other", Authors: []string{"Роман Север"}, Series: "Путешествия", SeriesIndex: 1, Language: "en"})
	write("d", "txt", book.Metadata{Title: "Четвёртая", Authors: []string{"Другой автор"}, Series: "Путешествия", SeriesIndex: 1, Language: "ru"})
	get := func(path string, target any) {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, s.androidOrigin()+"/api/v1/"+path, nil))
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), target) != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	var authors localDirectoryPage[localAuthorEntry]
	get("authors?language=ru&q="+url.QueryEscape("сев ром"), &authors)
	if authors.Total != 1 || len(authors.Items) != 1 || authors.Items[0] != (localAuthorEntry{Name: "Роман Север", Count: 2}) {
		t.Fatalf("Соавтор не найден: %+v", authors)
	}
	var groups localDirectoryPage[localSeriesEntry]
	get("series?author="+url.QueryEscape("Роман Север")+"&offset=1&limit=1", &groups)
	if groups.Total != 2 || len(groups.Items) != 1 || groups.Offset != 1 {
		t.Fatalf("Одноимённые серии не разделены: %+v", groups)
	}
	var books localDirectoryPage[localRecord]
	get("books?author="+url.QueryEscape("Роман Север")+"&language=ru", &books)
	if books.Total != 2 {
		t.Fatalf("Фильтр по отдельному соавтору: %+v", books)
	}
	get("books?sort=series&series="+url.QueryEscape("Путешествия")+"&series_language=ru&series_author="+url.QueryEscape("Лина Белая"), &books)
	if books.Total != 2 || len(books.Items) != 2 || books.Items[0].ID != strings.Repeat("a", 32) || books.Items[1].ID != strings.Repeat("b", 32) {
		t.Fatalf("Состав и порядок серии: %+v", books)
	}
	var next struct{ Next *localRecord }
	get("books/"+strings.Repeat("a", 32)+"/series/next", &next)
	if next.Next == nil || next.Next.ID != strings.Repeat("b", 32) {
		t.Fatalf("Следующая книга серии: %+v", next.Next)
	}
	var order struct {
		localDirectoryPage[localRecord]
		Start           *localRecord `json:"start"`
		RepeatedNumbers []float64    `json:"repeated_numbers"`
	}
	get("series/order?series="+url.QueryEscape("Путешествия")+"&series_language=ru", &order)
	if order.Total != 3 || len(order.Items) != 3 || order.Items[2].Metadata.SeriesIndex != 2 ||
		order.Start == nil || order.Start.Metadata.SeriesIndex != 1 || len(order.RepeatedNumbers) != 1 || order.RepeatedNumbers[0] != 1 {
		t.Fatalf("Каталожный порядок серии на устройстве: %+v", order)
	}
	for _, issue := range []struct{ id, format, volume, number string }{
		{"e", "cbr", "0", "0"}, {"f", "cbz", "0", "002"}, {"9", "cbr", "0", "2A"}, {"8", "cbz", "1", "0"},
	} {
		write(issue.id, issue.format, book.Metadata{Title: "Выпуск " + issue.number, Series: "Звёзды", SeriesVolume: issue.volume,
			SeriesNumber: issue.number, Authors: []string{"Автор " + issue.id}, Language: "ru"})
	}
	get("series?q="+url.QueryEscape("Звёзды"), &groups)
	if groups.Total != 2 || groups.Items[0].Volume != "0" || groups.Items[0].Count != 3 {
		t.Fatalf("Тома комиксов на устройстве: %+v", groups)
	}
	var card localRecord
	get("books/"+strings.Repeat("f", 32), &card)
	if card.SeriesGroup == "" || card.SeriesGroup != groups.Items[0].Group {
		t.Fatalf("Группа выпуска в карточке: %+v", card)
	}
	get("series/order?series="+url.QueryEscape("Звёзды")+"&series_group="+groups.Items[0].Group, &order)
	var issues []string
	for _, item := range order.Items {
		issues = append(issues, item.Metadata.SeriesNumber)
	}
	if order.Start == nil || order.Start.Metadata.SeriesNumber != "0" || !slices.Equal(issues, []string{"0", "002", "2A"}) {
		t.Fatalf("Порядок выпусков на устройстве: %+v", order)
	}
	get("books/"+strings.Repeat("f", 32)+"/series/next", &next)
	if next.Next == nil || next.Next.Metadata.SeriesNumber != "2A" {
		t.Fatalf("Следующий выпуск на устройстве: %+v", next.Next)
	}
	write("7", "cbz", book.Metadata{Title: "Невидимый пленник", Series: "Injustice — Year Two", SeriesVolume: "2", SeriesNumber: "002"})
	write("6", "cbr", book.Metadata{Title: "Другая подсерия", Series: "Injustice — Year Three", SeriesVolume: "2", SeriesNumber: "2"})
	write("5", "cbz", book.Metadata{Title: "Другой том", Series: "Injustice — Year Two", SeriesVolume: "1", SeriesNumber: "2"})
	s.observeRemote(localRecord{ID: strings.Repeat("7", 32), SeriesAliases: []string{"Второй год"}})
	for _, term := range []string{"Второй год", "Второй—год Vol 2 #2"} {
		get("books?search_scope=device&q="+url.QueryEscape(term), &books)
		if books.Total != 1 || books.Items[0].ID != strings.Repeat("7", 32) {
			t.Fatalf("Вариант названия недоступен офлайн: %q %+v", term, books)
		}
	}
	get("series?q="+url.QueryEscape("Второй год"), &groups)
	if groups.Total != 1 || groups.Items[0].Name != "Injustice — Year Two" || groups.Items[0].Volume != "2" {
		t.Fatalf("Вариант не находит том на устройстве: %+v", groups)
	}
	s.observeRemote(localRecord{ID: strings.Repeat("7", 32)})
	get("books?q="+url.QueryEscape("Второй год #2"), &books)
	if books.Total != 0 {
		t.Fatalf("Отменённый вариант всё ещё находит выпуск: %+v", books)
	}
	get("books?search_scope=device&q="+url.QueryEscape("Injustice Year Two Vol 2 #2"), &books)
	if books.Total != 1 || books.Items[0].Metadata.Title != "Невидимый пленник" || books.Items[0].Metadata.SeriesNumber != "002" {
		t.Fatalf("Поиск выпуска на устройстве: %+v", books)
	}
	get("books?q="+url.QueryEscape("#2")+"&series="+url.QueryEscape("Звёзды")+"&series_group="+card.SeriesGroup, &books)
	if books.Total != 1 || books.Items[0].ID != card.ID {
		t.Fatalf("Поиск выпуска в открытом томе: %+v", books)
	}
}

func TestOfflineComicAliasesRefreshOnReconnect(t *testing.T) {
	const oldName, newName = "Orion Vol 2", "Night Coast"
	id := strings.Repeat("a", 32)
	const token = "test-token-at-least-24-characters"
	var unreachable atomic.Bool
	var name atomic.Value
	name.Store(oldName)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/health" || r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if unreachable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		health := map[string]any{"version": "test", "ready": true}
		if slices.Equal(r.URL.Query()["comic_alias_book"], []string{id}) {
			health["comic_aliases"] = map[string][]string{id: {name.Load().(string)}}
		}
		offlineJSON(w, http.StatusOK, health)
	}))
	defer server.Close()
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	pair := pairing{origin: origin, token: token}
	dataDir := t.TempDir()
	open := func() *readerSession {
		s := newReaderSession(t.Context(), pair, server.Client())
		s.syncReady = make(chan struct{})
		if _, err := openOfflineSession(s, dataDir); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.close)
		return s
	}
	s := open()
	record := localRecord{ID: id, Format: "cbz", State: recordState{Status: "unread"},
		Metadata: book.Metadata{Title: "Выпуск", Series: "Берег", SeriesVolume: "1", SeriesNumber: "007"}}
	content := []byte("страница")
	if err := os.WriteFile(filepath.Join(s.local.bookDir(record), localBookName(id, record.Format)), content, 0600); err != nil {
		t.Fatal(err)
	}
	s.local.mu.Lock()
	err = s.local.setLocked(id, localBook{Record: record, Bytes: int64(len(content))})
	s.local.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	found := func(alias string, want int64) {
		t.Helper()
		response := httptest.NewRecorder()
		s.ServeHTTP(response, httptest.NewRequest(http.MethodGet,
			s.androidOrigin()+"/api/v1/books?device=true&search_scope=device&q="+url.QueryEscape(alias+" #7"), nil))
		var page localDirectoryPage[localRecord]
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || response.Code != 200 || page.Total != want ||
			int64(len(page.Items)) != want || want == 1 && (page.Items[0].ID != id || page.Items[0].State.Status != "unread") {
			t.Fatalf("поиск %q: HTTP %d %s (%v)", alias, response.Code, response.Body.Bytes(), err)
		}
	}
	s.syncOffline()
	found(oldName, 1)

	unreachable.Store(true)
	name.Store(newName)
	s.nextAliasRefresh = time.Time{}
	s.syncOffline()
	found(oldName, 1)
	found(newName, 0)

	unreachable.Store(false)
	s.syncOffline()
	found(oldName, 0)
	found(newName, 1)
	s.close()
	s = open()
	found(oldName, 0)
	found(newName, 1)
}
