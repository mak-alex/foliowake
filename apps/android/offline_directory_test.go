package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"libreshelf/book"
)

func TestOfflineDirectoryFiltersAuthorsAndSeries(t *testing.T) {
	s, err := newOfflineSession(t.Context(), pairing{}, lanClient(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	write := func(id string, metadata book.Metadata) {
		t.Helper()
		record := localRecord{ID: strings.Repeat(id, 32), Format: "txt", Metadata: metadata}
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
	write("a", book.Metadata{Title: "Январь", Authors: []string{"Лина Белая", "Роман Север", "Роман Север"}, Series: "Путешествия", SeriesIndex: 1, Language: "ru"})
	write("b", book.Metadata{Title: "Апрель", Authors: []string{"Лина Белая", "Роман Север"}, Series: "Путешествия", SeriesIndex: 2, Language: "ru"})
	write("c", book.Metadata{Title: "Other", Authors: []string{"Роман Север"}, Series: "Путешествия", SeriesIndex: 1, Language: "en"})
	write("d", book.Metadata{Title: "Четвёртая", Authors: []string{"Другой автор"}, Series: "Путешествия", SeriesIndex: 1, Language: "ru"})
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
}
