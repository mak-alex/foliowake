package book

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ComicIssueSearch задаёт точный номер выпуска и, при наличии, серию и том.
type ComicIssueSearch struct {
	Issue  string
	Series string
	Volume string
}

// ParseComicIssueSearch распознаёт отдельный номер с # или № в конце запроса.
func ParseComicIssueSearch(query string) (ComicIssueSearch, bool) {
	if len(query) > 2048 {
		return ComicIssueSearch{}, false
	}
	index := strings.LastIndexAny(query, "#№")
	if index < 0 {
		return ComicIssueSearch{}, false
	}
	if index > 0 {
		previous, _ := utf8.DecodeLastRuneInString(query[:index])
		if !unicode.IsSpace(previous) {
			return ComicIssueSearch{}, false
		}
	}
	_, width := utf8.DecodeRuneInString(query[index:])
	issue := ComicIssueKey(query[index+width:], 0)
	if issue == "" {
		return ComicIssueSearch{}, false
	}
	series, volume := comicSeriesAndVolume(strings.TrimSpace(query[:index]))
	return ComicIssueSearch{Issue: issue, Series: ComicSeriesNameKey(series), Volume: volume}, true
}

// Matches сопоставляет разобранный запрос с метаданными комикса.
func (q ComicIssueSearch) Matches(m Metadata, aliases ...string) bool {
	return ComicIssueKey(m.SeriesNumber, m.SeriesIndex) == q.Issue &&
		(q.Series == "" || ComicSeriesNameKey(m.Series) == q.Series ||
			slices.ContainsFunc(aliases, func(alias string) bool { return ComicSeriesNameKey(alias) == q.Series })) &&
		(q.Volume == "" || m.SeriesVolume == q.Volume)
}
