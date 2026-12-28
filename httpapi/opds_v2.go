package httpapi

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/language"
	"libreshelf/catalog"
	"libreshelf/config"
)

const (
	opds2Path      = "/opds/v2"
	opds2FeedType  = "application/opds+json"
	opds2BookType  = "application/opds-publication+json"
	opds2Size      = 20
	maxOPDS2Offset = 10_000_000
)

func (h *handler) registerOPDS2(mux *http.ServeMux) {
	for _, suffix := range []string{"", "/{$}", "/authors", "/series", "/genres"} {
		mux.HandleFunc("GET "+opds2Path+suffix, h.requireOPDS(h.opds2Feed))
	}
	mux.HandleFunc("GET "+opds2Path+"/books/{id}", h.requireOPDS(h.opds2Book))
}

type opds2Link struct {
	Rel        string           `json:"rel,omitempty"`
	Href       string           `json:"href"`
	Type       string           `json:"type"`
	Title      string           `json:"title,omitempty"`
	Templated  bool             `json:"templated,omitempty"`
	Properties map[string]int64 `json:"properties,omitempty"`
}
type opds2Publication struct {
	Metadata map[string]any `json:"metadata"`
	Links    []opds2Link    `json:"links"`
	Images   []opds2Link    `json:"images,omitempty"`
}
type opds2Facet struct {
	Metadata map[string]string `json:"metadata"`
	Links    []opds2Link       `json:"links"`
}
type opds2Catalog struct {
	Metadata     map[string]any     `json:"metadata"`
	Links        []opds2Link        `json:"links"`
	Navigation   []opds2Link        `json:"navigation,omitempty"`
	Publications []opds2Publication `json:"publications,omitempty"`
	Facets       []opds2Facet       `json:"facets,omitempty"`
}

var opds2Languages = language.NewMatcher([]language.Tag{language.Russian, language.English, language.Kazakh})

type opds2Locale struct {
	index   int
	library config.Library
}

func (h *handler) opds2Locale(r *http.Request) opds2Locale {
	_, i := language.MatchStrings(opds2Languages, r.Header.Get("Accept-Language"))
	return opds2Locale{i, h.app.Config().Library}
}

func (l opds2Locale) tr(ru, en, kk string) string {
	return [...]string{ru, en, kk}[l.index]
}
func (l opds2Locale) genre(key string) string {
	return l.library.GenreLabelIn(key, l.tr("ru", "en", "kk"))
}

func feedLink(rel, path, title string) opds2Link {
	return opds2Link{Rel: rel, Href: path, Title: title, Type: opds2FeedType}
}
func opds2URL(path string, values url.Values) string {
	return (&url.URL{Path: path, RawQuery: values.Encode()}).String()
}

// Не переносим произвольные параметры HTTP в публичные ссылки и запрос каталога.
func opds2Params(r *http.Request) (url.Values, catalog.Query, bool) {
	var q catalog.Query
	if len(r.URL.RawQuery) > 3584 {
		return nil, q, false
	}
	v, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || (v.Has("q") && v.Has("query")) {
		return nil, q, false
	}
	for key, values := range v {
		if len(values) != 1 || len(values[0]) > 512 || !utf8.ValidString(values[0]) || strings.ContainsAny(values[0], "\r\n\x00") {
			return nil, q, false
		}
		switch key {
		case "offset", "query", "q":
		case "author", "series", "series_author", "series_language", "series_group", "genre", "sort":
			if strings.TrimSuffix(r.URL.Path, "/") != opds2Path {
				return nil, q, false
			}
		default:
			return nil, q, false
		}
	}
	if v.Has("q") {
		v.Set("query", v.Get("q"))
		v.Del("q")
	}
	if v.Has("offset") {
		q.Offset, err = strconv.Atoi(v.Get("offset"))
		if err != nil || q.Offset < 0 || q.Offset > maxOPDS2Offset || q.Offset%opds2Size != 0 {
			return nil, q, false
		}
		v.Del("offset")
	}
	q.Q = strings.TrimSpace(v.Get("query"))
	q.LocalOriginals = true
	q.Limit = opds2Size
	for f := range opdsFormats {
		q.Formats = append(q.Formats, f)
	}
	sort.Strings(q.Formats)
	q.Author, q.Series, q.SeriesGroup, q.SeriesLanguage = v.Get("author"), v.Get("series"), v.Get("series_group"), v.Get("series_language")
	if v.Has("series_author") {
		name := v.Get("series_author")
		q.SeriesAuthor = &name
	}
	if (q.Series == "" && (q.SeriesGroup != "" || q.SeriesAuthor != nil || q.SeriesLanguage != "")) || len(q.SeriesGroup) > 32 {
		return nil, q, false
	}
	if genre := v.Get("genre"); genre != "" {
		q.Genres = []string{genre}
	}
	q.Sort = v.Get("sort")
	switch q.Sort {
	case "":
		q.Sort = "title"
		if q.Series != "" {
			q.Sort = "series"
		}
	case "title", "author", "added", "series":
	default:
		return nil, q, false
	}
	return v, q, true
}

func (h *handler) opds2Feed(w http.ResponseWriter, r *http.Request, scope opdsScope) {
	params, q, ok := opds2Params(r)
	if !ok {
		http.Error(w, "Некорректные параметры каталога OPDS", http.StatusBadRequest)
		return
	}
	labels := h.opds2Locale(r)
	path := strings.TrimSuffix(r.URL.Path, "/")
	page := func(offset int) string {
		if offset > 0 {
			params.Set("offset", strconv.Itoa(offset))
			defer params.Del("offset")
		}
		return opds2URL(path, params)
	}
	search := r.URL.Query()
	for _, key := range []string{"q", "query", "offset"} {
		search.Del(key)
	}
	template := opds2URL(path, search)
	if len(search) > 0 {
		template += "{&query}"
	} else {
		template += "{?query}"
	}
	title := "Foliowake"
	feed := opds2Catalog{
		Metadata: map[string]any{"itemsPerPage": opds2Size, "currentPage": 1 + q.Offset/opds2Size},
		Links:    []opds2Link{feedLink("self", page(q.Offset), ""), feedLink("start", opds2Path, ""), {Rel: "search", Href: template, Type: opds2FeedType, Templated: true}},
	}
	if q.Offset > 0 {
		feed.Links = append(feed.Links, feedLink("first", page(0), ""), feedLink("previous", page(q.Offset-opds2Size), ""))
	}
	var more bool
	var err error
	sections := []opds2Link{
		feedLink("subsection", opds2Path+"/authors", labels.tr("Авторы", "Authors", "Авторлар")),
		feedLink("subsection", opds2Path+"/series", labels.tr("Серии", "Series", "Сериялар")),
		feedLink("subsection", opds2Path+"/genres", labels.tr("Жанры", "Genres", "Жанрлар")),
	}
	if path == opds2Path {
		if q.Offset == 0 && len(params) == 0 {
			feed.Navigation = sections
		}
		for _, name := range []string{q.Q, q.Series, q.Author, labels.genre(params.Get("genre"))} {
			if name != "" {
				title = name
				break
			}
		}
		// Дополнительная строка определяет продолжение без COUNT на большой библиотеке.
		q.Limit++
		var records []catalog.Record
		records, err = h.app.Catalog.SearchItems(r.Context(), q)
		if len(records) > opds2Size {
			more = true
			records = records[:opds2Size]
		}
		for _, book := range records {
			if book.Availability == "unknown" && !availableOPDSLooseFile(book, scope.roots[book.SourceID]) {
				continue
			}
			feed.Publications = append(feed.Publications, labels.publication(scope, book, false))
		}
		facet := opds2Facet{Metadata: map[string]string{"title": labels.tr("Сортировка", "Sort by", "Сұрыптау")}}
		sorts := [][2]string{{"title", labels.tr("Название", "Title", "Атауы")}, {"author", labels.tr("Автор", "Author", "Автор")}, {"added", labels.tr("Недавно добавленные", "Recently added", "Жақында қосылған")}}
		if q.Series != "" {
			sorts = append(sorts, [2]string{"series", labels.tr("По порядку томов", "Volume order", "Том ретімен")})
		}
		for _, option := range sorts {
			link := feedLink("", page(q.Offset), option[1])
			if q.Sort == option[0] {
				link.Rel = "self"
			} else {
				alt := r.URL.Query()
				alt.Del("offset")
				alt.Set("sort", option[0])
				link.Href = opds2URL(path, alt)
			}
			facet.Links = append(facet.Links, link)
		}
		feed.Facets = []opds2Facet{facet}
	} else {
		var total int64
		for _, section := range sections {
			if path == section.Href {
				title = section.Title
			}
		}
		feed.Navigation, total, err = h.opds2Index(r, path, q, labels)
		feed.Metadata["numberOfItems"] = total
		more = int64(q.Offset+opds2Size) < total
		if total > opds2Size && total <= maxOPDS2Offset {
			feed.Links = append(feed.Links, feedLink("last", page(int((total-1)/opds2Size)*opds2Size), ""))
		}
	}
	if err != nil {
		http.Error(w, "Не удалось получить каталог OPDS", http.StatusServiceUnavailable)
		return
	}
	if more && q.Offset <= maxOPDS2Offset-opds2Size {
		feed.Links = append(feed.Links, feedLink("next", page(q.Offset+opds2Size), ""))
	}
	// Пустая выдача остаётся каталогом с обратной ссылкой.
	if len(feed.Navigation) == 0 && len(feed.Publications) == 0 {
		feed.Navigation = []opds2Link{feedLink("start", opds2Path, labels.tr("К каталогу", "Catalogue home", "Каталогқа оралу"))}
	}
	feed.Metadata["title"] = title
	writeOPDS2(w, opds2FeedType, feed)
}

func (h *handler) opds2Index(r *http.Request, path string, q catalog.Query, l opds2Locale) ([]opds2Link, int64, error) {
	ctx := r.Context()
	var links []opds2Link
	add := func(title string, v url.Values, count int64) {
		href := opds2URL(opds2Path, v)
		for _, values := range v {
			if len(values[0]) > 512 {
				return
			}
		}
		if title == "" || len(href) > 3072 {
			return
		}
		link := feedLink("subsection", href, title)
		link.Properties = map[string]int64{"numberOfItems": count}
		links = append(links, link)
	}
	switch path {
	case opds2Path + "/authors":
		p, err := h.app.Catalog.Authors(ctx, q)
		for _, a := range p.Items {
			add(a.Name, url.Values{"author": {a.Name}}, a.Count)
		}
		return links, p.Total, err
	case opds2Path + "/series":
		p, err := h.app.Catalog.Series(ctx, q)
		for _, s := range p.Items {
			title := s.Name
			values := url.Values{"series": {s.Name}, "series_language": {s.Language}, "series_group": {s.Group}}
			if s.Group == "books" {
				values.Set("series_author", s.Author)
			}
			if s.Author != "" {
				title += " · " + s.Author
			}
			if s.Language != "" {
				title += " · " + s.Language
			}
			add(title, values, s.Count)
		}
		return links, p.Total, err
	default:
		var aliases []string
		if q.Q != "" {
			// Значения в каталоге остаются кодами FB2, искать можно и по отображаемому названию.
			keys := config.GenreLabels()
			maps.Copy(keys, l.library.GenreMapping)
			keyword := strings.ToLower(q.Q)
			for key := range keys {
				if strings.Contains(strings.ToLower(l.genre(key)), keyword) {
					aliases = append(aliases, key)
				}
			}
		}
		p, err := h.app.Catalog.Genres(ctx, q, aliases)
		for _, g := range p.Items {
			add(l.genre(g.Value), url.Values{"genre": {g.Value}}, g.Count)
		}
		return links, p.Total, err
	}
}

func (h *handler) opds2Book(w http.ResponseWriter, r *http.Request, scope opdsScope) {
	book, ok := h.opdsBook(r)
	if !ok || book.Availability == "unknown" && !availableOPDSLooseFile(book, scope.roots[book.SourceID]) {
		http.NotFound(w, r)
		return
	}
	writeOPDS2(w, opds2BookType, h.opds2Locale(r).publication(scope, book, true))
}

func (l opds2Locale) publication(scope opdsScope, b catalog.Record, full bool) opds2Publication {
	m := b.Metadata
	title := strings.TrimSpace(m.Title)
	if title == "" {
		title = b.ID
	}
	metadata := map[string]any{"@type": "http://schema.org/Book", "title": opdsText(title, 1024),
		"identifier": "urn:foliowake:" + scope.catalogID + ":book:" + b.ID,
		"modified":   time.UnixMilli(max(b.UpdatedAt, b.AddedAt)).UTC().Format(time.RFC3339)}
	if code, err := language.Parse(m.Language); err == nil && code != language.Und {
		metadata["language"] = code.String()
	}
	resource := opdsPath + "/books/" + url.PathEscape(b.ID)
	publication := opds2Publication{
		Metadata: metadata,
		Links: []opds2Link{
			{Rel: "self", Href: opds2Path + "/books/" + url.PathEscape(b.ID), Type: opds2BookType},
			// Для получения книги нужен пароль, поэтому не указываем open-access.
			{Rel: "http://opds-spec.org/acquisition", Href: resource + "/download/" + url.PathEscape(b.ID+"."+b.Format), Type: opdsFormats[b.Format]},
		},
	}
	switch b.CoverMIME {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/avif", "image/jxl":
		publication.Images = []opds2Link{{Href: resource + "/cover", Type: b.CoverMIME}}
	default:
		// В OPDS 2.0 одна SVG-заглушка не составляет коллекцию images.
		publication.Links = append(publication.Links, opds2Link{Rel: "http://opds-spec.org/image", Href: resource + "/cover", Type: "image/svg+xml"})
	}
	contributor := func(name, key, value string) map[string]any {
		info := map[string]any{"name": opdsText(name, 512)}
		if full && len(value) <= 512 {
			info["links"] = []opds2Link{feedLink("related", opds2URL(opds2Path, url.Values{key: {value}}), name)}
		}
		return info
	}
	var authors []map[string]any
	for _, name := range m.Authors {
		if strings.TrimSpace(name) != "" {
			authors = append(authors, contributor(name, "author", name))
		}
		if len(authors) == 32 {
			break
		}
	}
	if len(authors) > 0 {
		metadata["author"] = authors
	}
	if m.Series != "" {
		series := contributor(m.Series, "series", m.Series)
		if m.SeriesIndex > 0 {
			series["position"] = m.SeriesIndex
		}
		metadata["belongsTo"] = map[string]any{"series": series}
	}
	var subjects []map[string]any
	for _, code := range m.Genres {
		if strings.TrimSpace(code) == "" {
			continue
		}
		item := contributor(l.genre(code), "genre", code)
		item["code"] = opdsText(code, 512)
		subjects = append(subjects, item)
		if len(subjects) == 16 {
			break
		}
	}
	if len(subjects) > 0 {
		metadata["subject"] = subjects
	}
	if full {
		if s := opdsText(m.Description, 4096); s != "" {
			metadata["description"] = s
		}
		if s := opdsText(m.Publisher, 512); s != "" {
			metadata["publisher"] = s
		}
		// Readium принимает только полную дату или дату со временем.
		// Если известен лишь год, сохраняем его в библиотеке и опускаем поле.
		if value := strings.TrimSpace(m.Year); len(value) >= len(time.DateOnly) {
			if date, err := time.Parse(time.DateOnly, value); err == nil && date.Year() > 0 {
				metadata["published"] = value
			} else if stamp, err := time.Parse(time.RFC3339, value); err == nil && stamp.Year() > 0 {
				if encoded, err := stamp.MarshalText(); err == nil {
					metadata["published"] = string(encoded)
				}
			}
		}
	}
	return publication
}

func opdsText(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	end := max - len("…")
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + "…"
}

func writeOPDS2(w http.ResponseWriter, media string, data any) {
	raw, err := json.Marshal(data)
	if err != nil || len(raw) > 512*1024 {
		http.Error(w, "Не удалось сформировать каталог OPDS", http.StatusInternalServerError)
		return
	}
	w.Header().Add("Vary", "Accept-Language")
	w.Header().Set("Content-Type", media)
	_, _ = w.Write(raw)
}
