// Package fantlab получает сведения о произведениях и обложки подтверждённых изданий.
package fantlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"
	"libreshelf/book"
	"libreshelf/metadata"
)

type Options struct {
	BaseURL, SiteURL string
	Client           *http.Client
	Interval         time.Duration
	MaxBytes         int64
}

type Provider struct {
	opts   Options
	remote *metadata.Remote
}

// New подключает публичный API Фантлаба и проверяет перенаправления внутри его сайта.
func New(opts Options) *Provider {
	if opts.BaseURL == "" {
		opts.BaseURL = "https://api.fantlab.ru"
	}
	if opts.SiteURL == "" {
		opts.SiteURL = "https://fantlab.ru"
	}
	var client http.Client
	if opts.Client != nil {
		client = *opts.Client
	}
	redirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, previous []*http.Request) error {
		if req.URL.Scheme != previous[0].URL.Scheme || req.URL.Host != previous[0].URL.Host {
			return errors.New("Фантлаб: перенаправление за пределы источника")
		}
		if redirect != nil {
			return redirect(req, previous)
		}
		return nil
	}
	return &Provider{opts: opts, remote: metadata.NewRemote("Фантлаб", &client, opts.Interval, opts.MaxBytes)}
}

func (p *Provider) ID() string { return "fantlab" }

// Supports определяет запросы, для которых русскоязычный каталог даёт предметное покрытие.
func Supports(m book.Metadata) bool {
	return m.Language == "ru" || strings.ContainsFunc(m.Title, func(r rune) bool { return unicode.Is(unicode.Cyrillic, r) })
}

func (p *Provider) get(ctx context.Context, path string, result any) error {
	data, err := p.remote.Fetch(ctx, strings.TrimRight(p.opts.BaseURL, "/")+path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, result); err != nil {
		return fmt.Errorf("Фантлаб: неверный формат ответа: %w", err)
	}
	return nil
}

func searchPath(category, query string) string {
	return "/search-" + category + "?" + (url.Values{"q": {query}, "onlymatches": {"1"}}).Encode()
}

type workMatch struct {
	ID        json.Number `json:"work_id"`
	Name      string      `json:"name"`
	Russian   string      `json:"rusname"`
	Alternate string      `json:"altname"`
	Author    string      `json:"autor1_rusname"`
	Authors   string      `json:"all_autor_rusname"`
	Original  string      `json:"all_autor_name"`
}

type person struct {
	Name     string `json:"name"`
	Original string `json:"name_orig"`
}

type work struct {
	ID          json.Number `json:"work_id"`
	Name        string      `json:"work_name"`
	Original    string      `json:"work_name_orig"`
	Alternate   []string    `json:"work_name_alts"`
	Authors     []person    `json:"authors"`
	Description string      `json:"work_description"`
}

type edition struct {
	ID          json.Number `json:"edition_id"`
	Title       string      `json:"edition_name"`
	ISBNs       []string    `json:"isbns"`
	Image       string      `json:"image"`
	Description string      `json:"description"`
	Language    string      `json:"lang_code"`
	Content     []string    `json:"content"`
}

// Search раздельно предлагает аннотацию произведения и обложку найденного по ISBN издания.
func (p *Provider) Search(ctx context.Context, m book.Metadata) ([]metadata.Candidate, error) {
	m.Title = strings.TrimSpace(m.Title)
	if !Supports(m) {
		return nil, nil
	}
	out := []metadata.Candidate{}
	workIDs := map[string]bool{}
	if m.Title != "" {
		var rows []workMatch
		if err := p.get(ctx, searchPath("works", m.Title), &rows); err != nil && !errors.Is(err, metadata.ErrAbsent) {
			return nil, err
		}
		checked := 0
		for _, match := range rows {
			aliases := strings.FieldsFunc(match.Alternate, func(r rune) bool { return r == ';' || r == '\n' })
			if !validID(match.ID) || matchingTitle(m.Title, append(aliases, match.Russian, match.Name)...) == "" ||
				!matchingAuthor(m.Authors, match.Author, match.Authors, match.Original) {
				continue
			}
			checked++
			candidate, err := p.findWork(ctx, match.ID, m)
			if err != nil && !errors.Is(err, metadata.ErrAbsent) {
				return out, err
			}
			if err == nil {
				workIDs[match.ID.String()] = true
				out = append(out, candidate)
			}
			if checked >= 2 {
				break
			}
		}
	}
	if id := metadata.ISBN(m.ISBN); id != "" {
		item, err := p.findEdition(ctx, id, m, workIDs)
		if err == nil {
			out = append(out, item)
		} else if !errors.Is(err, metadata.ErrAbsent) {
			return out, err
		}
	}
	return out, nil
}

func (p *Provider) findWork(ctx context.Context, id json.Number, m book.Metadata) (metadata.Candidate, error) {
	var item work
	if err := p.get(ctx, "/work/"+id.String(), &item); err != nil {
		return metadata.Candidate{}, err
	}
	title := matchingTitle(m.Title, append(item.Alternate, item.Name, item.Original)...)
	if item.ID != id || title == "" {
		return metadata.Candidate{}, metadata.ErrAbsent
	}
	names := make([]string, 0, len(item.Authors))
	var namesForMatch []string
	for _, author := range item.Authors {
		if author.Name != "" {
			names = append(names, author.Name)
		}
		namesForMatch = append(namesForMatch, author.Name, author.Original)
	}
	if !matchingAuthor(m.Authors, namesForMatch...) {
		return metadata.Candidate{}, metadata.ErrAbsent
	}
	out := metadata.Candidate{
		ID: "fl-work-" + id.String(), Provider: p.ID(), SourceURL: strings.TrimRight(p.opts.SiteURL, "/") + "/work" + id.String(),
		Kind: metadata.KindWork, Confidence: .85, Reasons: []string{"Совпадает название произведения или его перевод"},
		Metadata: book.Metadata{Title: title, Authors: names, Description: plainText(item.Description)},
	}
	if len(m.Authors) > 0 {
		out.Confidence = .93
		out.Reasons = append(out.Reasons, "Совпадает автор произведения")
	}
	return out, nil
}

func (p *Provider) findEdition(ctx context.Context, isbn string, m book.Metadata, workIDs map[string]bool) (metadata.Candidate, error) {
	var matches []struct {
		ID json.Number `json:"edition_id"`
	}
	if err := p.get(ctx, searchPath("editions", isbn), &matches); err != nil {
		return metadata.Candidate{}, err
	}
	for _, match := range matches[:min(len(matches), 2)] {
		if !validID(match.ID) {
			continue
		}
		var item edition
		if err := p.get(ctx, "/edition/"+match.ID.String()+"/extended", &item); err != nil {
			if errors.Is(err, metadata.ErrAbsent) {
				continue
			}
			return metadata.Candidate{}, err
		}
		if item.ID != match.ID || !hasISBN(item.ISBNs, isbn) {
			continue
		}
		cover := p.coverURL(item.Image)
		out := metadata.Candidate{
			ID: "fl-edition-" + item.ID.String(), Provider: p.ID(), SourceURL: strings.TrimRight(p.opts.SiteURL, "/") + "/edition" + item.ID.String(),
			Metadata: book.Metadata{Title: plainText(item.Title), ISBN: isbn, Language: item.Language},
			CoverURL: cover, Confidence: .9,
		}
		if metadata.SameTitle(item.Title, m.Title) || m.Title == "" {
			out.ExactISBN = true
			out.Reasons = []string{"ISBN подтверждён записью конкретного издания"}
			out.Metadata.Description = plainText(item.Description)
			return out, nil
		}
		if cover != "" && containsWork(item.Content, workIDs) {
			out.Kind = metadata.KindCollection
			out.Reasons = []string{"ISBN относится к сборнику, произведение присутствует в его оглавлении"}
			return out, nil
		}
	}
	return metadata.Candidate{}, metadata.ErrAbsent
}

func matchingTitle(original string, names ...string) string {
	for _, name := range names {
		if metadata.SameTitle(original, name) {
			return name
		}
	}
	return ""
}

func matchingAuthor(original []string, names ...string) bool {
	if len(original) == 0 {
		return true
	}
	for _, a := range original {
		for _, b := range names {
			if metadata.SameAuthor(a, b) {
				return true
			}
		}
	}
	return false
}

func validID(id json.Number) bool {
	value, err := strconv.ParseUint(id.String(), 10, 32)
	return err == nil && value > 0
}

func hasISBN(values []string, isbn string) bool {
	for _, value := range values {
		if metadata.SameISBN(value, isbn) {
			return true
		}
	}
	return false
}

func containsWork(contents []string, ids map[string]bool) bool {
	if len(ids) == 0 {
		return false
	}
	for _, line := range contents {
		tokens := html.NewTokenizer(strings.NewReader(line))
		for token := tokens.Next(); token != html.ErrorToken; token = tokens.Next() {
			if token != html.StartTagToken {
				continue
			}
			tag := tokens.Token()
			if tag.Data == "a" {
				for _, a := range tag.Attr {
					if a.Key == "href" && strings.HasPrefix(a.Val, "/work") && ids[strings.TrimPrefix(a.Val, "/work")] {
						return true
					}
				}
			}
		}
	}
	return false
}

func plainText(value string) string {
	var text strings.Builder
	tokens := html.NewTokenizer(strings.NewReader(value))
	for token := tokens.Next(); token != html.ErrorToken; token = tokens.Next() {
		if token == html.TextToken {
			text.Write(tokens.Text())
		} else if token == html.StartTagToken {
			tag, _ := tokens.TagName()
			if string(tag) == "br" || string(tag) == "p" && text.Len() > 0 {
				text.WriteByte('\n')
			}
		}
	}
	return strings.TrimSpace(text.String())
}

func (p *Provider) coverURL(value string) string {
	base, err := url.Parse(p.opts.SiteURL)
	if err != nil {
		return ""
	}
	u, err := base.Parse(value)
	if err != nil || u.Scheme != base.Scheme || u.Host != base.Host || u.User != nil || u.Fragment != "" ||
		!strings.HasPrefix(path.Clean(u.Path), "/images/editions/") {
		return ""
	}
	return u.String()
}

// Cover принимает только обложки из каталога Фантлаба.
func (p *Provider) Cover(ctx context.Context, candidate metadata.Candidate) ([]byte, string, error) {
	address := p.coverURL(candidate.CoverURL)
	if candidate.Provider != p.ID() || address == "" {
		return nil, "", errors.New("Фантлаб: источник обложки не соответствует провайдеру")
	}
	data, err := p.remote.Fetch(ctx, address)
	if err != nil {
		return nil, "", err
	}
	mime, err := metadata.CoverMIME(data)
	if err != nil {
		return nil, "", err
	}
	return data, mime, nil
}
