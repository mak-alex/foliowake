package book

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ComicIssueSearch задаёт точный номер выпуска и, при наличии, серию и том.
type ComicIssueSearch struct {
	Issue         string
	Series        string
	Volume        string
	LiteralSeries string
}

// ComicIssueDetails содержит только сведения, необходимые для поиска выпуска.
type ComicIssueDetails struct {
	Series string  `json:"series"`
	Volume string  `json:"volume,omitempty"`
	Number string  `json:"number,omitempty"`
	Index  float64 `json:"index,omitempty"`
}

func (m Metadata) ComicIssueDetails() ComicIssueDetails {
	return ComicIssueDetails{m.Series, m.SeriesVolume, m.SeriesNumber, m.SeriesIndex}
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
	name := strings.TrimSpace(query[:index])
	series, volume := comicSeriesAndVolume(name)
	result := ComicIssueSearch{Issue: issue, Series: ComicSeriesNameKey(series), Volume: volume}
	if volume != "" {
		result.LiteralSeries = ComicSeriesNameKey(name)
	}
	return result, true
}

// Matches сопоставляет разобранный запрос с метаданными комикса.
func (q ComicIssueSearch) Matches(m Metadata, aliases ...string) bool {
	if ComicIssueKey(m.SeriesNumber, m.SeriesIndex) != q.Issue {
		return false
	}
	hasAlias := func(key string) bool {
		return slices.ContainsFunc(aliases, func(alias string) bool { return ComicSeriesNameKey(alias) == key })
	}
	return q.LiteralSeries != "" && hasAlias(q.LiteralSeries) ||
		(q.Series == "" || ComicSeriesNameKey(m.Series) == q.Series || hasAlias(q.Series)) &&
			(q.Volume == "" || m.SeriesVolume == q.Volume)
}
