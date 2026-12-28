// Package opds реализует ограниченную навигацию по OPDS 1.2, OPDS 2.0 и OpenSearch.
package opds

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"libreshelf/book"
	"libreshelf/source"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Options ограничивает размер страницы, число публикаций и последовательных переходов next.
type Options struct {
	HTTPClient   *http.Client
	Timeout      time.Duration
	MaxFeedBytes int64
	MaxEntries   int
	MaxPages     int
}

// Provider предоставляет постраничный просмотр; дерево навигации автоматически не обходится.
type Provider struct {
	opts   Options
	client *http.Client
}

// New создаёт обработчик OPDS с ограниченным временем сетевого запроса.
func New(options ...Options) *Provider {
	var opts Options
	if len(options) != 0 {
		opts = options[0]
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 20 * time.Second
	}
	if opts.MaxFeedBytes <= 0 {
		opts.MaxFeedBytes = 4 << 20
	}
	if opts.MaxEntries <= 0 {
		opts.MaxEntries = 10000
	}
	if opts.MaxPages <= 0 {
		opts.MaxPages = 50
	}
	return &Provider{opts: opts, client: source.NewHTTPClient(opts.HTTPClient, opts.Timeout)}
}

// Kind возвращает тип конфигурации.
func (p *Provider) Kind() string { return "opds" }

// Browse загружает одну страницу и разрешает относительные ссылки относительно конечного URL.
func (p *Provider) Browse(ctx context.Context, def source.Definition, address string) (source.Feed, error) {
	if err := ctx.Err(); err != nil {
		return source.Feed{}, err
	}
	if address == "" {
		address = def.URL
	}
	if !strings.Contains(address, "://") {
		base, err := source.ValidateHTTPURL(def.URL)
		if err != nil {
			return source.Feed{}, err
		}
		rel, err := url.Parse(address)
		if err != nil {
			return source.Feed{}, fmt.Errorf("некорректная ссылка OPDS")
		}
		address = base.ResolveReference(rel).String()
	}
	body, finalURL, err := p.fetch(ctx, address)
	if err != nil {
		return source.Feed{}, err
	}
	return p.decodeFeed(ctx, def, finalURL, body)
}

// Scan обходит только последовательность next в заданном пределе; навигационные разделы не обходятся.
func (p *Provider) Scan(ctx context.Context, def source.Definition, yield func(source.Entry) error) error {
	if yield == nil {
		return fmt.Errorf("не задан приёмник записей")
	}
	pages := def.MaxPages
	if pages <= 0 {
		pages = 1
	}
	if pages > p.opts.MaxPages {
		return fmt.Errorf("предел страниц OPDS %d: %w", p.opts.MaxPages, source.ErrLimitExceeded)
	}
	current := def.URL
	seen := make(map[string]bool, pages)
	for i := 0; i < pages; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if seen[current] {
			return fmt.Errorf("обнаружен цикл страниц OPDS")
		}
		seen[current] = true
		feed, err := p.Browse(ctx, def, current)
		if err != nil {
			return err
		}
		for _, entry := range feed.Entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.Location.URL == "" {
				continue
			}
			if err := yield(entry); err != nil {
				return err
			}
		}
		if feed.Next == "" {
			return ctx.Err()
		}
		current = feed.Next
	}
	return source.ErrPartialScan
}

func (p *Provider) fetch(ctx context.Context, address string) ([]byte, string, error) {
	u, err := source.RequestHTTPURL(ctx, address)
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "application/opds+json, application/opds-publication+json, application/atom+xml, application/opensearchdescription+xml, application/xml;q=0.8, application/json;q=0.8")
	req.Header.Set("User-Agent", "LibreShelf/0.1")
	res, err := p.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return nil, "", fmt.Errorf("каталог требует входа в учётную запись (HTTP 401)")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, "", fmt.Errorf("каталог вернул HTTP %d", res.StatusCode)
	}
	if res.ContentLength > p.opts.MaxFeedBytes {
		return nil, "", source.ErrLimitExceeded
	}
	body, err := io.ReadAll(source.LimitReadCloser(ctx, res.Body, p.opts.MaxFeedBytes))
	if err != nil {
		return nil, "", err
	}
	return body, res.Request.URL.String(), nil
}

type atomText struct {
	Text  string `xml:",chardata"`
	Inner string `xml:",innerxml"`
	Type  string `xml:"type,attr"`
}
type atomLink struct {
	Href   string `xml:"href,attr"`
	Rel    string `xml:"rel,attr"`
	Type   string `xml:"type,attr"`
	Title  string `xml:"title,attr"`
	Length string `xml:"length,attr"`
	Base   string `xml:"http://www.w3.org/XML/1998/namespace base,attr"`
}
type atomEntry struct {
	ID      string `xml:"id"`
	Title   string `xml:"title"`
	Authors []struct {
		Name string `xml:"name"`
	} `xml:"author"`
	Categories []struct {
		Term  string `xml:"term,attr"`
		Label string `xml:"label,attr"`
	} `xml:"category"`
	Language    string     `xml:"language"`
	XMLLanguage string     `xml:"http://www.w3.org/XML/1998/namespace lang,attr"`
	Base        string     `xml:"http://www.w3.org/XML/1998/namespace base,attr"`
	Updated     string     `xml:"updated"`
	Publisher   string     `xml:"publisher"`
	Issued      string     `xml:"issued"`
	Identifier  []string   `xml:"identifier"`
	Format      string     `xml:"format"`
	Summary     atomText   `xml:"summary"`
	Content     atomText   `xml:"content"`
	Links       []atomLink `xml:"link"`
}

func (p *Provider) decodeFeed(ctx context.Context, def source.Definition, address string, body []byte) (source.Feed, error) {
	body = bytes.TrimSpace(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")))
	if len(body) > 0 && body[0] == '{' {
		return p.decodeJSON(ctx, def, address, body)
	}
	feed := source.Feed{URL: address}
	base, _ := source.ValidateHTTPURL(address)
	if isFlibusta(base) {
		feed.SearchModes = []string{"books", "authors"}
	}
	decoder := xml.NewDecoder(bytes.NewReader(body))
	var root xml.StartElement
	for {
		token, err := decoder.Token()
		if err != nil {
			return feed, fmt.Errorf("неверный Atom-каталог: %w", err)
		}
		if start, ok := token.(xml.StartElement); ok {
			root = start
			break
		}
	}
	if root.Name.Local != "feed" {
		return feed, fmt.Errorf("ожидался Atom feed, получен %s", root.Name.Local)
	}
	if root.Name.Space != "" && root.Name.Space != "http://www.w3.org/2005/Atom" {
		return feed, fmt.Errorf("неподдерживаемое пространство имён каталога")
	}
	for _, attr := range root.Attr {
		if attr.Name.Local == "base" && attr.Name.Space == "http://www.w3.org/XML/1998/namespace" {
			if u := resolve(base, attr.Value); u != nil {
				base = u
			}
		}
	}
	count := 0
	seen := make(map[string]bool)
	for {
		if err := ctx.Err(); err != nil {
			return feed, err
		}
		token, err := decoder.Token()
		if err != nil {
			return feed, fmt.Errorf("неверный Atom-каталог: %w", err)
		}
		switch elem := token.(type) {
		case xml.EndElement:
			if elem.Name == root.Name {
				return feed, nil
			}
		case xml.StartElement:
			switch elem.Name.Local {
			case "title":
				if err := decoder.DecodeElement(&feed.Title, &elem); err != nil {
					return feed, err
				}
			case "link":
				var raw atomLink
				if err := decoder.DecodeElement(&raw, &elem); err != nil {
					return feed, err
				}
				if link, ok := makeLink(raw, base, ""); ok {
					appendFeedLink(&feed, seen, link)
				}
			case "entry":
				count++
				if count > p.opts.MaxEntries {
					return feed, source.ErrLimitExceeded
				}
				var item atomEntry
				if err := decoder.DecodeElement(&item, &elem); err != nil {
					return feed, err
				}
				entry, links, acquired := convertEntry(def, item, base)
				if acquired {
					feed.Entries = append(feed.Entries, entry)
				} else {
					for _, link := range links {
						link.Description = entry.Metadata.Description
						appendFeedLink(&feed, seen, link)
					}
				}
			default:
				if err := decoder.Skip(); err != nil {
					return feed, err
				}
			}
		}
	}
}

func appendFeedLink(feed *source.Feed, seen map[string]bool, link source.Link) {
	if hasRel(link.Rel, "self") || (link.Type != "" && !catalogMedia(link.Type) && !hasRel(link.Rel, "search")) {
		return
	}
	key := link.URL
	if hasRel(link.Rel, "next") {
		feed.Next = link.URL
	}
	if hasRel(link.Rel, "search") {
		key = "search"
		if feed.Search == "" || hasSearchTerms(link.URL) {
			feed.Search = link.URL
			feed.SearchType = link.Type
		}
	}
	if !seen[key] {
		feed.Links = append(feed.Links, link)
		seen[key] = true
	}
}

func makeLink(raw atomLink, base *url.URL, title string) (source.Link, bool) {
	if raw.Base != "" {
		if u := resolve(base, raw.Base); u != nil {
			base = u
		}
	}
	u := resolve(base, raw.Href)
	if u == nil {
		return source.Link{}, false
	}
	if raw.Title != "" {
		title = raw.Title
	}
	rel := raw.Rel
	if rel == "" {
		rel = "alternate"
	}
	size, _ := strconv.ParseInt(raw.Length, 10, 64)
	return source.Link{Title: title, URL: u.String(), Rel: rel, Type: raw.Type, Size: max(0, size)}, true
}

func resolve(base *url.URL, href string) *url.URL {
	if href == "" {
		return nil
	}
	u, err := url.Parse(href)
	if err != nil {
		return nil
	}
	u = base.ResolveReference(u)
	if base.Scheme == "https" && u.Scheme == "http" && strings.EqualFold(base.Host, u.Host) {
		u.Scheme = "https"
	}
	if _, err := source.ValidateHTTPURL(u.String()); err != nil {
		return nil
	}
	return u
}

func hasRel(value, expected string) bool {
	for _, rel := range strings.Fields(value) {
		if rel == expected {
			return true
		}
	}
	return false
}

func acquisition(rel string) int {
	for _, part := range strings.Fields(rel) {
		switch strings.Replace(part, "https://opds-spec.org/", "http://opds-spec.org/", 1) {
		case "http://opds-spec.org/acquisition/open-access":
			return 3
		case "http://opds-spec.org/acquisition":
			return 2
		case "http://opds-spec.org/acquisition/sample":
			return 1
		}
	}
	return 0
}

func convertEntry(def source.Definition, raw atomEntry, base *url.URL) (source.Entry, []source.Link, bool) {
	if raw.Base != "" {
		if u := resolve(base, raw.Base); u != nil {
			base = u
		}
	}
	entry := source.Entry{SourceID: source.SourceID(def, "opds"), Availability: "remote"}
	entry.Metadata = book.Metadata{Title: strings.TrimSpace(raw.Title), Language: strings.ToLower(strings.TrimSpace(raw.Language)), Publisher: raw.Publisher}
	if year := strings.TrimSpace(raw.Issued); len(year) >= 4 {
		if _, err := strconv.Atoi(year[:4]); err == nil {
			entry.Metadata.Year = year[:4]
		}
	}
	for _, identifier := range raw.Identifier {
		if isbn, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(identifier)), "urn:isbn:"); ok {
			entry.Metadata.ISBN = strings.ToUpper(isbn)
			break
		}
	}
	if entry.Metadata.Language == "" {
		entry.Metadata.Language = strings.ToLower(raw.XMLLanguage)
	}
	for _, author := range raw.Authors {
		if name := strings.TrimSpace(author.Name); name != "" {
			entry.Metadata.Authors = append(entry.Metadata.Authors, name)
		}
	}
	for _, genre := range raw.Categories {
		name := genre.Term
		if name == "" {
			name = genre.Label
		}
		if name != "" {
			entry.Metadata.Genres = append(entry.Metadata.Genres, name)
		}
	}
	entry.Metadata.Description = atomPlain(raw.Summary)
	if entry.Metadata.Description == "" {
		entry.Metadata.Description = atomPlain(raw.Content)
	}
	if t, err := time.Parse(time.RFC3339, raw.Updated); err == nil {
		entry.Modified = t.Unix()
	}
	best := 0
	publication := false
	for _, rawLink := range raw.Links {
		link, ok := makeLink(rawLink, base, raw.Title)
		if !ok {
			continue
		}
		priority := acquisition(link.Rel)
		publication = publication || priority > 0
		if priority >= 2 {
			link.Format = formatFor(link.Type, link.URL)
			if link.Format == "" && (link.Type == "" || link.Type == "application/zip" || link.Type == "application/octet-stream") {
				link.Format = readableFormat(source.NormalizeFormat(raw.Format))
			}
		}
		entry.Links = append(entry.Links, link)
		if link.Format != "" && priority > best {
			best = priority
			entry.Location.URL = link.URL
			entry.Format = link.Format
			entry.Size = link.Size
		}
	}
	if raw.ID != "" {
		entry.Key = "id:" + raw.ID
	} else {
		entry.Key = "url:" + source.StableKey(entry.Location.URL)
	}
	return entry, entry.Links, publication
}

func formatFor(mime, address string) string {
	u, err := url.Parse(address)
	if err == nil && readableFormat(source.NormalizeFormat(path.Ext(u.Path))) == "azw3" {
		return "azw3"
	}
	mime = strings.ToLower(strings.TrimSpace(strings.Split(mime, ";")[0]))
	switch mime {
	case "application/epub+zip":
		return "epub"
	case "application/x-mobipocket-ebook", "application/x-mobipocket-ebook+zip", "application/vnd.amazon.ebook":
		return "mobi"
	case "application/fb2+xml", "application/x-fictionbook+xml", "application/fb2+zip":
		return "fb2"
	case "application/vnd.comicbook-rar", "application/x-cbr":
		return "cbr"
	case "application/vnd.comicbook+zip", "application/x-cbz":
		return "cbz"
	case "application/pdf":
		return "pdf"
	case "text/plain", "application/txt+zip":
		return "txt"
	}
	if err != nil {
		return ""
	}
	return readableFormat(source.NormalizeFormat(path.Ext(u.Path)))
}

func readableFormat(format string) string {
	switch format {
	case "fb2", "epub", "pdf", "txt", "cbr", "cbz":
		return format
	case "mobi", "azw", "prc":
		return "mobi"
	case "azw3", "kf8":
		return "azw3"
	}
	return ""
}

var tags = regexp.MustCompile(`<[^>]*>`)

func atomPlain(text atomText) string {
	value := text.Text
	if value == "" {
		value = text.Inner
	}
	if text.Type == "html" || text.Type == "xhtml" || strings.Contains(value, "<") {
		value = tags.ReplaceAllString(html.UnescapeString(value), " ")
	}
	return strings.Join(strings.Fields(html.UnescapeString(value)), " ")
}

// Search использует шаблон rel=search либо документ OpenSearch, не обходя разделы каталога.
func (p *Provider) Search(ctx context.Context, def source.Definition, query, mode string) (source.Feed, error) {
	query = strings.TrimSpace(query)
	if query == "" || utf8.RuneCountInString(query) > 256 {
		return source.Feed{}, fmt.Errorf("введите поисковый запрос длиной от 1 до 256 символов")
	}
	ctx, cancel := context.WithTimeout(ctx, p.opts.Timeout)
	defer cancel()
	feed, err := p.Browse(ctx, def, def.URL)
	if err != nil {
		return source.Feed{}, err
	}
	if feed.Search == "" {
		return source.Feed{}, fmt.Errorf("каталог не объявляет поиск")
	}
	template := feed.Search
	if strings.Contains(strings.ToLower(feed.SearchType), "opensearchdescription") {
		body, address, err := p.fetch(ctx, feed.Search)
		if err != nil {
			return source.Feed{}, err
		}
		var description struct {
			URLs []struct {
				Type     string `xml:"type,attr"`
				Template string `xml:"template,attr"`
			} `xml:"Url"`
		}
		if err := xml.Unmarshal(body, &description); err != nil {
			return source.Feed{}, fmt.Errorf("неверный OpenSearch: %w", err)
		}
		template = ""
		base, _ := source.ValidateHTTPURL(address)
		for _, u := range description.URLs {
			if catalogMedia(u.Type) {
				if target := resolve(base, u.Template); target != nil {
					template = target.String()
					break
				}
			}
		}
		if template == "" {
			return source.Feed{}, fmt.Errorf("OpenSearch не содержит шаблона OPDS")
		}
	}
	if len(feed.SearchModes) != 0 && mode != "" && !slices.Contains(feed.SearchModes, mode) {
		return source.Feed{}, fmt.Errorf("неизвестный режим поиска OPDS")
	}
	find := func(words string) (source.Feed, error) {
		address, err := ExpandSearch(template, words)
		if err != nil {
			return source.Feed{}, err
		}
		if len(feed.SearchModes) != 0 && mode != "" {
			return p.searchFlibusta(ctx, def, address, words, mode)
		}
		return p.Browse(ctx, def, address)
	}
	result, err := find(query)
	if err != nil {
		return result, err
	}
	if mode != "authors" && !hasSearchResults(result) {
		for _, alternate := range alternateSearchQueries(query) {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			if found, err := find(alternate); err == nil && hasSearchResults(found) {
				result = found
				break
			}
		}
	}
	search := book.NewMetadataSearch(query)
	ranks := make(map[string]int, len(result.Entries))
	for _, entry := range result.Entries {
		ranks[entry.Key] = search.Rank(entry.Metadata)
	}
	slices.SortStableFunc(result.Entries, func(a, b source.Entry) int {
		return ranks[b.Key] - ranks[a.Key]
	})
	return result, ctx.Err()
}

func hasSearchResults(feed source.Feed) bool {
	return len(feed.Entries) != 0 || feed.Next != "" || slices.ContainsFunc(feed.Links, searchResultLink)
}

func searchResultLink(link source.Link) bool {
	controls := []string{"search", "start", "next", "previous", "prev", "up", "last", "first"}
	return !slices.ContainsFunc(controls, func(rel string) bool { return hasRel(link.Rel, rel) })
}

func alternateSearchQueries(query string) []string {
	lower := strings.ToLower(query)
	var variants []string
	if strings.Contains(lower, "ё") {
		variants = append(variants, strings.ReplaceAll(lower, "ё", "е"))
	} else if strings.Count(lower, "е") == 1 {
		variants = append(variants, strings.Replace(lower, "е", "ё", 1))
	}
	if layout := book.SearchKeyboardVariant(query); layout != "" && !slices.Contains(variants, layout) {
		variants = append(variants, layout)
	}
	return variants
}

func isFlibusta(address *url.URL) bool {
	return address != nil && strings.EqualFold(address.Hostname(), "flibusta.is") &&
		(strings.HasPrefix(address.Path, "/opds/") || strings.TrimSuffix(address.Path, "/") == "/opds")
}

func (p *Provider) searchFlibusta(ctx context.Context, def source.Definition, address, query, mode string) (source.Feed, error) {
	u, _ := url.Parse(address)
	params := u.Query()
	params.Set("searchType", mode)
	u.RawQuery = params.Encode()
	result, err := p.Browse(ctx, def, u.String())
	if err != nil || mode != "authors" || slices.ContainsFunc(result.Links, authorLink) {
		return result, err
	}
	// Поиск Флибусты сопоставляет поисковую строку с одним из полей имени автора.
	words := authorWords(query)
	if len(words) < 2 {
		return result, nil
	}
	slices.SortStableFunc(words, func(a, b string) int { return utf8.RuneCountInString(b) - utf8.RuneCountInString(a) })
	for _, word := range words[:min(2, len(words))] {
		params.Set("searchTerm", word)
		u.RawQuery = params.Encode()
		suggestions, err := p.Browse(ctx, def, u.String())
		if err != nil {
			return result, err
		}
		matches := slices.DeleteFunc(suggestions.Links, func(link source.Link) bool {
			if !authorLink(link) {
				return true
			}
			found := authorWords(link.Title)
			return slices.ContainsFunc(words, func(word string) bool { return !slices.Contains(found, word) })
		})
		if len(matches) != 0 {
			result.Links, result.Next = matches, ""
			break
		}
	}
	return result, nil
}

func authorLink(link source.Link) bool {
	address, err := url.Parse(link.URL)
	return err == nil && strings.HasPrefix(address.Path, "/opds/author/")
}

func authorWords(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) })
}

var searchParameter = regexp.MustCompile(`\{([^{}]+)\}`)
var searchTerms = regexp.MustCompile(`(?i)(?:\{|%7B)searchTerms(?:\?|%3F)?(?:\}|%7D)`)

func hasSearchTerms(template string) bool {
	return searchTerms.MatchString(template)
}

// ExpandSearch подставляет запрос с URL-кодированием и проверяет обязательные параметры шаблона.
func ExpandSearch(template, query string) (string, error) {
	template = strings.ReplaceAll(strings.ReplaceAll(template, "%7B", "{"), "%7D", "}")
	template = strings.ReplaceAll(strings.ReplaceAll(template, "%7b", "{"), "%7d", "}")
	used := false
	var invalid string
	result := searchParameter.ReplaceAllStringFunc(template, func(token string) string {
		parameter := strings.TrimSuffix(strings.TrimPrefix(token, "{"), "}")
		// Переменные формы URI Template. Неизвестные поля без значения
		// пропускаются. Параметры OpenSearch ниже по-прежнему обязательны.
		if strings.HasPrefix(parameter, "?") || strings.HasPrefix(parameter, "&") {
			for _, name := range strings.Split(parameter[1:], ",") {
				switch name {
				case "q", "query", "searchTerms":
					used = true
					return parameter[:1] + name + "=" + strings.ReplaceAll(url.QueryEscape(query), "+", "%20")
				}
			}
			return ""
		}
		if strings.HasSuffix(strings.ToLower(parameter), "%3f") {
			parameter = parameter[:len(parameter)-3] + "?"
		}
		optional := strings.HasSuffix(parameter, "?")
		parameter = strings.TrimSuffix(parameter, "?")
		switch parameter {
		case "searchTerms", "q", "query":
			used = true
			return strings.ReplaceAll(url.QueryEscape(query), "+", "%20")
		case "count":
			return "100"
		case "startIndex", "startPage":
			return "1"
		case "inputEncoding", "outputEncoding":
			return "UTF-8"
		case "language":
			return "*"
		default:
			if !optional {
				invalid = parameter
			}
			return ""
		}
	})
	if invalid != "" {
		return "", fmt.Errorf("неподдерживаемый параметр OpenSearch %q", invalid)
	}
	if !used || strings.ContainsAny(result, "{}") {
		return "", fmt.Errorf("шаблон поиска не содержит searchTerms")
	}
	if _, err := source.ValidateHTTPURL(result); err != nil {
		return "", err
	}
	return result, nil
}
