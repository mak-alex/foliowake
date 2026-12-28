package opds

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"libreshelf/source"
)

var errJSON = errors.New("неверный документ OPDS 2.0")

// Лимит HTTP ограничивает байты. Здесь ограничиваем ещё число значений,
// глубину вложения и расширение относительных ссылок в памяти.
type documentReader struct {
	decoder   *json.Decoder
	remaining int
}

func (d *documentReader) value(ctx context.Context, depth int) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.remaining--
	if d.remaining < 0 || depth > 24 {
		return nil, source.ErrLimitExceeded
	}
	token, err := d.decoder.Token()
	if err != nil {
		return nil, errJSON
	}
	switch token {
	case json.Delim('{'):
		object := map[string]any{}
		for d.decoder.More() {
			k, err := d.decoder.Token()
			key, ok := k.(string)
			if err != nil || !ok {
				return nil, errJSON
			}
			if _, present := object[key]; present {
				return nil, errJSON
			}
			child, err := d.value(ctx, depth+1)
			if err != nil {
				return nil, err
			}
			object[key] = child
		}
		if last, err := d.decoder.Token(); err != nil || last != json.Delim('}') {
			return nil, errJSON
		}
		return object, nil
	case json.Delim('['):
		var list []any
		for d.decoder.More() {
			item, err := d.value(ctx, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, item)
		}
		if last, err := d.decoder.Token(); err != nil || last != json.Delim(']') {
			return nil, errJSON
		}
		return list, nil
	default:
		return token, nil
	}
}

func object(value any) map[string]any { v, _ := value.(map[string]any); return v }
func scalar(value any) string         { v, _ := value.(string); return strings.TrimSpace(v) }
func values(value any) []any {
	if value == nil {
		return nil
	}
	if list, ok := value.([]any); ok {
		return list
	}
	return []any{value}
}

// В Readium заголовок может быть строкой или объектом с языками.
func localized(value any) string {
	if v := scalar(value); v != "" {
		return v
	}
	names := object(value)
	for _, lang := range []string{"ru", "ru-RU", "und", "en"} {
		if name := scalar(names[lang]); name != "" {
			return name
		}
	}
	var key, result string
	for lang, name := range names {
		if s := scalar(name); s != "" && (result == "" || lang < key) {
			key, result = lang, s
		}
	}
	return result
}

func names(value any) []string {
	var out []string
	for _, item := range values(value) {
		name := scalar(item)
		if name == "" {
			name = localized(object(item)["name"])
		}
		if name == "" {
			name = scalar(object(item)["code"])
		}
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

func catalogMedia(media string) bool {
	switch strings.TrimSpace(strings.ToLower(strings.SplitN(media, ";", 2)[0])) {
	case "application/atom+xml", "application/opds+json", "application/opds-publication+json", "application/json":
		return true
	}
	return false
}

type jsonCatalog struct {
	feed      source.Feed
	def       source.Definition
	base      *url.URL
	seen      map[string]bool
	remaining int
	bytes     int64
}

func (p *Provider) decodeJSON(ctx context.Context, def source.Definition, address string, body []byte) (source.Feed, error) {
	if !utf8.Valid(body) {
		return source.Feed{}, errJSON
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	reader := documentReader{decoder: decoder, remaining: 200000}
	value, err := reader.value(ctx, 0)
	if err != nil {
		return source.Feed{}, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return source.Feed{}, errJSON
	}
	base, err := source.ValidateHTTPURL(address)
	if err != nil {
		return source.Feed{}, err
	}
	doc := object(value)
	title := localized(object(doc["metadata"])["title"])
	if title == "" {
		return source.Feed{}, errJSON
	}
	c := jsonCatalog{
		def: def, base: base, feed: source.Feed{Title: title, URL: address},
		seen: map[string]bool{}, remaining: p.opts.MaxEntries, bytes: max(1<<20, p.opts.MaxFeedBytes),
	}
	if doc["publications"] == nil && doc["groups"] == nil && doc["navigation"] == nil && doc["facets"] == nil {
		if err := c.publication(doc); err != nil {
			return source.Feed{}, err
		}
		if len(c.feed.Entries) == 0 && len(c.feed.Links) == 0 {
			return source.Feed{}, errJSON
		}
	} else if err := c.section(ctx, doc, "", true); err != nil {
		return source.Feed{}, err
	}
	return c.feed, ctx.Err()
}

func (c *jsonCatalog) section(ctx context.Context, doc map[string]any, section string, root bool) error {
	for _, key := range []string{"links", "navigation", "publications", "groups", "facets"} {
		raw, exists := doc[key]
		if !exists {
			continue
		}
		list, ok := raw.([]any)
		if !ok || (!root && (key == "groups" || key == "facets")) {
			return errJSON
		}
		for _, item := range list {
			if err := ctx.Err(); err != nil {
				return err
			}
			data := object(item)
			if data == nil {
				return errJSON
			}
			if key == "navigation" || key == "publications" {
				c.remaining--
				if c.remaining < 0 {
					return source.ErrLimitExceeded
				}
			}
			switch key {
			case "groups", "facets":
				title := localized(object(data["metadata"])["title"])
				if err := c.section(ctx, data, title, false); err != nil {
					return err
				}
			case "publications":
				if err := c.publication(data); err != nil {
					return err
				}
			default:
				link, err := c.link(data)
				if err != nil {
					return err
				}
				if link.URL == "" || hasRel(link.Rel, "self") || acquisition(link.Rel) > 0 {
					continue
				}
				if !root {
					if hasRel(link.Rel, "next") || hasRel(link.Rel, "search") {
						continue
					}
					if section != "" {
						c.bytes -= int64(len(section) + len(" · "))
						if c.bytes < 0 {
							return source.ErrLimitExceeded
						}
						if link.Title != "" {
							link.Title = section + " · " + link.Title
						} else {
							link.Title = section
						}
					}
				}
				appendFeedLink(&c.feed, c.seen, link)
			}
		}
	}
	return nil
}

// Отбрасываем косвенные покупки, DRM, защищённые загрузки и неизвестные
// шаблоны. Издатель не может поместить учётные данные в URL.
func (c *jsonCatalog) link(data map[string]any) (source.Link, error) {
	href := scalar(data["href"])
	if href == "" || len(href) > 4096 || strings.Contains(href, "\\") {
		return source.Link{}, nil
	}
	properties := object(data["properties"])
	for _, key := range []string{"indirectAcquisition", "price", "encrypted", "authenticate"} {
		if _, present := properties[key]; present {
			return source.Link{}, nil
		}
	}
	if data["properties"] != nil && properties == nil {
		return source.Link{}, nil
	}
	var relations []string
	for _, value := range values(data["rel"]) {
		rel := scalar(value)
		if rel == "" || strings.ContainsAny(rel, " \t\r\n") {
			return source.Link{}, nil
		}
		relations = append(relations, rel)
	}
	rel := strings.Join(relations, " ")
	media := scalar(data["type"])
	if hasRel(rel, "search") && strings.Contains(href, "{") {
		if strings.HasPrefix(href, "{?") {
			href = c.base.EscapedPath() + href
		}
		if strings.HasPrefix(href, "{&") {
			href = c.base.RequestURI() + href
		}
	} else if data["templated"] == true || strings.ContainsAny(href, "{}") {
		return source.Link{}, nil
	}
	u := resolve(c.base, href)
	if u == nil || (c.base.Scheme == "https" && u.Scheme != "https") {
		return source.Link{}, nil
	}
	address := u.String()
	if len(address) > 4096 {
		return source.Link{}, nil
	}
	if hasRel(rel, "search") && !strings.Contains(strings.ToLower(media), "opensearchdescription") {
		if _, err := ExpandSearch(address, "test"); err != nil {
			return source.Link{}, nil
		}
	}
	c.bytes -= int64(len(address))
	if c.bytes < 0 {
		return source.Link{}, source.ErrLimitExceeded
	}
	size, _ := data["length"].(json.Number)
	length, err := size.Int64()
	if err != nil {
		length = 0
	}
	return source.Link{URL: address, Title: localized(data["title"]), Rel: rel, Type: media, Size: max(0, length)}, nil
}

func (c *jsonCatalog) publication(doc map[string]any) error {
	metadata := object(doc["metadata"])
	raw := atomEntry{
		Title: localized(metadata["title"]), ID: scalar(metadata["identifier"]),
		Issued: scalar(metadata["published"]), Updated: scalar(metadata["modified"]),
	}
	if raw.Title == "" {
		return errJSON
	}
	raw.Identifier = []string{raw.ID}
	raw.Summary.Text = localized(metadata["description"])
	if langs := names(metadata["language"]); len(langs) > 0 {
		raw.Language = langs[0]
	}
	if publishers := names(metadata["publisher"]); len(publishers) > 0 {
		raw.Publisher = publishers[0]
	}
	for _, group := range []string{"links", "images"} {
		data, exists := doc[group]
		if !exists {
			continue
		}
		links, ok := data.([]any)
		if !ok {
			return errJSON
		}
		for _, item := range links {
			l, err := c.link(object(item))
			if err != nil {
				return err
			}
			if l.URL == "" {
				continue
			}
			if l.Title == "" {
				c.bytes -= int64(len(raw.Title))
				if c.bytes < 0 {
					return source.ErrLimitExceeded
				}
			}
			if group == "images" {
				if l.Type != "" && !strings.HasPrefix(strings.ToLower(l.Type), "image/") {
					continue
				}
				l.Rel = "http://opds-spec.org/image"
			} else if hasRel(l.Rel, "download") && acquisition(l.Rel) == 0 {
				l.Rel = "http://opds-spec.org/acquisition"
			}
			raw.Links = append(raw.Links, atomLink{Href: l.URL, Rel: l.Rel, Type: l.Type, Title: l.Title, Length: strconv.FormatInt(l.Size, 10)})
		}
	}
	entry, links, acquired := convertEntry(c.def, raw, c.base)
	if !acquired {
		for _, link := range links {
			if catalogMedia(link.Type) {
				appendFeedLink(&c.feed, c.seen, link)
			}
		}
		return nil
	}
	entry.Metadata.Authors = names(metadata["author"])
	for _, subject := range values(metadata["subject"]) {
		if code := scalar(object(subject)["code"]); code != "" {
			entry.Metadata.Genres = append(entry.Metadata.Genres, code)
		} else {
			entry.Metadata.Genres = append(entry.Metadata.Genres, names(subject)...)
		}
	}
	series := values(object(metadata["belongsTo"])["series"])
	if len(series) > 0 {
		if title := names(series[0]); len(title) > 0 {
			entry.Metadata.Series = title[0]
		}
		position, _ := object(series[0])["position"].(json.Number)
		if number, err := position.Float64(); err == nil {
			entry.Metadata.SeriesIndex = number
			entry.Metadata.SeriesNumber = position.String()
		}
	}
	c.feed.Entries = append(c.feed.Entries, entry)
	return nil
}
