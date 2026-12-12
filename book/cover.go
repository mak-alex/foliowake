package book

import (
	"encoding/xml"
	"fmt"
	"strings"
)

// PlaceholderCover строит типографическую SVG-обложку неизменного оформления по идентификатору книги.
func PlaceholderCover(id, format string, metadata Metadata) []byte {
	palettes := [][3]string{{"#102c3e", "#317f97", "#a6d8e6"}, {"#322b39", "#9c6d8a", "#ead0d8"}, {"#2e3027", "#728660", "#c8d4b4"}, {"#392c22", "#c08e4d", "#f4ddaf"}, {"#202c46", "#5c82c3", "#c8d9ff"}, {"#302d42", "#8d79b4", "#ded0f2"}}
	index := 0
	for _, b := range []byte(id) {
		index += int(b)
	}
	p := palettes[index%len(palettes)]
	title := []rune(metadata.Title)
	lines := []string{}
	for len(title) > 0 && len(lines) < 5 {
		n := 18
		if len(title) < n {
			n = len(title)
		}
		if n < len(title) {
			for i := n; i > 7; i-- {
				if title[i] == ' ' {
					n = i
					break
				}
			}
		}
		lines = append(lines, strings.TrimSpace(string(title[:n])))
		title = []rune(strings.TrimSpace(string(title[n:])))
	}
	if len(title) > 0 && len(lines) > 0 {
		lines[len(lines)-1] += "…"
	}
	var text strings.Builder
	for i, line := range lines {
		fmt.Fprintf(&text, `<tspan x="32" y="%d">%s</tspan>`, 86+i*33, escapeCoverText(line))
	}
	author := strings.Join(metadata.Authors, ", ")
	if len([]rune(author)) > 38 {
		author = string([]rune(author)[:35]) + "…"
	}
	return []byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="300" height="450" viewBox="0 0 300 450"><defs><linearGradient id="g" x2="1" y2="1"><stop stop-color="%s"/><stop offset="1" stop-color="#101722"/></linearGradient></defs><rect width="300" height="450" rx="12" fill="url(#g)"/><rect x="16" y="16" width="268" height="418" rx="5" fill="none" stroke="%s" opacity=".45"/><path d="M0 355L160 205L300 355V450H0Z" fill="%s" opacity=".17"/><circle cx="235" cy="295" r="80" fill="none" stroke="%s" opacity=".4"/><circle cx="235" cy="295" r="56" fill="none" stroke="%s" opacity=".2"/><path d="M32 38H78" stroke="%s" stroke-width="3"/><text font-family="Georgia,serif" font-size="26" fill="#f3f0e9">%s</text><text x="32" y="390" font-family="sans-serif" font-size="12" fill="%s">%s</text><text x="32" y="416" font-family="sans-serif" font-size="10" letter-spacing="3" fill="%s">%s · LIBRESHELF</text></svg>`, p[0], p[1], p[1], p[1], p[2], p[2], text.String(), p[2], escapeCoverText(author), p[2], escapeCoverText(strings.ToUpper(format))))
}

func escapeCoverText(value string) string {
	var result strings.Builder
	_ = xml.EscapeText(&result, []byte(value))
	return result.String()
}
