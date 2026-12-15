// Package epub читает локальный EPUB в порядке spine и исключает активное содержимое.
package epub

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"golang.org/x/net/html"
	"io"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/internal/content"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// Handler реализует разбор контейнера, библиографии, ресурсов и оглавления EPUB.
type Handler struct{ options format.Options }

func New(o format.Options) *Handler   { return &Handler{options: o.WithDefaults()} }
func (*Handler) ID() string           { return "epub" }
func (*Handler) Extensions() []string { return []string{".epub"} }
func (*Handler) Capabilities() book.Capabilities {
	return book.Capabilities{Metadata: true, Text: true, TOC: true, Images: true}
}

type item struct{ id, filename, mime, properties string }
type container struct {
	ctx      context.Context
	options  format.Options
	raw      []byte
	files    map[string]*zip.File
	cache    map[string][]byte
	used     int64
	opf      string
	root     *content.Node
	manifest map[string]item
	order    []item
}

func (h *Handler) load(ctx context.Context, name string) (*container, error) {
	raw, err := content.ReadFile(ctx, name, h.options.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	files, err := h.archiveEntries(raw)
	if err != nil {
		return nil, err
	}
	return h.loadContainer(ctx, raw, files)
}

func (h *Handler) archiveEntries(raw []byte) (map[string]*zip.File, error) {
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, fmt.Errorf("%w: EPUB ZIP: %v", format.ErrMalformed, err)
	}
	return content.ZIPEntries(z.File, h.options.MaxArchiveEntries)
}

func (h *Handler) loadContainer(ctx context.Context, raw []byte, files map[string]*zip.File) (*container, error) {
	c := &container{ctx: ctx, options: h.options, raw: raw, files: files, cache: make(map[string][]byte), manifest: make(map[string]item)}
	if _, ok := files["mimetype"]; ok {
		b, e := c.read("mimetype", 256)
		if e != nil {
			return nil, e
		}
		if strings.TrimSpace(string(b)) != "application/epub+zip" {
			return nil, fmt.Errorf("%w: неверный EPUB mimetype", format.ErrMalformed)
		}
	}
	b, err := c.read("META-INF/container.xml", 1<<20)
	if err != nil {
		return nil, err
	}
	description, err := content.XML(ctx, b)
	if err != nil {
		return nil, err
	}
	roots := description.Child("rootfiles")
	if roots == nil {
		return nil, fmt.Errorf("%w: EPUB rootfiles отсутствует", format.ErrMalformed)
	}
	for _, root := range roots.Children("rootfile") {
		candidate, _, ok := resolve("", root.Attribute("full-path"))
		if !ok {
			continue
		}
		if c.opf == "" || root.Attribute("media-type") == "application/oebps-package+xml" {
			c.opf = candidate
		}
		if root.Attribute("media-type") == "application/oebps-package+xml" {
			break
		}
	}
	if c.opf == "" {
		return nil, fmt.Errorf("%w: EPUB rootfile отсутствует", format.ErrMalformed)
	}
	b, err = c.read(c.opf, h.options.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	c.root, err = content.XML(ctx, b)
	if err != nil {
		return nil, err
	}
	if c.root.Name != "package" {
		return nil, fmt.Errorf("%w: ожидается EPUB package", format.ErrMalformed)
	}
	manifest := c.root.Child("manifest")
	if manifest == nil {
		return nil, fmt.Errorf("%w: отсутствует EPUB manifest", format.ErrMalformed)
	}
	for _, n := range manifest.Children("item") {
		id := n.Attribute("id")
		if id == "" {
			return nil, fmt.Errorf("%w: пустой EPUB item id", format.ErrMalformed)
		}
		if _, ok := c.manifest[id]; ok {
			return nil, fmt.Errorf("%w: повторный EPUB item id", format.ErrMalformed)
		}
		filename, _, ok := resolve(c.opf, n.Attribute("href"))
		if !ok {
			continue
		}
		entry := item{id: id, filename: filename, mime: n.Attribute("media-type"), properties: n.Attribute("properties")}
		c.manifest[id] = entry
		c.order = append(c.order, entry)
	}
	return c, nil
}
func (c *container) read(name string, limit int64) ([]byte, error) {
	if err := c.ctx.Err(); err != nil {
		return nil, err
	}
	if b, ok := c.cache[name]; ok {
		return b, nil
	}
	if limit > c.options.MaxFileBytes-c.used {
		limit = c.options.MaxFileBytes - c.used
	}
	if limit < 1 {
		return nil, fmt.Errorf("%w: распакованный EPUB", format.ErrLimit)
	}
	f, ok := c.files[name]
	if !ok {
		return nil, fmt.Errorf("%w: EPUB ресурс %q отсутствует", format.ErrMalformed, name)
	}
	b, err := content.ZIPRead(c.ctx, f, limit)
	if err != nil {
		return nil, err
	}
	c.used += int64(len(b))
	c.cache[name] = b
	return b, nil
}
func (h *Handler) Inspect(ctx context.Context, name string) (book.Metadata, error) {
	c, err := h.load(ctx, name)
	if err != nil {
		return book.Metadata{}, err
	}
	return c.metadata(content.FileTitle(name)), ctx.Err()
}

// InspectWithCover извлекает библиографию и заявленную обложку без разбора глав.
func (h *Handler) InspectWithCover(ctx context.Context, name string, maxCoverBytes int64) (book.Metadata, book.Resource, error) {
	c, err := h.load(ctx, name)
	if err != nil {
		return book.Metadata{}, book.Resource{}, err
	}
	metadata := c.metadata(content.FileTitle(name))
	var resource book.Resource
	if cover := c.cover(); cover.id != "" {
		if raw, err := c.read(cover.filename, min(h.options.MaxResourceBytes, maxCoverBytes)); err == nil {
			resources := content.NewResourceSet(h.options)
			if id, err := resources.AddImage(raw); err == nil {
				resource = resources.Values[id]
				metadata.CoverID = id
			}
		}
	}
	return metadata, resource, ctx.Err()
}

func (c *container) cover() item {
	for _, entry := range c.order {
		if hasProperty(entry.properties, "cover-image") {
			return entry
		}
	}
	if info := c.root.Child("metadata"); info != nil {
		for _, m := range info.Children("meta") {
			if m.Attribute("name") == "cover" {
				if cover, ok := c.manifest[m.Attribute("content")]; ok {
					return cover
				}
			}
		}
	}
	return item{}
}

func (c *container) metadata(fallback string) book.Metadata {
	m := book.Metadata{Title: fallback}
	info := c.root.Child("metadata")
	if info == nil {
		return m
	}
	if title := info.Child("title").Text(); title != "" {
		m.Title = title
	}
	m.Language = info.Child("language").Text()
	m.Description = info.Child("description").Text()
	m.Publisher = info.Child("publisher").Text()
	m.Year = info.Child("date").Text()
	if len(m.Year) > 4 {
		m.Year = m.Year[:4]
	}
	for _, n := range info.Children("creator") {
		if v := n.Text(); v != "" {
			m.Authors = append(m.Authors, v)
		}
	}
	for _, n := range info.Children("subject") {
		if v := n.Text(); v != "" {
			m.Genres = append(m.Genres, v)
		}
	}
	for _, n := range info.Children("identifier") {
		v := n.Text()
		if strings.EqualFold(n.Attribute("scheme"), "ISBN") || strings.HasPrefix(strings.ToLower(v), "urn:isbn:") {
			m.ISBN = strings.TrimPrefix(v, "urn:isbn:")
		}
	}
	for _, n := range info.Children("meta") {
		switch n.Attribute("name") {
		case "calibre:series":
			m.Series = n.Attribute("content")
		case "calibre:series_index":
			m.SeriesIndex, _ = strconv.ParseFloat(n.Attribute("content"), 64)
		}
		if n.Attribute("property") == "belongs-to-collection" {
			m.Series = n.Text()
		}
		if n.Attribute("property") == "group-position" {
			m.SeriesIndex, _ = strconv.ParseFloat(n.Text(), 64)
		}
	}
	if m.Description != "" {
		_, blocks, e := content.HTML(c.ctx, m.Description, content.HTMLPolicy{})
		if e == nil {
			var parts []string
			for _, b := range blocks {
				parts = append(parts, b.Text)
			}
			m.Description = strings.Join(parts, "\n")
		}
	}
	return m
}
func (h *Handler) Open(ctx context.Context, name string) (*book.Document, error) {
	c, err := h.load(ctx, name)
	if err != nil {
		return nil, err
	}
	d := &book.Document{Metadata: c.metadata(content.FileTitle(name)), Format: h.ID(), ContentID: content.ContentID(c.raw), Capabilities: h.Capabilities()}
	resources := content.NewResourceSet(h.options)
	d.Resources = resources.Values
	warn := func(message string) {
		if len(d.Warnings) < 100 {
			d.Warnings = append(d.Warnings, message)
		}
	}
	if _, ok := c.files["META-INF/encryption.xml"]; ok {
		warn("EPUB содержит сведения о шифровании ресурсов; недоступные ресурсы будут обозначены отдельно.")
	}
	var defaultPage book.FixedPage
	if info := c.root.Child("metadata"); info != nil {
		for _, m := range info.Children("meta") {
			if m.Attribute("property") == "rendition:layout" && m.Text() == "pre-paginated" {
				d.Capabilities.FixedLayout = true
				warn("Страницы со сложной вёрсткой EPUB открываются в безопасном текстовом режиме.")
			}
			if m.Attribute("property") == "rendition:spread" && m.Attribute("refines") == "" {
				defaultPage.Spread = renditionSpread(m.Text())
			}
		}
	}
	spine := c.root.Child("spine")
	if spine == nil {
		return nil, fmt.Errorf("%w: EPUB spine отсутствует", format.ErrMalformed)
	}
	if direction := spine.Attribute("page-progression-direction"); direction == "ltr" || direction == "rtl" {
		defaultPage.Direction = direction
	}
	var sequence []item
	var fixedPages map[int]book.FixedPage
	chapterByFile := make(map[string]int)
	appendItem := func(entry item) error {
		if _, ok := chapterByFile[entry.filename]; ok {
			return nil
		}
		if len(sequence) >= h.options.MaxChapters {
			return fmt.Errorf("%w: число EPUB-разделов", format.ErrLimit)
		}
		chapterByFile[entry.filename] = len(sequence)
		sequence = append(sequence, entry)
		return nil
	}
	for _, ref := range spine.Children("itemref") {
		entry, ok := c.manifest[ref.Attribute("idref")]
		if !ok {
			return nil, fmt.Errorf("%w: spine ссылается на отсутствующий item", format.ErrMalformed)
		}
		index := len(sequence)
		if e := appendItem(entry); e != nil {
			return nil, e
		}
		properties := ref.Attribute("properties")
		if len(sequence) > index && (d.Capabilities.FixedLayout || hasProperty(properties, "rendition:layout-pre-paginated")) &&
			!hasProperty(properties, "rendition:layout-reflowable") {
			if fixedPages == nil {
				fixedPages = make(map[int]book.FixedPage)
			}
			fixedPages[index] = spinePage(defaultPage, ref)
		}
	}
	if len(sequence) == 0 {
		return nil, fmt.Errorf("%w: пустой EPUB spine", format.ErrMalformed)
	}
	for _, entry := range c.order {
		if (entry.mime == "application/xhtml+xml" || entry.mime == "text/html") && !hasProperty(entry.properties, "nav") {
			if e := appendItem(entry); e != nil {
				return nil, e
			}
		}
	}
	imageIDs := make(map[string]string)
	readImage := func(filename string) string {
		if id, ok := imageIDs[filename]; ok {
			return id
		}
		imageIDs[filename] = ""
		raw, e := c.read(filename, h.options.MaxResourceBytes)
		if e != nil {
			warn("Изображение " + filename + " не прочитано: " + e.Error())
			return ""
		}
		id, e := resources.AddImage(raw)
		if e != nil {
			warn("Изображение " + filename + " пропущено: " + e.Error())
			return ""
		}
		imageIDs[filename] = id
		return id
	}
	if cover := c.cover(); cover.id != "" {
		d.Metadata.CoverID = readImage(cover.filename)
	}
	var stylesheets map[string]bool
	if len(fixedPages) > 0 {
		stylesheets = make(map[string]bool)
		for _, entry := range c.order {
			if entry.mime == "text/css" {
				stylesheets[entry.filename] = true
			}
		}
	}
	for ci, entry := range sequence {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		raw, e := c.read(entry.filename, h.options.MaxFileBytes)
		if e != nil {
			return nil, e
		}
		var markup string
		switch entry.mime {
		case "application/xhtml+xml", "text/html", "":
			if raw, e = normalizeXHTML(ctx, raw); e != nil {
				return nil, e
			}
			markup = string(raw)
		case "image/png", "image/jpeg", "image/gif":
			id := readImage(entry.filename)
			if id == "" {
				return nil, fmt.Errorf("%w: изображение EPUB spine", format.ErrMalformed)
			}
			markup = `<p><img src="` + path.Base(entry.filename) + `" alt="Страница изображения"></p>`
		default:
			return nil, fmt.Errorf("%w: EPUB spine media-type %q", format.ErrUnsupported, entry.mime)
		}
		policy := content.HTMLPolicy{Prefix: fmt.Sprintf("c%d", ci), SVGImage: true}
		var fixedPage *book.FixedPage
		if page, ok := fixedPages[ci]; ok && (entry.mime == "application/xhtml+xml" || entry.mime == "text/html" || entry.mime == "") {
			page.Width, page.Height = xhtmlViewport(ctx, raw)
			if page.Width > 0 && page.Height > 0 {
				fixedPage = &page
				if page.Width <= 8192 && page.Height <= 8192 && page.Width*page.Height <= 24<<20 {
					policy.Fixed = &content.FixedHTML{}
					if entry.mime == "application/xhtml+xml" {
						policy.Stylesheet = func(ref string, limit int64) (string, bool) {
							if strings.ContainsAny(ref, "?#") || strings.TrimSpace(ref) == "" {
								return "", false
							}
							filename, _, ok := resolve(entry.filename, ref)
							if !ok || !stylesheets[filename] {
								return "", false
							}
							limit = min(limit, h.options.MaxResourceBytes)
							raw, err := c.read(filename, limit)
							if err != nil || int64(len(raw)) > limit {
								return "", false
							}
							return string(raw), true
						}
					}
				}
			}
		}
		policy.Image = func(ref string) string {
			filename, _, ok := resolve(entry.filename, ref)
			if !ok {
				return ""
			}
			id := readImage(filename)
			if id == "" {
				return ""
			}
			return "bookres://" + id
		}
		policy.Link = func(ref string) string {
			filename, fragment, ok := resolve(entry.filename, ref)
			if !ok {
				return ""
			}
			target, ok := chapterByFile[filename]
			if !ok {
				return ""
			}
			suffix := ""
			if fragment != "" {
				suffix = (&url.URL{Fragment: fragment}).String()
			}
			if target == ci && fragment != "" {
				return suffix
			}
			return fmt.Sprintf("bookchapter://%d%s", target, suffix)
		}
		safe, blocks, e := content.HTML(ctx, markup, policy)
		if e != nil {
			return nil, e
		}
		title := strings.TrimSuffix(path.Base(entry.filename), path.Ext(entry.filename))
		for _, b := range blocks {
			if b.Kind == "heading" && b.Text != "" {
				title = b.Text
				break
			}
		}
		if policy.Fixed != nil {
			fixedPage.InlineLayout, fixedPage.BodyStyle = policy.Fixed.Supported, policy.Fixed.BodyStyle
		}
		d.Chapters = append(d.Chapters, book.Chapter{ID: fmt.Sprintf("c%d", ci), Title: title, HTML: safe, Blocks: blocks, FixedPage: fixedPage})
	}
	pairFixedPages(d.Chapters, defaultPage.Direction)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, entry := range c.order {
		if hasProperty(entry.properties, "nav") {
			raw, e := c.read(entry.filename, h.options.MaxFileBytes)
			if e != nil {
				warn("Оглавление EPUB: " + e.Error())
				continue
			}
			d.TOC, e = navTOC(ctx, raw, entry.filename, chapterByFile)
			if e != nil {
				warn("Оглавление EPUB: " + e.Error())
			}
			if len(d.TOC) > 0 {
				break
			}
		}
	}
	if len(d.TOC) == 0 {
		if ncx, ok := c.manifest[spine.Attribute("toc")]; ok {
			raw, e := c.read(ncx.filename, h.options.MaxFileBytes)
			if e == nil {
				d.TOC, e = ncxTOC(ctx, raw, ncx.filename, chapterByFile)
			}
			if e != nil {
				warn("Оглавление NCX: " + e.Error())
			}
		}
	}
	if len(d.TOC) == 0 {
		for ci, ch := range d.Chapters {
			d.TOC = append(d.TOC, book.TOCEntry{Title: ch.Title, Chapter: ci, Level: 0})
		}
		warn("Авторское оглавление отсутствует; показан порядок разделов EPUB.")
	}
	for _, entry := range d.TOC {
		if entry.Anchor == "" && entry.Chapter >= 0 && entry.Chapter < len(d.Chapters) {
			d.Chapters[entry.Chapter].Title = entry.Title
		}
	}
	return d, ctx.Err()
}
func hasProperty(value, key string) bool {
	for _, p := range strings.Fields(value) {
		if p == key {
			return true
		}
	}
	return false
}

// normalizeXHTML закрывает пустые текстовые элементы XHTML до передачи в разборщик HTML.
func normalizeXHTML(ctx context.Context, raw []byte) ([]byte, error) {
	if !bytes.Contains(raw, []byte("/>")) {
		return raw, ctx.Err()
	}
	tokens := html.NewTokenizer(content.Reader{Context: ctx, Source: bytes.NewReader(raw)})
	var result []byte
	offset, written := 0, 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		kind := tokens.Next()
		if kind == html.ErrorToken {
			if err := tokens.Err(); err != io.EOF {
				return nil, err
			}
			if written == 0 {
				return raw, nil
			}
			return append(result, raw[written:]...), nil
		}
		offset += len(tokens.Raw())
		if kind != html.SelfClosingTagToken {
			continue
		}
		name, _ := tokens.TagName()
		switch string(name) {
		case "title", "style", "script", "textarea", "iframe", "noembed", "noframes", "noscript", "xmp":
			tokens.NextIsNotRawText()
			result = append(result, raw[written:offset]...)
			result = append(result, '<', '/')
			result = append(result, name...)
			result = append(result, '>')
			written = offset
		}
	}
}

// resolve допускает переход к родительскому каталогу только внутри EPUB-контейнера.
func resolve(base, ref string) (string, string, bool) {
	if strings.ContainsAny(ref, "\\\x00") {
		return "", "", false
	}
	u, err := url.Parse(strings.TrimSpace(ref))
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "", "", false
	}
	decoded := u.Path
	if strings.ContainsAny(decoded, "\\\x00") || strings.HasPrefix(decoded, "/") {
		return "", "", false
	}
	filename := base
	if decoded != "" {
		filename = path.Clean(path.Join(path.Dir(base), decoded))
	}
	if filename == "" || filename == "." || filename == ".." || strings.HasPrefix(filename, "../") || strings.HasPrefix(filename, "/") {
		return "", "", false
	}
	return filename, u.Fragment, true
}
func nodeAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key || a.Key == "epub:"+key {
			return a.Val
		}
	}
	return ""
}
func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node, int)
	walk = func(x *html.Node, depth int) {
		if depth > 128 {
			return
		}
		if x.Type == html.TextNode {
			b.WriteString(x.Data)
			return
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			walk(c, depth+1)
		}
	}
	walk(n, 0)
	return strings.Join(strings.Fields(b.String()), " ")
}
func navTOC(ctx context.Context, raw []byte, base string, chapters map[string]int) ([]book.TOCEntry, error) {
	raw, err := normalizeXHTML(ctx, raw)
	if err != nil {
		return nil, err
	}
	root, err := html.Parse(content.Reader{Context: ctx, Source: bytes.NewReader(raw)})
	if err != nil {
		return nil, err
	}
	var selected *html.Node
	var find func(*html.Node, int)
	find = func(n *html.Node, depth int) {
		if depth > 128 {
			return
		}
		if n.Type == html.ElementNode && n.Data == "nav" {
			if selected == nil || hasProperty(nodeAttr(n, "type"), "toc") || nodeAttr(n, "role") == "doc-toc" {
				selected = n
				if hasProperty(nodeAttr(n, "type"), "toc") {
					return
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			find(c, depth+1)
		}
	}
	find(root, 0)
	if selected == nil {
		return nil, nil
	}
	var result []book.TOCEntry
	var walk func(*html.Node, int, int) error
	walk = func(n *html.Node, level, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth > 128 {
			return fmt.Errorf("%w: глубина EPUB TOC", format.ErrLimit)
		}
		if n.Data == "ol" || n.Data == "ul" {
			level++
		}
		if n.Data == "a" {
			filename, fragment, ok := resolve(base, nodeAttr(n, "href"))
			if ci, exists := chapters[filename]; ok && exists {
				title := nodeText(n)
				if title != "" {
					l := level - 1
					if l < 0 {
						l = 0
					}
					result = append(result, book.TOCEntry{Title: title, Chapter: ci, Anchor: fragment, Level: l})
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if e := walk(c, level, depth+1); e != nil {
				return e
			}
		}
		return nil
	}
	err = walk(selected, 0, 0)
	return result, err
}
func ncxTOC(ctx context.Context, raw []byte, base string, chapters map[string]int) ([]book.TOCEntry, error) {
	root, err := content.XML(ctx, raw)
	if err != nil {
		return nil, err
	}
	nav := root.Child("navMap")
	if nav == nil {
		return nil, nil
	}
	var result []book.TOCEntry
	var walk func(*content.Node, int)
	walk = func(n *content.Node, level int) {
		for _, point := range n.Children("navPoint") {
			if dest := point.Child("content"); dest != nil {
				filename, fragment, ok := resolve(base, dest.Attribute("src"))
				if ci, exists := chapters[filename]; ok && exists {
					title := point.Child("navLabel").Child("text").Text()
					if title != "" {
						result = append(result, book.TOCEntry{Title: title, Chapter: ci, Anchor: fragment, Level: level})
					}
				}
			}
			walk(point, level+1)
		}
	}
	walk(nav, 0)
	return result, ctx.Err()
}
