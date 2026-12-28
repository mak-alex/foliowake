// Package fb2 преобразует FictionBook в безопасный документ и терминальные блоки.
package fb2

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/internal/content"
	"net/url"
	"strconv"
	"strings"
)

// Handler реализует FB2, включая одиночную публикацию в архиве FB2.ZIP.
type Handler struct{ options format.Options }

func New(o format.Options) *Handler   { return &Handler{options: o.WithDefaults()} }
func (*Handler) ID() string           { return "fb2" }
func (*Handler) Extensions() []string { return []string{".fb2", ".fb2.zip", ".fbz"} }
func (*Handler) Capabilities() book.Capabilities {
	return book.Capabilities{Metadata: true, Text: true, TOC: true, Images: true}
}

func (h *Handler) read(ctx context.Context, name string) ([]byte, error) {
	raw, err := content.ReadFile(ctx, name, h.options.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	lower := strings.ToLower(name)
	if !strings.HasSuffix(lower, ".zip") && !strings.HasSuffix(lower, ".fbz") {
		return raw, nil
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, fmt.Errorf("%w: ZIP: %v", format.ErrMalformed, err)
	}
	entries, err := content.ZIPEntries(z.File, h.options.MaxArchiveEntries)
	if err != nil {
		return nil, err
	}
	var file *zip.File
	for name, f := range entries {
		if strings.HasSuffix(strings.ToLower(name), ".fb2") && !f.FileInfo().IsDir() {
			if file != nil {
				return nil, fmt.Errorf("%w: в FB2.ZIP несколько публикаций", format.ErrMalformed)
			}
			file = f
		}
	}
	if file == nil {
		return nil, fmt.Errorf("%w: FB2 в архиве отсутствует", format.ErrMalformed)
	}
	return content.ZIPRead(ctx, file, h.options.MaxFileBytes)
}

func (h *Handler) Inspect(ctx context.Context, name string) (book.Metadata, error) {
	var root *content.Node
	var err error
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".zip") || strings.HasSuffix(lower, ".fbz") {
		raw, e := h.read(ctx, name)
		if e != nil {
			return book.Metadata{}, e
		}
		root, err = content.XMLReader(ctx, bytes.NewReader(raw), true)
	} else {
		file, e := content.OpenFile(ctx, name, h.options.MaxFileBytes)
		if e != nil {
			return book.Metadata{}, e
		}
		defer file.Close()
		root, err = content.XMLReader(ctx, file, true)
	}
	if err != nil {
		return book.Metadata{}, err
	}
	if root.Name != "FictionBook" {
		return book.Metadata{}, fmt.Errorf("%w: ожидается FictionBook", format.ErrMalformed)
	}
	return metadata(root, content.FileTitle(name)), nil
}

func (h *Handler) Open(ctx context.Context, name string) (*book.Document, error) {
	raw, err := h.read(ctx, name)
	if err != nil {
		return nil, err
	}
	root, err := content.XML(ctx, raw)
	if err != nil {
		return nil, err
	}
	if root.Name != "FictionBook" {
		return nil, fmt.Errorf("%w: ожидается FictionBook", format.ErrMalformed)
	}
	d := &book.Document{Metadata: metadata(root, content.FileTitle(name)), Format: h.ID(), ContentID: content.ContentID(raw), Capabilities: h.Capabilities()}
	resources := content.NewResourceSet(h.options)
	images := make(map[string]string)
	warn := func(s string) {
		if len(d.Warnings) < 100 {
			d.Warnings = append(d.Warnings, s)
		}
	}
	for _, binary := range root.Children("binary") {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		id := binary.Attribute("id")
		if id == "" {
			continue
		}
		resource, e := h.addImage(ctx, resources, binary)
		if e != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			warn("Ресурс " + id + " " + e.Error())
			continue
		}
		if _, exists := images[id]; exists {
			warn("Повторный идентификатор изображения: " + id)
			continue
		}
		images[id] = resource
	}
	d.Resources = resources.Values
	d.Metadata.CoverID = images[coverReference(root)]
	type draft struct {
		node      *content.Node
		title     string
		bodyImage *content.Node
	}
	var drafts []draft
	for _, body := range root.Children("body") {
		sections := body.Children("section")
		if len(sections) == 0 {
			title := sectionTitle(body)
			if title == "" {
				title = d.Metadata.Title
			}
			if body.Attribute("name") == "notes" {
				title = "Примечания"
			}
			drafts = append(drafts, draft{node: body, title: title})
			continue
		}
		intro := &content.Node{Name: "section"}
		for _, p := range body.Parts {
			if p.Node == nil || p.Node.Name != "section" {
				intro.Parts = append(intro.Parts, p)
			}
		}
		var bodyImage *content.Node
		if intro.Text() != "" {
			title := sectionTitle(intro)
			if title == "" {
				title = d.Metadata.Title
			}
			drafts = append(drafts, draft{node: intro, title: title})
		} else {
			bodyImage = intro.Child("image")
		}
		for _, section := range sections {
			title := sectionTitle(section)
			if title == "" {
				title = fmt.Sprintf("Раздел %d", len(drafts)+1)
			}
			if body.Attribute("name") == "notes" {
				title = "Примечания · " + title
			}
			drafts = append(drafts, draft{node: section, title: title, bodyImage: bodyImage})
			bodyImage = nil
		}
	}
	if len(drafts) == 0 {
		return nil, fmt.Errorf("%w: отсутствует тело FB2", format.ErrMalformed)
	}
	if len(drafts) > h.options.MaxChapters {
		return nil, fmt.Errorf("%w: число разделов FB2", format.ErrLimit)
	}
	anchors := make(map[string]int)
	for ci, chapter := range drafts {
		serial := 0
		var walk func(*content.Node, int)
		walk = func(n *content.Node, level int) {
			if n.Name == "section" {
				if n.Attribute("id") == "" {
					n.Attr = append(n.Attr, xml.Attr{Name: xml.Name{Local: "id"}, Value: fmt.Sprintf("fb2-c%d-s%d", ci, serial)})
					serial++
				}
				title := sectionTitle(n)
				if title != "" {
					d.TOC = append(d.TOC, book.TOCEntry{Title: title, Chapter: ci, Anchor: n.Attribute("id"), Level: level})
				}
				level++
			}
			if id := n.Attribute("id"); id != "" {
				if _, exists := anchors[id]; !exists {
					anchors[id] = ci
				}
			}
			for _, p := range n.Parts {
				if p.Node != nil {
					walk(p.Node, level)
				}
			}
		}
		walk(chapter.node, 0)
	}
	for ci, chapter := range drafts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var markup strings.Builder
		render(&markup, chapter.node, 1)
		policy := content.HTMLPolicy{Prefix: fmt.Sprintf("c%d", ci)}
		policy.Image = func(ref string) string {
			if !strings.HasPrefix(ref, "#") {
				return ""
			}
			id := images[strings.TrimPrefix(ref, "#")]
			if id == "" {
				return ""
			}
			return "bookres://" + id
		}
		policy.Link = func(ref string) string {
			u, e := url.Parse(ref)
			if e != nil || u.Scheme != "" || u.Host != "" || u.Path != "" || u.Fragment == "" {
				return ""
			}
			target, ok := anchors[u.Fragment]
			if !ok {
				return ""
			}
			fragment := (&url.URL{Fragment: u.Fragment}).String()
			if target == ci {
				return fragment
			}
			return fmt.Sprintf("bookchapter://%d%s", target, fragment)
		}
		safe, blocks, e := content.HTML(ctx, markup.String(), policy)
		if e != nil {
			return nil, e
		}
		if chapter.bodyImage != nil {
			// Заставка отображается перед первой главой без сдвига сохранённых текстовых блоков.
			markup.Reset()
			render(&markup, chapter.bodyImage, 1)
			policy.Prefix += "-intro"
			image, _, err := content.HTML(ctx, markup.String(), policy)
			if err != nil {
				return nil, err
			}
			safe = image + safe
		}
		d.Chapters = append(d.Chapters, book.Chapter{ID: fmt.Sprintf("c%d", ci), Title: chapter.title, HTML: safe, Blocks: blocks})
	}
	return d, nil
}
func metadata(root *content.Node, fallback string) book.Metadata {
	m := book.Metadata{Title: fallback}
	description := root.Child("description")
	if description == nil {
		return m
	}
	info := description.Child("title-info")
	if info != nil {
		if title := info.Child("book-title").Text(); title != "" {
			m.Title = title
		}
		m.Language = info.Child("lang").Text()
		m.Description = info.Child("annotation").Text()
		for _, a := range info.Children("author") {
			parts := []string{a.Child("first-name").Text(), a.Child("middle-name").Text(), a.Child("last-name").Text()}
			name := strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
			if name == "" {
				name = a.Child("nickname").Text()
			}
			if name != "" {
				m.Authors = append(m.Authors, name)
			}
		}
		for _, g := range info.Children("genre") {
			if name := g.Text(); name != "" {
				m.Genres = append(m.Genres, name)
			}
		}
		if series := info.Child("sequence"); series != nil {
			m.Series = series.Attribute("name")
			m.SeriesIndex, _ = strconv.ParseFloat(series.Attribute("number"), 64)
		}
	}
	if pub := description.Child("publish-info"); pub != nil {
		m.Publisher = pub.Child("publisher").Text()
		m.Year = pub.Child("year").Text()
		m.ISBN = pub.Child("isbn").Text()
	}
	return m
}
func sectionTitle(n *content.Node) string {
	return strings.Join(strings.Fields(n.Child("title").Text()), " ")
}
func render(b *strings.Builder, n *content.Node, level int) {
	tag := ""
	switch n.Name {
	case "body", "section", "poem", "stanza":
		tag = "section"
	case "title":
		if level > 6 {
			level = 6
		}
		tag = "h" + strconv.Itoa(level)
	case "subtitle":
		tag = "h3"
	case "p", "v", "text-author", "date":
		tag = "p"
	case "emphasis":
		tag = "em"
	case "strong", "sup", "sub", "code", "table", "tr", "th", "td":
		tag = n.Name
	case "strikethrough":
		tag = "s"
	case "epigraph", "cite":
		tag = "blockquote"
	case "a":
		tag = "a"
	case "image":
		tag = "img"
	case "empty-line":
		tag = "br"
	}
	if tag != "" {
		b.WriteByte('<')
		b.WriteString(tag)
		if id := n.Attribute("id"); id != "" {
			b.WriteString(` id="`)
			b.WriteString(html.EscapeString(id))
			b.WriteByte('"')
		}
		if tag == "a" {
			if strings.EqualFold(strings.TrimSpace(n.Attribute("type")), "note") {
				b.WriteString(` role="doc-noteref"`)
			}
			b.WriteString(` href="`)
			b.WriteString(html.EscapeString(n.Attribute("href")))
			b.WriteByte('"')
		}
		if tag == "img" {
			b.WriteString(` src="`)
			b.WriteString(html.EscapeString(n.Attribute("href")))
			b.WriteString(`" alt="`)
			b.WriteString(html.EscapeString(n.Attribute("title")))
			b.WriteByte('"')
		}
		for _, key := range []string{"colspan", "rowspan"} {
			if v := n.Attribute(key); v != "" {
				b.WriteString(" " + key + `="`)
				b.WriteString(html.EscapeString(v))
				b.WriteByte('"')
			}
		}
		b.WriteByte('>')
	}
	if tag == "img" || tag == "br" {
		return
	}
	next := level
	if n.Name == "section" {
		next++
	}
	for _, p := range n.Parts {
		if p.Node != nil {
			render(b, p.Node, next)
		} else {
			b.WriteString(html.EscapeString(p.Text))
		}
	}
	if tag != "" {
		b.WriteString("</" + tag + ">")
	}
}
