package opds

import (
	"context"
	"errors"
	"fmt"
	"io"
	"libreshelf/source"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const sampleFeed = `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom" xmlns:dc="http://purl.org/dc/terms/" xml:base="./">
<title>Домашняя библиотека</title>
<link rel="next" href="page2" type="application/atom+xml"/>
<link rel="search" href="search.xml" type="application/opensearchdescription+xml"/>
<entry><id>urn:genre:fantasy</id><title>Фантастика</title><link href="genres/fantasy" type="application/atom+xml;profile=opds-catalog;kind=acquisition"/></entry>
<entry><id>urn:book:42</id><title>Книга</title><author><name>Автор</name></author><dc:language>ru</dc:language><category term="sf_fantasy"/>
<summary type="html">&lt;p&gt;Описание &amp; детали&lt;/p&gt;</summary>
<link rel="http://opds-spec.org/acquisition/open-access" href="../books/42.epub" type="application/epub+zip" length="1234"/>
<link rel="http://opds-spec.org/acquisition/open-access" href="../books/42.pdf" type="application/pdf"/>
<link rel="http://opds-spec.org/image" href="covers/42.jpg" type="image/jpeg"/>
</entry></feed>`

func TestBrowseRejectsExpiredTLS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, sampleFeed)
	}))
	defer server.Close()
	transport := server.Client().Transport.(*http.Transport).Clone()
	defer transport.CloseIdleConnections()
	transport.TLSClientConfig.Time = func() time.Time { return server.Certificate().NotAfter.Add(time.Hour) }
	provider := New(Options{HTTPClient: &http.Client{Transport: transport}})
	_, err := provider.Browse(context.Background(), source.Definition{ID: "expired", URL: server.URL}, "")
	if err == nil || !strings.Contains(err.Error(), "certificate has expired or is not yet valid") {
		t.Fatalf("ожидался отказ от просроченного сертификата: %v", err)
	}
}

func TestBrowseNavigationAcquisitionAndRelativeURLs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/catalog/index.xml", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/atom+xml")
		io.WriteString(w, sampleFeed)
	}))
	defer server.Close()
	p := New(Options{HTTPClient: server.Client()})
	feed, err := p.Browse(context.Background(), source.Definition{ID: "opds-fixed", URL: server.URL + "/start"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if feed.Title != "Домашняя библиотека" || feed.Next != server.URL+"/catalog/page2" || feed.Search != server.URL+"/catalog/search.xml" || !strings.Contains(feed.SearchType, "opensearch") {
		t.Fatalf("неверная навигация: %+v", feed)
	}
	if len(feed.Entries) != 1 {
		t.Fatalf("неверное число публикаций: %d", len(feed.Entries))
	}
	e := feed.Entries[0]
	if e.SourceID != "opds-fixed" || e.Key != "id:urn:book:42" || e.Location.URL != server.URL+"/books/42.epub" || e.Size != 1234 || e.Format != "epub" || len(e.Links) != 3 {
		t.Fatalf("неверная публикация: %+v", e)
	}
	if e.Metadata.Language != "ru" || e.Metadata.Description != "Описание & детали" || e.Metadata.Genres[0] != "sf_fantasy" {
		t.Fatalf("неверные метаданные: %+v", e.Metadata)
	}
	found := false
	for _, link := range feed.Links {
		if link.Title == "Фантастика" && link.URL == server.URL+"/catalog/genres/fantasy" {
			found = true
		}
	}
	if !found {
		t.Fatal("навигационная запись потеряна")
	}
}

func page(number int, next string) string {
	link := ""
	if next != "" {
		link = `<link rel="next" href="` + next + `"/>`
	}
	return fmt.Sprintf(`<feed xmlns="http://www.w3.org/2005/Atom"><title>Page</title>%s<entry><id>urn:%d</id><title>Book</title><link rel="http://opds-spec.org/acquisition" href="/book/%d.epub" type="application/epub+zip"/></entry><entry><title>Не обходить</title><link href="/never" type="application/atom+xml"/></entry></feed>`, link, number, number)
}

func TestScanBoundedPagesDoesNotCrawlNavigation(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		switch r.URL.Path {
		case "/first":
			io.WriteString(w, page(1, "/second"))
		case "/second":
			io.WriteString(w, page(2, "/third"))
		case "/third":
			io.WriteString(w, page(3, ""))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p := New(Options{HTTPClient: server.Client()})
	def := source.Definition{URL: server.URL + "/first", MaxPages: 2}
	count := 0
	err := p.Scan(context.Background(), def, func(e source.Entry) error { count++; return nil })
	if !errors.Is(err, source.ErrPartialScan) || count != 2 {
		t.Fatalf("ограниченный обход: %d %v", count, err)
	}
	mu.Lock()
	third, never := hits["/third"], hits["/never"]
	mu.Unlock()
	if third != 0 || never != 0 {
		t.Fatal("обработчик вышел за разрешённую последовательность")
	}
	def.MaxPages = 3
	count = 0
	if err := p.Scan(context.Background(), def, func(e source.Entry) error { count++; return nil }); err != nil || count != 3 {
		t.Fatalf("полная последовательность: %d %v", count, err)
	}
}

func TestOpenSearchDescriptionAndQueryEncoding(t *testing.T) {
	querySeen := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog":
			io.WriteString(w, `<feed xmlns="http://www.w3.org/2005/Atom"><link rel="search" href="/search.xml" type="application/opensearchdescription+xml"/></feed>`)
		case "/search.xml":
			io.WriteString(w, `<OpenSearchDescription xmlns="http://a9.com/-/spec/opensearch/1.1/"><Url type="application/atom+xml" template="/query?q={searchTerms}&amp;count={count?}"/></OpenSearchDescription>`)
		case "/query":
			querySeen <- r.URL.Query().Get("q")
			io.WriteString(w, page(7, ""))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p := New(Options{HTTPClient: server.Client()})
	feed, err := p.Search(context.Background(), source.Definition{URL: server.URL + "/catalog"}, "русский + Go", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := <-querySeen; got != "русский + Go" {
		t.Fatalf("запрос искажён: %q", got)
	}
	if len(feed.Entries) != 1 {
		t.Fatal("результаты поиска потеряны")
	}
}

func TestSearchRanksMatchingMetadataAndRetriesOnlyAnEmptyResult(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	defer cancel()
	var mu sync.Mutex
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/catalog" {
			io.WriteString(w, `<feed xmlns="http://www.w3.org/2005/Atom"><link rel="search" href="/query?q={searchTerms}" type="application/atom+xml"/></feed>`)
			return
		}
		query := r.URL.Query().Get("q")
		mu.Lock()
		queries = append(queries, query)
		mu.Unlock()
		io.WriteString(w, `<feed xmlns="http://www.w3.org/2005/Atom">`)
		var titles []string
		switch query {
		case "Comet":
			titles = []string{"Comat", "Cometland", "The Comet Observatory", "Comet"}
		case "comet":
			titles = []string{"Comet"}
		case "и проснётс":
			titles = []string{"И проснётся"}
		case "нёт":
			cancel()
		}
		for i, title := range titles {
			fmt.Fprintf(w, `<entry><id>%d</id><title>%s</title><link rel="http://opds-spec.org/acquisition" href="/%d.epub" type="application/epub+zip"/></entry>`, i, title, i)
		}
		io.WriteString(w, `</feed>`)
	}))
	defer server.Close()
	p := New(Options{HTTPClient: server.Client()})
	def := source.Definition{URL: server.URL + "/catalog"}
	for _, tc := range []struct {
		query  string
		titles []string
	}{
		{"Comet", []string{"The Comet Observatory", "Comet", "Cometland", "Comat"}},
		{"И проснетс", []string{"И проснётся"}},
		{"сщьуе", []string{"Comet"}},
		{"Co", nil},
		{"Unknown", nil},
	} {
		result, err := p.Search(t.Context(), def, tc.query, "")
		if err != nil {
			t.Fatal(err)
		}
		var titles []string
		for _, entry := range result.Entries {
			titles = append(titles, entry.Metadata.Title)
		}
		if !slices.Equal(titles, tc.titles) {
			t.Errorf("поиск %q: %v, ожидалось %v", tc.query, titles, tc.titles)
		}
	}
	if _, err := p.Search(canceled, def, "нет", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("отменённый поиск: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if expected := []string{"Comet", "И проснетс", "и проснётс", "сщьуе", "сщьуё", "comet", "Co", "Unknown", "гтлтщцт", "нет", "нёт"}; !slices.Equal(queries, expected) {
		t.Fatalf("запросы %v, ожидалось %v", queries, expected)
	}
}

func TestFlibustaNavigationAndAcquisition(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/opds":
			io.WriteString(w, `<feed xmlns="http://www.w3.org/2005/Atom"><title>Каталог Флибусты</title>
<link rel="search" href="/opds-opensearch.xml" type="application/opensearchdescription+xml"/>
<link rel="search" href="/opds/search?searchTerm={searchTerms}" type="application/atom+xml"/>
<link rel="self" href="/opds" type="application/atom+xml"/>
<entry><title>Новинки</title><content>Книги за неделю</content><link href="/opds/new" rel="http://opds-spec.org/sort/new" type="application/atom+xml;profile=opds-catalog"/><link href="/opds/new" type="application/atom+xml;profile=opds-catalog"/></entry>
</feed>`)
		case "/opds/search":
			if got := r.URL.Query().Get("searchTerm"); got != "Книги + автор" {
				t.Errorf("искажён запрос: %q", got)
			}
			io.WriteString(w, `<feed xmlns="http://www.w3.org/2005/Atom"><title>Результат поиска</title>
<entry><title>Поиск книг</title><link href="/opds/books" type="application/atom+xml"/><link href="/image.jpg" type="image/jpeg" rel="http://opds-spec.org/image"/></entry>
</feed>`)
		case "/opds/books":
			io.WriteString(w, `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:dc="http://purl.org/dc/terms/"><title>Книги</title><link href="/opds/books?page=2" rel="next"/>
<entry><title>Полная книга</title><dc:issued>2021</dc:issued><link href="/b/1/html/opds" type="application/html+zip" rel="http://opds-spec.org/acquisition/open-access"/><link href="/b/1/fb2/opds" type="application/fb2+zip" rel="http://opds-spec.org/acquisition/open-access"/><link href="/b/1/txt/opds" type="application/txt+zip" rel="http://opds-spec.org/acquisition"/><link href="/b/1/sample.pdf" type="application/pdf" rel="http://opds-spec.org/acquisition/sample"/></entry>
</feed>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p := New(Options{HTTPClient: server.Client()})
	def := source.Definition{URL: server.URL + "/opds"}
	root, err := p.Browse(t.Context(), def, "")
	if err != nil || len(root.Links) != 2 {
		t.Fatalf("начальная страница должна содержать один поиск и одни новинки: %+v %v", root, err)
	}
	search, err := p.Search(t.Context(), def, "Книги + автор", "")
	if err != nil || len(search.Links) != 1 || search.Links[0].Title != "Поиск книг" {
		t.Fatalf("навигация результатов поиска потеряна: %+v %v", search, err)
	}
	books, err := p.Browse(t.Context(), def, search.Links[0].URL)
	if err != nil || len(books.Entries) != 1 || books.Next != server.URL+"/opds/books?page=2" {
		t.Fatalf("результаты и переход страницы: %+v %v", books, err)
	}
	item := books.Entries[0]
	if item.Format != "fb2" || item.Location.URL != server.URL+"/b/1/fb2/opds" || item.Metadata.Year != "2021" {
		t.Fatalf("неверный выбор файла и метаданных: %+v", item)
	}
}

func TestMalformedAndBoundedHTTP(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/large":
			io.WriteString(w, strings.Repeat("x", 1000))
		case "/html":
			io.WriteString(w, "<html>Not OPDS</html>")
		case "/slow":
			<-r.Context().Done()
		default:
			http.Error(w, "missing", http.StatusNotFound)
		}
	}))
	defer server.Close()
	p := New(Options{HTTPClient: server.Client(), MaxFeedBytes: 100, Timeout: 100 * time.Millisecond})
	if _, err := p.Browse(context.Background(), source.Definition{URL: server.URL + "/large"}, ""); !errors.Is(err, source.ErrLimitExceeded) {
		t.Fatalf("размер: %v", err)
	}
	for _, path := range []string{"/html", "/missing"} {
		if _, err := p.Browse(context.Background(), source.Definition{URL: server.URL + path}, ""); err == nil {
			t.Fatalf("ошибочная страница принята: %s", path)
		}
	}
	if _, err := p.Browse(context.Background(), source.Definition{URL: server.URL + "/slow"}, ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ограничение времени: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.Browse(ctx, source.Definition{URL: server.URL}, ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestFlibustaModesFindTitleAndFullName(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		io.WriteString(w, `<feed xmlns="http://www.w3.org/2005/Atom"><title>Результат поиска</title>`)
		switch query.Get("searchType") {
		case "authors":
			if query.Get("searchTerm") == "стивен" {
				io.WriteString(w, `<entry><title>Кинг Стивен</title><link href="/opds/author/5803" type="application/atom+xml"/></entry>
<entry><title>Стивен Ален</title><link href="/opds/author/42" type="application/atom+xml"/></entry>
<link rel="next" href="/opds/search?pageNumber=1"/>`)
			}
		case "books":
			if query.Get("searchTerm") == "Сияние" {
				io.WriteString(w, `<entry><title>Сияние</title><link href="/b/1/fb2/opds" type="application/fb2+zip"
rel="http://opds-spec.org/acquisition/open-access"/></entry>`)
			}
		}
		io.WriteString(w, `</feed>`)
	}))
	defer server.Close()
	p := New(Options{HTTPClient: server.Client()})
	def := source.Definition{URL: server.URL + "/opds"}
	for _, term := range []string{"Кинг Стивен", "Стивен Кинг"} {
		address, err := ExpandSearch(server.URL+"/opds/search?searchTerm={searchTerms}", term)
		if err != nil {
			t.Fatal(err)
		}
		feed, err := p.searchFlibusta(t.Context(), def, address, term, "authors")
		if err != nil || len(feed.Links) != 1 || feed.Links[0].Title != "Кинг Стивен" || feed.Next != "" {
			t.Fatalf("поиск автора %q: %+v, %v", term, feed, err)
		}
	}
	feed, err := p.searchFlibusta(t.Context(), def, server.URL+"/opds/search?searchTerm=%D0%A1%D0%B8%D1%8F%D0%BD%D0%B8%D0%B5", "Сияние", "books")
	if err != nil || len(feed.Entries) != 1 || feed.Entries[0].Metadata.Title != "Сияние" {
		t.Fatalf("поиск книги: %+v, %v", feed, err)
	}
}

func TestExpandSearchRejectsUnknownMandatoryParameter(t *testing.T) {
	if _, err := ExpandSearch("https://example.org/?q={searchTerms}&x={unknown}", "x"); err == nil {
		t.Fatal("принят неизвестный обязательный параметр")
	}
	if _, err := ExpandSearch("https://name:password@example.org/?q={searchTerms}", "x"); err == nil {
		t.Fatal("приняты учётные данные URL")
	}
	if _, err := ExpandSearch("https://example.org/?q=static", "x"); err == nil {
		t.Fatal("принят шаблон без запроса")
	}
}
