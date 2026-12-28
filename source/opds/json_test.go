package opds

import (
	"context"
	"errors"
	"io"
	"libreshelf/source"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const jsonBook = `{
    "metadata":{
        "identifier":"urn:isbn:111","title":{"en":"Snow","ru":"Снег"},
        "author":[{"name":{"ru":"Анна"}},"Алексей"],"language":["RU"],
        "subject":["проза",{"name":"Путешествия"}],
        "description":"<p>Зимняя &amp; летняя</p>","belongsTo":{"series":[{"name":"Тайга","position":1.5}]},
        "publisher":{"name":"Издатель"},"published":"2026-01-01"
    },
    "links":[
        {"rel":"http://opds-spec.org/acquisition","href":"download/trial.epub","properties":{"price":{"currency":"RUB","value":5}}},
        {"rel":"http://opds-spec.org/acquisition","href":"download/locked.epub","properties":{"indirectAcquisition":[]}},
        {"rel":"http://opds-spec.org/acquisition","href":"download/drm.epub","properties":{"encrypted":{}}},
        {"rel":"http://opds-spec.org/acquisition","href":"https://user:secret@example.invalid/book.epub"},
        {"rel":["http://opds-spec.org/acquisition"],"href":"download/other.epub","type":"application/epub+zip"},
        {"rel":["http://opds-spec.org/acquisition/open-access"],"href":"download/original","type":"text/plain","length":6}
    ],
    "images":[{"href":"covers/1.jpg","type":"image/jpeg"},{"href":"data:image/png,unsupported"}]
}`

func TestJSONCatalogSearchNavigateAndAcquire(t *testing.T) {
	const query = "Снег + лес & тишина"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			http.Redirect(w, r, "/opds/v2", http.StatusFound)
		case "/opds/v2":
			if !strings.Contains(r.Header.Get("Accept"), "application/opds+json") {
				t.Error("не запрошен OPDS JSON")
			}
			w.Header().Set("Content-Type", "application/opds+json")
			if r.URL.Query().Has("q") {
				if r.URL.Query().Get("q") != query || len(r.URL.Query()) != 1 {
					t.Error("искажён поисковый запрос")
				}
				io.WriteString(w, `{"metadata":{"title":"Поиск"},"publications":[`+jsonBook+`]}`)
			} else if r.URL.Query().Has("offset") {
				io.WriteString(w, `{"metadata":{"title":"Книги"},"publications":[]}`)
			} else {
				io.WriteString(w, `{
                   "metadata":{"title":{"en":"Library","ru":"Полка"}},
                   "links":[{"rel":"self","href":"/opds/v2"},{"rel":["search"],"href":"{?q,lang}","templated":true,"type":"application/opds+json"},
                       {"rel":"next","href":"?offset=1","type":"application/opds+json"}],
                   "navigation":[{"href":"v2/authors","title":"Авторы","type":"application/opds+json"},
                       {"href":"v2/books/id","title":"Снег","type":"application/opds-publication+json"}],
                   "facets":[{"metadata":{"title":"Жанры"},"links":[{"title":"Романы","href":"?genre=novel"}]}],
                   "groups":[{"metadata":{"title":"Новое"},"publications":[`+jsonBook+`],"links":[{"rel":"next","href":"?group=1"}]}]
                }`)
			}
		case "/opds/v2/books/id":
			w.Header().Set("Content-Type", "application/opds-publication+json")
			io.WriteString(w, jsonBook)
		case "/opds/download/original":
			io.WriteString(w, "sample")
		default:
			t.Errorf("лишний переход %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p := New(Options{HTTPClient: srv.Client()})
	def := source.Definition{ID: "test", Kind: "opds", MaxPages: 2, URL: srv.URL + "/start"}
	feed, err := p.Browse(t.Context(), def, "")
	if err != nil {
		t.Fatal(err)
	}
	if feed.Title != "Полка" || feed.Next != srv.URL+"/opds/v2?offset=1" || len(feed.Entries) != 1 || len(feed.Links) != 5 {
		t.Fatalf("неверная структура каталога: %+v", feed)
	}
	if !slices.ContainsFunc(feed.Links, func(l source.Link) bool {
		return l.Title == "Жанры · Романы" && l.URL == srv.URL+"/opds/v2?genre=novel"
	}) {
		t.Fatal("потерян фильтр")
	}
	b := feed.Entries[0]
	if b.Metadata.Title != "Снег" || b.Key != "id:urn:isbn:111" || b.Format != "txt" ||
		b.Metadata.Language != "ru" || b.Metadata.Publisher != "Издатель" || b.Metadata.Year != "2026" ||
		b.Metadata.Series != "Тайга" || b.Metadata.SeriesNumber != "1.5" || b.Metadata.SeriesIndex != 1.5 ||
		b.Metadata.Description != "Зимняя & летняя" || !slices.Equal(b.Metadata.Authors, []string{"Анна", "Алексей"}) ||
		!slices.Equal(b.Metadata.Genres, []string{"проза", "Путешествия"}) ||
		b.Size != 6 || b.Location.URL != srv.URL+"/opds/download/original" || len(b.Links) != 3 ||
		b.Links[2].URL != srv.URL+"/opds/covers/1.jpg" || b.Links[2].Format != "" {
		t.Fatalf("неверная публикация: %+v", b)
	}
	single, err := p.Browse(t.Context(), def, "/opds/v2/books/id")
	if err != nil || len(single.Entries) != 1 || single.Entries[0].Key != b.Key {
		t.Fatalf("карточка книги: %v", err)
	}
	result, err := p.Search(t.Context(), def, query, "")
	if err != nil || len(result.Entries) != 1 {
		t.Fatalf("поиск: %v", err)
	}
	var scanned int
	if err := p.Scan(t.Context(), def, func(item source.Entry) error { scanned++; return nil }); err != nil || scanned != 1 {
		t.Fatalf("переход по next: %d, %v", scanned, err)
	}
	resolver := source.NewResolver(source.ResolveOptions{HTTPClient: srv.Client()})
	defer resolver.Close()
	reader, err := resolver.Open(t.Context(), b.Location)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil || string(data) != "sample" {
		t.Fatal("неверный файл")
	}
}

func TestJSONLimitsAndTemplate(t *testing.T) {
	p := New(Options{MaxEntries: 1})
	decode := func(ctx context.Context, data string) error {
		_, err := p.decodeFeed(ctx, source.Definition{}, "https://library.example/opds", []byte(data))
		return err
	}
	for _, bad := range []string{
		`{}`, `{"metadata":{},"publications":[]}`, `{"metadata":{"title":"x"},"navigation":{}}`,
		`{"metadata":{"title":"x"},"navigation":[]}{}`, `{"metadata":{"title":"x","title":"y"},"navigation":[]}`,
	} {
		if decode(t.Context(), bad) == nil {
			t.Errorf("принят некорректный OPDS %q", bad)
		}
	}
	for _, tooLarge := range []string{
		`{"metadata":{"title":"x"},"publications":[` + jsonBook + "," + jsonBook + `]}`,
		`{"nested":` + strings.Repeat("[", 48) + "0" + strings.Repeat("]", 48) + "}",
	} {
		if !errors.Is(decode(t.Context(), tooLarge), source.ErrLimitExceeded) {
			t.Error("не сработал лимит JSON")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(decode(ctx, jsonBook), context.Canceled) {
		t.Fatal("не обработана отмена")
	}
	for template, want := range map[string]string{
		"/find{?query,language}":      "/find?query=A%20%26%20B",
		"/find?group=1{&searchTerms}": "/find?group=1&searchTerms=A%20%26%20B",
		"/find?q={q}":                 "/find?q=A%20%26%20B",
	} {
		const host = "https://library.example"
		if got, err := ExpandSearch(host+template, "A & B"); err != nil || got != host+want {
			t.Errorf("%s → %s, %v", template, got, err)
		}
	}
}
