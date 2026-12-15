package content

import (
	"context"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// FixedHTML допускает только автономную разметку с ограниченными встроенными стилями.
type FixedHTML struct {
	Supported bool
	BodyStyle string
}

func fixedStyles(ctx context.Context, root *html.Node, image func(string) string) FixedHTML {
	result := FixedHTML{Supported: true}
	visited := 0
	var visit func(*html.Node, int) bool
	visit = func(node *html.Node, depth int) bool {
		visited++
		if depth > 128 || visited > 300000 || ctx.Err() != nil {
			return false
		}
		if node.Type == html.ElementNode {
			tag := node.Data
			if tag == "svg" {
				raster := fixedRasterImage(node)
				return raster != nil && image != nil && image(attribute(raster, "src")) != ""
			}
			switch tag {
			case "html", "head", "body", "meta", "title":
			default:
				if !allowed[tag] || node.Namespace != "" {
					return false
				}
			}
			for _, attr := range node.Attr {
				switch attr.Key {
				case "style":
					style, ok := fixedInlineStyle(attr.Val)
					if !ok || (!allowed[tag] && tag != "body") {
						return false
					}
					if tag == "body" {
						result.BodyStyle = style
					}
				case "align", "valign", "width", "height", "srcset", "hidden", "http-equiv", "background":
					return false
				case "dir":
					if tag == "html" || tag == "body" {
						return false
					}
				case "src":
					if tag != "img" || image == nil || image(attr.Val) == "" {
						return false
					}
				}
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			if !visit(child, depth+1) {
				return false
			}
		}
		return true
	}
	if !visit(root, 0) {
		return FixedHTML{}
	}
	return result
}

func fixedInlineStyle(raw string) (string, bool) {
	if len(raw) > 1024 {
		return "", false
	}
	var declarations []string
	for _, rule := range strings.Split(raw, ";") {
		if strings.TrimSpace(rule) == "" {
			continue
		}
		key, value, ok := strings.Cut(rule, ":")
		if !ok {
			return "", false
		}
		key, value = strings.ToLower(strings.TrimSpace(key)), strings.ToLower(strings.TrimSpace(value))
		switch key {
		case "object-fit":
			if value != "contain" {
				return "", false
			}
		case "position":
			if value != "absolute" && value != "relative" {
				return "", false
			}
		case "left", "right", "top", "bottom", "width", "height", "margin", "padding", "font-size":
			if value != "0" {
				number, pixels := strings.CutSuffix(value, "px")
				n, err := strconv.ParseInt(number, 10, 16)
				if err != nil || !pixels || (n < 0 && (key == "width" || key == "height" || key == "padding" || key == "font-size")) {
					return "", false
				}
				value = strconv.FormatInt(n, 10) + "px"
			}
		default:
			return "", false
		}
		declarations = append(declarations, key+":"+value)
	}
	return strings.Join(declarations, ";"), true
}

// fixedRasterImage сохраняет размер SVG-обёртки одной ровно вписанной картинки.
func fixedRasterImage(svg *html.Node) *html.Node {
	raster := svgRasterImage(svg)
	if raster == nil {
		return nil
	}
	for _, attr := range svg.Attr {
		switch attr.Key {
		case "id", "aria-label", "xmlns", "xlink", "width", "height", "viewBox":
		case "preserveAspectRatio":
			if attr.Val != "xMidYMid" && attr.Val != "xMidYMid meet" {
				return nil
			}
		default:
			return nil
		}
	}
	dimension := func(raw string) string {
		number, _ := strings.CutSuffix(raw, "px")
		value, err := strconv.ParseUint(number, 10, 15)
		if err != nil || value == 0 {
			return ""
		}
		return strconv.FormatUint(value, 10)
	}
	width, height := dimension(attribute(svg, "width")), dimension(attribute(svg, "height"))
	if width == "" || height == "" {
		return nil
	}
	box := strings.Fields(strings.ReplaceAll(attribute(svg, "viewBox"), ",", " "))
	if len(box) != 4 || box[0] != "0" || box[1] != "0" || dimension(box[2]) != width || dimension(box[3]) != height {
		return nil
	}
	for child := svg.FirstChild; child != nil; child = child.NextSibling {
		if child.Type != html.ElementNode {
			continue
		}
		for _, attr := range child.Attr {
			switch attr.Key {
			case "href", "alt", "width", "height":
			case "x", "y":
				if attr.Val != "0" {
					return nil
				}
			default:
				return nil
			}
		}
		fills := func(raw, size string) bool {
			return raw == "100%" || dimension(raw) == dimension(size)
		}
		if !fills(attribute(child, "width"), box[2]) || !fills(attribute(child, "height"), box[3]) {
			return nil
		}
	}
	raster.Attr = append(raster.Attr, html.Attribute{Key: "style", Val: "width:" + width + "px;height:" + height + "px;object-fit:contain"})
	return raster
}
