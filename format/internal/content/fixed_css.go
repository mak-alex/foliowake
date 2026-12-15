package content

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const (
	maxFixedSheetBytes = 32 << 10
	maxFixedSheets     = 4
	maxFixedRules      = 256
	maxFixedMatches    = 1 << 20
)

// shortcut: только составные селекторы без комбинаторов, расширять с проверкой каскада.
var fixedSelectorPattern = regexp.MustCompile(`^(?:[a-z][a-z0-9-]*)?(?:[.#]-?[A-Za-z_][A-Za-z0-9_-]*)*$`)

type fixedRule struct {
	tag, id, style string
	classes        []string
	specificity    int
}

func fixedCSS(ctx context.Context, root *html.Node, load func(string, int64) (string, bool)) ([]fixedRule, bool) {
	var rules []fixedRule
	htmlElement := root.FirstChild
	for htmlElement != nil && htmlElement.Data != "html" {
		htmlElement = htmlElement.NextSibling
	}
	if htmlElement == nil {
		return nil, true
	}
	head := htmlElement.FirstChild
	for head != nil && head.Data != "head" {
		head = head.NextSibling
	}
	if head == nil {
		return nil, true
	}
	sheets := 0
	for node := head.FirstChild; node != nil; node = node.NextSibling {
		if ctx.Err() != nil {
			return nil, false
		}
		if node.Type != html.ElementNode || node.Data != "link" {
			continue
		}
		sheets++
		if load == nil || sheets > maxFixedSheets || !fixedStylesheetLink(node) {
			return nil, false
		}
		raw, ok := load(attribute(node, "href"), maxFixedSheetBytes)
		if !ok {
			return nil, false
		}
		rules, ok = appendFixedRules(rules, raw)
		if !ok {
			return nil, false
		}
	}
	slices.SortStableFunc(rules, func(a, b fixedRule) int { return cmp.Compare(a.specificity, b.specificity) })
	return rules, true
}

func fixedStylesheetLink(node *html.Node) bool {
	for _, attr := range node.Attr {
		if attr.Namespace != "" {
			return false
		}
		switch attr.Key {
		case "rel", "href", "type", "media":
		default:
			return false
		}
	}
	kind := strings.TrimSpace(attribute(node, "type"))
	media := strings.TrimSpace(attribute(node, "media"))
	return strings.EqualFold(strings.TrimSpace(attribute(node, "rel")), "stylesheet") &&
		(kind == "" || strings.EqualFold(kind, "text/css")) &&
		(media == "" || strings.EqualFold(media, "all"))
}

func appendFixedRules(rules []fixedRule, raw string) ([]fixedRule, bool) {
	if len(raw) > maxFixedSheetBytes || !utf8.ValidString(raw) {
		return nil, false
	}
	raw = strings.TrimPrefix(raw, "\ufeff")
	var clean strings.Builder
	for {
		before, after, comment := strings.Cut(raw, "/*")
		clean.WriteString(before)
		if !comment {
			break
		}
		var closed bool
		_, raw, closed = strings.Cut(after, "*/")
		if !closed {
			return nil, false
		}
		clean.WriteByte(' ')
	}
	rest := clean.String()
	for _, r := range rest {
		switch r {
		case '\t', '\n', '\r', '\f':
		default:
			if r < ' ' || r > '~' {
				return nil, false
			}
		}
	}
	rest = strings.TrimSpace(rest)
	for rest != "" {
		selectors, after, open := strings.Cut(rest, "{")
		body, next, closeRule := strings.Cut(after, "}")
		if !open || !closeRule {
			return nil, false
		}
		style, ok := fixedInlineStyle(body)
		if !ok {
			return nil, false
		}
		for _, selector := range strings.Split(selectors, ",") {
			selector = strings.TrimSpace(selector)
			rule, ok := parseFixedSelector(selector)
			if !ok || len(rules) >= maxFixedRules {
				return nil, false
			}
			rule.style = style
			rules = append(rules, rule)
		}
		rest = strings.TrimSpace(next)
	}
	return rules, true
}

func parseFixedSelector(selector string) (fixedRule, bool) {
	if selector == "" || len(selector) > 128 || !fixedSelectorPattern.MatchString(selector) {
		return fixedRule{}, false
	}
	cut := strings.IndexAny(selector, ".#")
	if cut == -1 {
		return fixedRule{tag: selector, specificity: 1}, true
	}
	rule := fixedRule{tag: selector[:cut]}
	if rule.tag != "" {
		rule.specificity = 1
	}
	for selector = selector[cut:]; selector != ""; {
		prefix := selector[0]
		name := selector[1:]
		next := strings.IndexAny(name, ".#")
		selector = ""
		if next != -1 {
			selector, name = name[next:], name[:next]
		}
		if prefix == '#' {
			if rule.id != "" {
				return fixedRule{}, false
			}
			rule.id = name
			rule.specificity += 1 << 16
		} else {
			rule.classes = append(rule.classes, name)
			rule.specificity += 1 << 8
		}
	}
	return rule, true
}

func fixedNodeCSS(node *html.Node, rules []fixedRule, inline string) string {
	id := attribute(node, "id")
	classes := strings.FieldsFunc(attribute(node, "class"), func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f'
	})
	var values map[string]string
	apply := func(style string) {
		if values == nil {
			values = make(map[string]string)
		}
		for declaration := range strings.SplitSeq(style, ";") {
			if key, value, ok := strings.Cut(declaration, ":"); ok {
				values[key] = value
			}
		}
	}
	for _, rule := range rules {
		if rule.style == "" || rule.tag != "" && rule.tag != node.Data || rule.id != "" && rule.id != id {
			continue
		}
		if slices.ContainsFunc(rule.classes, func(class string) bool { return !slices.Contains(classes, class) }) {
			continue
		}
		apply(rule.style)
	}
	if values == nil {
		return inline
	}
	apply(inline)
	merged := make([]string, 0, len(values))
	for key, value := range values {
		merged = append(merged, key+":"+value)
	}
	slices.Sort(merged)
	return strings.Join(merged, ";")
}
