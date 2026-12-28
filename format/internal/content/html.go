package content

import (
	"bytes"
	"context"
	"fmt"
	"golang.org/x/net/html"
	"libreshelf/book"
	"libreshelf/format"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// HTMLPolicy разрешает только заранее подготовленные локальные ресурсы и переходы.
type HTMLPolicy struct {
	Prefix     string
	Link       func(string) string
	Image      func(string) string
	SVGImage   bool
	Fixed      *FixedHTML
	Stylesheet func(string, int64) (string, bool)
}

var allowed = map[string]bool{"p": true, "div": true, "span": true, "section": true, "article": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "blockquote": true, "pre": true, "code": true, "strong": true, "em": true, "b": true, "i": true, "s": true, "u": true, "sup": true, "sub": true, "mark": true, "ul": true, "ol": true, "li": true, "table": true, "thead": true, "tbody": true, "tfoot": true, "tr": true, "th": true, "td": true, "caption": true, "hr": true, "br": true, "img": true, "a": true, "small": true, "dl": true, "dt": true, "dd": true, "ruby": true, "rt": true, "rp": true}
var discarded = map[string]bool{"head": true, "script": true, "style": true, "iframe": true, "object": true, "embed": true, "svg": true, "math": true, "form": true, "input": true, "button": true, "select": true, "textarea": true, "audio": true, "video": true, "source": true, "canvas": true, "template": true, "noscript": true}

// HTML удаляет активное содержимое, внешние загрузки и авторские CSS-правила.
func HTML(ctx context.Context, source string, policy HTMLPolicy) (string, []book.Block, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	parsed, err := html.Parse(Reader{ctx, strings.NewReader(source)})
	if err != nil {
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}
		return "", nil, fmt.Errorf("%w: HTML: %v", format.ErrMalformed, err)
	}
	if policy.Fixed != nil {
		*policy.Fixed = fixedStyles(ctx, parsed, policy.Image, policy.Stylesheet)
	}
	root := &html.Node{Type: html.ElementNode, Data: "div"}
	count := 0
	var copyNode func(*html.Node, *html.Node, int) error
	copyNode = func(src, dst *html.Node, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		count++
		if count > 300000 || depth > 128 {
			return fmt.Errorf("%w: слишком сложный HTML", format.ErrLimit)
		}
		if src.Type == html.TextNode {
			dst.AppendChild(&html.Node{Type: html.TextNode, Data: strings.Map(safeRune, src.Data)})
			return nil
		}
		if src.Type == html.CommentNode || src.Type == html.DoctypeNode {
			return nil
		}
		tag := strings.ToLower(src.Data)
		if tag == "svg" && policy.SVGImage && policy.Image != nil {
			image := svgRasterImage(src)
			if policy.Fixed != nil && policy.Fixed.Supported {
				image = fixedRasterImage(src)
			}
			if image != nil {
				return copyNode(image, dst, depth+1)
			}
		}
		// В EPUB 3 якорь сноски часто принадлежит самому aside.
		if tag == "aside" {
			tag = "div"
		}
		if discarded[tag] {
			return nil
		}
		target := dst
		if src.Type == html.ElementNode && allowed[tag] {
			n := &html.Node{Type: html.ElementNode, Data: tag}
			for _, a := range src.Attr {
				key := strings.ToLower(a.Key)
				switch key {
				case "style":
					if policy.Fixed != nil && policy.Fixed.Supported {
						if style, ok := fixedInlineStyle(a.Val); ok && style != "" {
							n.Attr = append(n.Attr, html.Attribute{Key: "style", Val: style})
						}
					}
				case "id":
					if goodID(a.Val) {
						n.Attr = append(n.Attr, html.Attribute{Key: "id", Val: a.Val})
					}
				case "title", "alt":
					if len(a.Val) <= 4096 {
						n.Attr = append(n.Attr, html.Attribute{Key: key, Val: strings.Map(safeRune, a.Val)})
					}
				case "dir":
					if a.Val == "rtl" || a.Val == "ltr" || a.Val == "auto" {
						n.Attr = append(n.Attr, html.Attribute{Key: key, Val: a.Val})
					}
				case "lang":
					if len(a.Val) < 64 && !strings.ContainsAny(a.Val, "<>\"'\n\r") {
						n.Attr = append(n.Attr, html.Attribute{Key: key, Val: a.Val})
					}
				case "colspan", "rowspan", "start":
					value, e := strconv.Atoi(a.Val)
					if e == nil && value > 0 && value <= 1000 {
						n.Attr = append(n.Attr, html.Attribute{Key: key, Val: strconv.Itoa(value)})
					}
				case "role", "epub:type":
					if tag == "a" && attribute(n, "role") == "" {
						for _, value := range strings.Fields(a.Val) {
							if key == "role" && value == "doc-noteref" || key == "epub:type" && value == "noteref" {
								n.Attr = append(n.Attr, html.Attribute{Key: "role", Val: "doc-noteref"})
								break
							}
						}
					}
				case "href":
					if tag == "a" && policy.Link != nil {
						resolved := policy.Link(a.Val)
						if goodLink(resolved) {
							n.Attr = append(n.Attr, html.Attribute{Key: "href", Val: resolved})
						}
					}
				case "src":
					if tag == "img" && policy.Image != nil {
						resolved := policy.Image(a.Val)
						if goodResource(resolved) {
							n.Attr = append(n.Attr, html.Attribute{Key: "src", Val: resolved})
						}
					}
				}
			}
			if tag == "img" && attribute(n, "src") == "" {
				alt := attribute(n, "alt")
				if alt != "" {
					dst.AppendChild(&html.Node{Type: html.TextNode, Data: "[" + alt + "]"})
				}
				return nil
			}
			dst.AppendChild(n)
			target = n
		}
		for child := src.FirstChild; child != nil; child = child.NextSibling {
			if err := copyNode(child, target, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := copyNode(parsed, root, 0); err != nil {
		return "", nil, err
	}
	blocks := makeBlocks(root, policy.Prefix)
	var output bytes.Buffer
	for n := root.FirstChild; n != nil; n = n.NextSibling {
		if err := html.Render(&output, n); err != nil {
			return "", nil, err
		}
	}
	return output.String(), blocks, ctx.Err()
}

// svgRasterImage заменяет контейнер одной растровой иллюстрации обычным элементом HTML.
func svgRasterImage(svg *html.Node) *html.Node {
	if svg.Type != html.ElementNode || svg.Namespace != "svg" {
		return nil
	}
	var image *html.Node
	for child := svg.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.CommentNode || child.Type == html.TextNode && strings.TrimSpace(child.Data) == "" {
			continue
		}
		if child.Type != html.ElementNode || child.Namespace != "svg" || child.Data != "image" || image != nil {
			return nil
		}
		image = child
	}
	if image == nil {
		return nil
	}
	href := attribute(image, "href")
	if href == "" {
		return nil
	}
	alt := attribute(image, "alt")
	if alt == "" {
		alt = attribute(svg, "aria-label")
	}
	return &html.Node{Type: html.ElementNode, Data: "img", Attr: []html.Attribute{
		{Key: "id", Val: attribute(svg, "id")},
		{Key: "alt", Val: alt},
		{Key: "src", Val: href},
	}}
}

func safeRune(r rune) rune {
	if r == '\n' || r == '\r' || r == '\t' || !unicode.IsControl(r) {
		return r
	}
	return -1
}
func goodID(s string) bool {
	if s == "" || len(s) > 256 {
		return false
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}
func goodResource(s string) bool {
	if !strings.HasPrefix(s, "bookres://") {
		return false
	}
	id := strings.TrimPrefix(s, "bookres://")
	if len(id) != 64 {
		return false
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
func goodLink(s string) bool {
	if strings.HasPrefix(s, "#") {
		return len(s) > 1 && len(s) < 1024
	}
	u, e := url.Parse(s)
	if e != nil || u.Scheme != "bookchapter" || u.User != nil || u.Path != "" || u.RawQuery != "" {
		return false
	}
	n, e := strconv.Atoi(u.Host)
	return e == nil && n >= 0
}
func attribute(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func textOf(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		if x.Type == html.TextNode {
			b.WriteString(x.Data)
			return
		}
		if x.Data == "br" {
			b.WriteByte('\n')
			return
		}
		if x.Data == "img" {
			if a := attribute(x, "alt"); a != "" {
				b.WriteString("[" + a + "]")
			}
			return
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		switch x.Data {
		case "p", "div", "li", "blockquote", "tr", "h1", "h2", "h3", "h4", "h5", "h6":
			b.WriteByte('\n')
		case "td", "th":
			b.WriteByte('\t')
		}
	}
	walk(n)
	return b.String()
}
func makeBlocks(root *html.Node, prefix string) []book.Block {
	if prefix == "" {
		prefix = "c0"
	}
	used := make(map[string]bool)
	var scan func(*html.Node)
	scan = func(n *html.Node) {
		if id := attribute(n, "id"); id != "" {
			used[id] = true
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			scan(c)
		}
	}
	scan(root)
	var blocks []book.Block
	add := func(n *html.Node, kind, text string) {
		if kind != "pre" {
			text = strings.TrimSpace(text)
		}
		if strings.TrimSpace(text) == "" {
			return
		}
		if kind != "pre" && kind != "table-row" {
			text = strings.Join(strings.Fields(text), " ")
		}
		id := attribute(n, "id")
		if id == "" {
			for i := len(blocks); ; i++ {
				id = fmt.Sprintf("%s-b%d", prefix, i)
				if !used[id] {
					break
				}
			}
			used[id] = true
			if n.Type == html.ElementNode {
				n.Attr = append(n.Attr, html.Attribute{Key: "id", Val: id})
			}
		}
		blocks = append(blocks, book.Block{ID: id, Kind: kind, Text: text})
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			if strings.TrimSpace(n.Data) != "" {
				p := &html.Node{Type: html.ElementNode, Data: "span"}
				if n.Parent != nil {
					parent := n.Parent
					parent.InsertBefore(p, n)
					parent.RemoveChild(n)
					p.AppendChild(n)
					add(p, "paragraph", n.Data)
				}
			}
			return
		}
		kind := ""
		switch n.Data {
		case "h1", "h2", "h3", "h4", "h5", "h6":
			kind = "heading"
		case "p", "dt", "dd", "caption":
			kind = "paragraph"
		case "li":
			kind = "list-item"
		case "blockquote":
			kind = "quote"
		case "pre":
			kind = "pre"
		case "tr":
			kind = "table-row"
		case "img":
			kind = "image"
		}
		if kind != "" {
			text := textOf(n)
			if kind == "image" {
				text = "[Изображение"
				if a := attribute(n, "alt"); a != "" {
					text += ": " + a
				}
				text += "]"
			}
			add(n, kind, text)
			return
		}
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			walk(c)
			c = next
		}
	}
	walk(root)
	return blocks
}
