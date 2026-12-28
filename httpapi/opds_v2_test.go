package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/source"
	"libreshelf/source/opds"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type testOPDSClient struct {
	server   *httptest.Server
	password string
}

func (c testOPDSClient) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme+"://"+r.URL.Host != c.server.URL || !strings.HasPrefix(r.URL.Path, "/opds/") {
		return nil, errors.New("внешний запрос из тестовой библиотеки")
	}
	req := r.Clone(r.Context())
	req.SetBasicAuth(opdsUsername, c.password)
	return c.server.Client().Transport.RoundTrip(req)
}

func testOPDS2RoundTrip(t *testing.T, server *httptest.Server, password, title, original string) {
	t.Helper()
	testOPDSLocales(t, server, password)
	client := &http.Client{Transport: testOPDSClient{server, password}}
	provider := opds.New(opds.Options{HTTPClient: client})
	def := source.Definition{ID: "fixture", Kind: "opds", URL: server.URL + opds2Path}
	root, err := provider.Browse(t.Context(), def, "")
	if err != nil || len(root.Entries) != opds2Size || root.Next == "" {
		t.Fatalf("клиент не прочитал главную OPDS 2.0: %v", err)
	}
	feed, err := provider.Search(t.Context(), def, "Лесной", "")
	if err != nil || len(feed.Entries) != 1 {
		t.Fatalf("поиск в собственной публикации: %v", err)
	}
	item := feed.Entries[0]
	m := item.Metadata
	if m.Title != title || m.Series != "Острова & снег" || m.SeriesIndex != 2 || len(m.Genres) != 1 || m.Genres[0] != "sf_fantasy" || item.Format != "fb2" {
		t.Fatal("искажены метаданные OPDS 2.0")
	}
	resolver := source.NewResolver(source.ResolveOptions{HTTPClient: client})
	defer resolver.Close()
	stream, err := resolver.Open(t.Context(), item.Location)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	body, err := io.ReadAll(stream)
	if err != nil || string(body) != original {
		t.Fatal("OPDS-клиент получил неверный файл")
	}
}

func testOPDS2(t *testing.T, request func(string, string, string, string, string, int) (http.Header, []byte), owner, password, folder, title, embedded string) {
	t.Helper()
	get := func(path, media string, result any) {
		t.Helper()
		header, body := request("GET", path, "", "", password, http.StatusOK)
		if header.Get("Content-Type") != media || header.Get("Cache-Control") != "private, no-store" {
			t.Fatalf("OPDS 2: неверные заголовки %v", header)
		}
		for _, fragment := range []string{password, folder, "Неопубликованный автор", "Чужая библиотека", "Личная книга", "excluded", "Явно утраченная", "source_id", "location", "position_base"} {
			if bytes.Contains(body, []byte(fragment)) {
				t.Fatalf("ответ %s содержит закрытые данные", path)
			}
		}
		if err := json.Unmarshal(body, result); err != nil {
			t.Fatal(err)
		}
	}
	feed := func(path string) opds2Catalog {
		t.Helper()
		var data opds2Catalog
		get(path, opds2FeedType, &data)
		if data.Metadata["title"] == nil || len(data.Navigation)+len(data.Publications) == 0 {
			t.Fatalf("нет заголовка или коллекции: %s", path)
		}
		return data
	}
	link := func(links []opds2Link, rel string) opds2Link {
		t.Helper()
		for _, item := range links {
			if item.Rel == rel && strings.HasPrefix(item.Href, "/opds") {
				return item
			}
		}
		t.Fatalf("нет ссылки %s", rel)
		return opds2Link{}
	}
	request("GET", opds2Path, "", "", "", http.StatusUnauthorized)
	request("GET", opds2Path, "", owner, "", http.StatusUnauthorized)
	request("GET", opds2Path+"/genres", "", "", "other", http.StatusUnauthorized)
	for _, invalid := range []string{"?offset=-1", "?offset=10000020", "?offset=1", "?query=1&query=2", "?query=" + strings.Repeat("a", 513), "?sort=wrong", "?source_id=excluded", "?query=1&q=2", "?q=%ff"} {
		request("GET", opds2Path+invalid, "", "", password, http.StatusBadRequest)
	}
	root := feed(opds2Path)
	if len(root.Publications) != opds2Size || len(root.Navigation) != 3 || len(root.Facets) != 1 || link(root.Links, "self").Href != opds2Path {
		t.Fatal("неверная первая страница OPDS 2")
	}
	second := feed(link(root.Links, "next").Href)
	if link(second.Links, "previous").Href != opds2Path || second.Metadata["currentPage"] != float64(2) {
		t.Fatal("переход на вторую страницу")
	}
	search := link(root.Links, "search")
	if !search.Templated || search.Href != "/opds/v2{?query}" {
		t.Fatal("нет шаблона поиска")
	}
	result := feed(opds2Path + "?query=" + url.QueryEscape("Лесной"))
	if len(result.Publications) != 1 {
		t.Fatal("поиск OPDS 2")
	}
	if len(feed(opds2Path+"?query="+url.QueryEscape("утраченная")).Publications) != 0 {
		t.Fatal("утраченный файл доступен")
	}
	for _, section := range root.Navigation {
		shelf := feed(section.Href)
		if len(shelf.Navigation) != 1 || shelf.Navigation[0].Title == "" || shelf.Navigation[0].Properties["numberOfItems"] != 1 {
			t.Fatalf("неправильные разделы %s: %+v", section.Href, shelf.Navigation)
		}
		listing := feed(shelf.Navigation[0].Href)
		if len(listing.Publications) != 1 || listing.Publications[0].Metadata["title"] != title || !strings.Contains(link(listing.Links, "search").Href, "{&query}") {
			t.Fatalf("некорректный фильтр %s", section.Href)
		}
	}
	if genres := feed(opds2Path + "/genres?query=" + url.QueryEscape("фэн")); len(genres.Navigation) != 1 || !strings.Contains(genres.Navigation[0].Href, "sf_fantasy") {
		t.Fatal("поиск жанра по русской подписи")
	}
	self := link(result.Publications[0].Links, "self")
	if self.Type != opds2BookType {
		t.Fatal("неверный тип карточки")
	}
	request("GET", self.Href, "", "", "", http.StatusUnauthorized)
	var card opds2Publication
	get(self.Href, opds2BookType, &card)
	if card.Metadata["title"] != title || card.Metadata["language"] != "ru" || card.Metadata["description"] != "Здесь был лес." ||
		card.Metadata["belongsTo"] == nil || card.Metadata["subject"] == nil || card.Metadata["author"] == nil || card.Metadata["publisher"] != "Пример" ||
		len(card.Images) != 1 || card.Images[0].Type != "image/png" {
		t.Fatal("неполная карточка OPDS 2")
	}
	request("GET", card.Images[0].Href, "", "", password, http.StatusOK)
	acquisition := link(card.Links, "http://opds-spec.org/acquisition")
	if acquisition.Type != opdsFormats["fb2"] {
		t.Fatal("неверный формат книги")
	}
	if _, data := request("GET", acquisition.Href, "", "", password, http.StatusOK); string(data) != embedded {
		t.Fatal("скачан неверный файл")
	}
}

func TestOPDS2LanguageAndMetadataLimits(t *testing.T) {
	for lang, want := range map[string]int{"ru-RU": 0, "en-GB": 1, "kk-KZ": 2} {
		r := httptest.NewRequest("GET", opds2Path, nil)
		r.Header.Set("Accept-Language", lang)
		index := int(opdsRequestLanguage(r))
		if index != want {
			t.Fatalf("неверный язык: %s", lang)
		}
	}
	if opdsText("Кириллица", 8) != "Ки…" {
		t.Fatal("отрезана часть кодовой точки")
	}
}

func TestOPDS2PublicationRequiresCompleteDate(t *testing.T) {
	for _, tc := range []struct{ year, want string }{
		{"1967", ""}, {"1967-11", ""}, {"1967-02-29", ""}, {"0000-01-01", ""},
		{"1968-02-29", "1968-02-29"}, {" 1967-11-30 ", "1967-11-30"},
		{"1967-11-30T03:15:22+03:00", "1967-11-30T03:15:22+03:00"},
		{"1967-11-30T03:15:22", ""}, {"1967-11-30T03:15:22+24:00", ""},
	} {
		record := catalog.Record{ID: "fixture", Format: "fb2", Metadata: book.Metadata{Title: "Пример", Year: tc.year}}
		pub := (opds2Locale{}).publication(opdsScope{}, record, true)
		got, ok := pub.Metadata["published"]
		if ok != (tc.want != "") || ok && got != tc.want {
			t.Errorf("year=%q: published=%v, want %q", tc.year, got, tc.want)
		}
	}
}

// Test the public endpoints after publication, including errors before authentication.
func testOPDSLocales(t *testing.T, server *httptest.Server, password string) {
	t.Helper()
	for _, tc := range []struct{ locale, authors, search, params, auth string }{
		{"", "Авторы", "Search the Foliowake catalogue", "Некорректные параметры каталога OPDS", "Требуется пароль OPDS"},
		{"ru-RU", "Авторы", "Поиск по каталогу Foliowake", "Некорректные параметры каталога OPDS", "Требуется пароль OPDS"},
		{"en-GB", "Authors", "Search the Foliowake catalogue", "Invalid OPDS catalogue parameters", "OPDS password required"},
		{"kk-KZ, ru;q=0.7", "Авторлар", "Foliowake каталогынан іздеу", "OPDS каталогының параметрлері қате", "OPDS құпиясөзі қажет"},
	} {
		get := func(path string, code int, want ...string) {
			t.Helper()
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.locale != "" {
				req.Header.Set("Accept-Language", tc.locale)
			}
			if code != http.StatusUnauthorized {
				req.SetBasicAuth(opdsUsername, password)
			}
			resp, err := server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			vary := strings.Join(resp.Header.Values("Vary"), ",")
			if err != nil || resp.StatusCode != code || !strings.Contains(vary, "Accept-Language") || !strings.Contains(vary, "Authorization") {
				t.Fatalf("OPDS %s %q: HTTP %d, Vary %q, %v", path, tc.locale, resp.StatusCode, vary, err)
			}
			for _, s := range want {
				if !bytes.Contains(body, []byte(s)) {
					t.Fatalf("OPDS %s %q: missing %q", path, tc.locale, s)
				}
			}
		}
		get(opdsSearchPath, http.StatusOK, tc.search, opdsPath+"?q={searchTerms}")
		get(opds2Path, http.StatusOK, tc.authors, opds2Path+"{?query}")
		for _, path := range []string{opdsPath, opds2Path} {
			get(path, http.StatusUnauthorized, tc.auth)
			get(path+"?offset=-1", http.StatusBadRequest, tc.params)
		}
	}
}
