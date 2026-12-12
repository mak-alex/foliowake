// Package openlibrary реализует открытый Books/Search/Covers API без генерации вымышленных аннотаций.
package openlibrary

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"libreshelf/book"
	"libreshelf/metadata"
)

// Options позволяет подключить совместимый сервер и ограничить частоту обращений.
type Options struct {
	BaseURL  string
	CoverURL string
	Client   *http.Client
	Interval time.Duration
	MaxBytes int64
}

// Provider получает сведения через Open Library и проверяет адреса обложек.
type Provider struct {
	opts   Options
	remote *metadata.Remote
}

// New создаёт адаптер с безопасными пределами ответа и умеренной частотой запросов.
func New(opts Options) *Provider {
	if opts.BaseURL == "" {
		opts.BaseURL = "https://openlibrary.org"
	}
	if opts.CoverURL == "" {
		opts.CoverURL = "https://covers.openlibrary.org"
	}
	return &Provider{opts: opts, remote: metadata.NewRemote("Open Library", opts.Client, opts.Interval, opts.MaxBytes)}
}

// ID возвращает стабильное имя провайдера.
func (p *Provider) ID() string { return "openlibrary" }

func (p *Provider) get(ctx context.Context, path string, out any) error {
	data, err := p.remote.Fetch(ctx, strings.TrimRight(p.opts.BaseURL, "/")+path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

type description struct{ Text string }

func (d *description) UnmarshalJSON(data []byte) error {
	if bytes.Equal(data, []byte("null")) {
		return nil
	}
	if len(data) > 0 && data[0] == '"' {
		return json.Unmarshal(data, &d.Text)
	}
	var v struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	d.Text = v.Value
	return nil
}

// Search сначала проверяет конкретное издание ISBN; обычный поиск возвращает кандидатов для просмотра.
func (p *Provider) Search(ctx context.Context, m book.Metadata) ([]metadata.Candidate, error) {
	out := []metadata.Candidate{}
	if id := metadata.ISBN(m.ISBN); id != "" {
		candidate, err := p.byISBN(ctx, id, m)
		if err == nil {
			if candidate.Kind != metadata.KindRelatedEdition {
				return []metadata.Candidate{candidate}, nil
			}
			out = append(out, candidate)
		} else if !errors.Is(err, metadata.ErrAbsent) {
			return nil, err
		}
	}
	if strings.TrimSpace(m.Title) == "" && len(m.Authors) == 0 {
		return out, nil
	}
	values := url.Values{"limit": {"4"}, "fields": {"key,title,author_name,cover_i,first_publish_year,language"}}
	if strings.TrimSpace(m.Title) != "" {
		values.Set("title", m.Title)
	}
	if len(m.Authors) > 0 {
		values.Set("author", m.Authors[0])
	}
	if len(m.Language) == 2 {
		values.Set("lang", m.Language)
	}
	var result struct {
		Docs []struct {
			Key       string   `json:"key"`
			Title     string   `json:"title"`
			Authors   []string `json:"author_name"`
			Cover     int      `json:"cover_i"`
			Year      int      `json:"first_publish_year"`
			Languages []string `json:"language"`
		} `json:"docs"`
	}
	if err := p.get(ctx, "/search.json?"+values.Encode(), &result); err != nil {
		if errors.Is(err, metadata.ErrAbsent) {
			return out, nil
		}
		return out, err
	}
	var detailsErr error
	for _, entry := range result.Docs[:min(4, len(result.Docs))] {
		if !safeKey(entry.Key, "/works/") {
			continue
		}
		candidate := metadata.Candidate{ID: strings.TrimPrefix(entry.Key, "/works/"), Provider: p.ID(), SourceURL: strings.TrimRight(p.opts.BaseURL, "/") + entry.Key, Metadata: book.Metadata{Title: entry.Title, Authors: entry.Authors, Language: "und", Genres: []string{}}, Confidence: 0.35, Reasons: []string{"Кандидат по названию и автору; издание не подтверждено"}}
		if metadata.SameTitle(entry.Title, m.Title) {
			candidate.Confidence += .3
			candidate.Reasons = append(candidate.Reasons, "Совпадает название")
		}
		for _, a := range m.Authors {
			for _, b := range entry.Authors {
				if metadata.SameAuthor(a, b) {
					candidate.Confidence += .2
					candidate.Reasons = append(candidate.Reasons, "Совпадает автор")
					break
				}
			}
			break
		}
		if entry.Year > 0 {
			candidate.Metadata.Year = strconv.Itoa(entry.Year)
		}
		candidate.Kind = metadata.KindWork
		if entry.Cover > 0 {
			candidate.CoverURL = p.coverAddress(entry.Cover)
			candidate.Reasons = append(candidate.Reasons, "Обложка относится к записи произведения, издание не подтверждено")
		}
		var work struct {
			Description description `json:"description"`
		}
		if err := p.get(ctx, entry.Key+".json", &work); err == nil {
			candidate.Metadata.Description = work.Description.Text
		} else if ctx.Err() != nil {
			return nil, ctx.Err()
		} else if !errors.Is(err, metadata.ErrAbsent) && detailsErr == nil {
			detailsErr = err
		}
		out = append(out, candidate)
	}
	return out, detailsErr
}

func (p *Provider) byISBN(ctx context.Context, id string, m book.Metadata) (metadata.Candidate, error) {
	var edition struct {
		Key         string      `json:"key"`
		Title       string      `json:"title"`
		ISBN10      []string    `json:"isbn_10"`
		ISBN13      []string    `json:"isbn_13"`
		Publishers  []string    `json:"publishers"`
		Date        string      `json:"publish_date"`
		Covers      []int       `json:"covers"`
		Description description `json:"description"`
		Works       []struct {
			Key string `json:"key"`
		} `json:"works"`
		Languages []struct {
			Key string `json:"key"`
		} `json:"languages"`
	}
	if err := p.get(ctx, "/isbn/"+url.PathEscape(id)+".json", &edition); err != nil {
		return metadata.Candidate{}, err
	}
	exact := false
	for _, v := range append(edition.ISBN10, edition.ISBN13...) {
		if metadata.SameISBN(v, id) {
			exact = true
			break
		}
	}
	if !exact || !safeKey(edition.Key, "/books/") {
		return metadata.Candidate{}, metadata.ErrAbsent
	}
	candidate := metadata.Candidate{ID: strings.TrimPrefix(edition.Key, "/books/"), Provider: p.ID(), SourceURL: strings.TrimRight(p.opts.BaseURL, "/") + edition.Key, Metadata: book.Metadata{Title: edition.Title, Authors: append([]string{}, m.Authors...), ISBN: id, Language: m.Language, Genres: []string{}, Description: edition.Description.Text, Year: edition.Date}, Confidence: .9, ExactISBN: true, Reasons: []string{"ISBN подтверждён записью конкретного издания"}}
	if metadata.SameTitle(edition.Title, m.Title) {
		candidate.Confidence = .99
		candidate.Reasons = append(candidate.Reasons, "Совпадает название издания")
	} else if strings.TrimSpace(m.Title) != "" {
		candidate.Kind = metadata.KindRelatedEdition
		candidate.Metadata.Description = ""
		candidate.Reasons = append(candidate.Reasons, "Название издания отличается, связи с произведением нет в ответе провайдера")
		return candidate, nil
	}
	if len(edition.Publishers) > 0 {
		candidate.Metadata.Publisher = edition.Publishers[0]
	}
	if len(edition.Covers) > 0 && edition.Covers[0] > 0 {
		candidate.CoverURL = p.coverAddress(edition.Covers[0])
	}
	if candidate.Metadata.Description == "" && len(edition.Works) > 0 && safeKey(edition.Works[0].Key, "/works/") {
		var work struct {
			Description description `json:"description"`
		}
		if err := p.get(ctx, edition.Works[0].Key+".json", &work); err == nil {
			candidate.Metadata.Description = work.Description.Text
			candidate.Reasons = append(candidate.Reasons, "Описание взято из записи произведения")
		}
	}
	if len(edition.Languages) > 0 {
		code := strings.TrimPrefix(edition.Languages[0].Key, "/languages/")
		mapping := map[string]string{"eng": "en", "rus": "ru", "fre": "fr", "ger": "de", "spa": "es", "ukr": "uk", "ita": "it"}
		if v := mapping[code]; v != "" {
			candidate.Metadata.Language = v
		} else {
			candidate.Metadata.Language = code
		}
	}
	return candidate, nil
}

func safeKey(key, prefix string) bool {
	if !strings.HasPrefix(key, prefix) {
		return false
	}
	suffix := strings.TrimPrefix(key, prefix)
	if len(suffix) < 3 || len(suffix) > 32 {
		return false
	}
	for _, r := range suffix {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			continue
		}
		return false
	}
	return true
}
func (p *Provider) coverAddress(id int) string {
	return strings.TrimRight(p.opts.CoverURL, "/") + "/b/id/" + strconv.Itoa(id) + "-L.jpg?default=false"
}

// Cover загружает только изображение предложенного провайдером кандидата с проверкой декодирования.
func (p *Provider) Cover(ctx context.Context, c metadata.Candidate) ([]byte, string, error) {
	if c.Provider != p.ID() || c.CoverURL == "" {
		return nil, "", errors.New("обложка отсутствует")
	}
	base, err := url.Parse(p.opts.CoverURL)
	if err != nil {
		return nil, "", err
	}
	u, err := url.Parse(c.CoverURL)
	if err != nil || u.Scheme != base.Scheme || u.Host != base.Host || !strings.HasPrefix(u.Path, "/b/id/") {
		return nil, "", errors.New("источник обложки не соответствует провайдеру")
	}
	data, err := p.remote.Fetch(ctx, c.CoverURL)
	if err != nil {
		return nil, "", err
	}
	mime, err := metadata.CoverMIME(data)
	if err != nil {
		return nil, "", err
	}
	return data, mime, nil
}
