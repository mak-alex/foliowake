package epub

import (
	"bytes"
	"context"
	"encoding/xml"
	"strconv"
	"strings"

	"libreshelf/book"
	"libreshelf/format/internal/content"
)

func renditionSpread(value string) string {
	switch value {
	case "none", "landscape", "portrait", "both", "auto":
		return value
	}
	return ""
}

func spinePage(page book.FixedPage, ref *content.Node) book.FixedPage {
	page.Auxiliary = ref.Attribute("linear") == "no"
	for _, property := range strings.Fields(ref.Attribute("properties")) {
		switch property {
		case "page-spread-left", "rendition:page-spread-left":
			page.Placement = "left"
		case "page-spread-right", "rendition:page-spread-right":
			page.Placement = "right"
		case "rendition:page-spread-center":
			page.Placement = "center"
		default:
			if value, ok := strings.CutPrefix(property, "rendition:spread-"); ok {
				if spread := renditionSpread(value); spread != "" {
					page.Spread = spread
				}
			}
		}
	}
	if page.Placement == "center" {
		page.Spread = "none"
	}
	return page
}

func xhtmlViewport(ctx context.Context, raw []byte) (int, int) {
	decoder := xml.NewDecoder(content.Reader{Context: ctx, Source: bytes.NewReader(raw)})
	depth, inHead := 0, false
	for {
		token, err := decoder.Token()
		if err != nil {
			return 0, 0
		}
		switch n := token.(type) {
		case xml.StartElement:
			depth++
			if depth == 1 && n.Name.Local != "html" {
				return 0, 0
			}
			if depth == 2 {
				inHead = n.Name.Local == "head"
				if !inHead {
					return 0, 0
				}
			}
			if !inHead || depth != 3 || n.Name.Local != "meta" {
				continue
			}
			var name, value string
			for _, attr := range n.Attr {
				if attr.Name.Space != "" {
					continue
				}
				switch attr.Name.Local {
				case "name":
					name = attr.Value
				case "content":
					value = attr.Value
				}
			}
			if strings.EqualFold(name, "viewport") {
				return viewportSize(value)
			}
		case xml.EndElement:
			if inHead && depth == 2 {
				return 0, 0
			}
			depth--
		}
	}
}

func viewportSize(value string) (width, height int) {
	if len(value) > 1024 {
		return 0, 0
	}
	for _, entry := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ';' }) {
		key, raw, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		size, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 16)
		if err != nil || size == 0 {
			continue
		}
		switch strings.TrimSpace(key) {
		case "width":
			width = int(size)
		case "height":
			height = int(size)
		}
	}
	return width, height
}
