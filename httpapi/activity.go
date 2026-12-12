package httpapi

import (
	"net/http"
	"strings"
	"unicode"
)

const activityHeader = "X-LibreShelf-Activity"

func (h *handler) noteSearchActivity(r *http.Request, query string) {
	if r.Header.Get(activityHeader) != "background" && strings.ContainsFunc(query, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r)
	}) {
		h.app.MarkArchiveActivity()
	}
}
