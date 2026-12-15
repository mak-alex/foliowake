package catalog

import (
	"database/sql/driver"
	"encoding/json"
	"strings"
	"sync"

	"libreshelf/book"
	"libreshelf/source"

	"modernc.org/sqlite"
)

const booksSeriesGroup = "books"

var registerComicQueries = sync.OnceValue(func() error {
	if err := sqlite.RegisterDeterministicScalarFunction("comic_group", 3, func(_ *sqlite.FunctionContext, fields []driver.Value) (driver.Value, error) {
		var metadata book.Metadata
		var location source.Locator
		if err := json.Unmarshal([]byte(fields[0].(string)), &metadata); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(fields[2].(string)), &location); err != nil {
			return nil, err
		}
		return source.ComicSeriesGroup(metadata, fields[1].(string), location), nil
	}); err != nil {
		return err
	}
	if err := sqlite.RegisterDeterministicScalarFunction("comic_issue", 2, func(_ *sqlite.FunctionContext, fields []driver.Value) (driver.Value, error) {
		return book.ComicIssueKey(fields[0].(string), fields[1].(float64)), nil
	}); err != nil {
		return err
	}
	return sqlite.RegisterDeterministicScalarFunction("comic_series_name", 1, func(_ *sqlite.FunctionContext, fields []driver.Value) (driver.Value, error) {
		return book.ComicSeriesNameKey(fields[0].(string)), nil
	})
})

func comicFormats(alias string) string { return alias + `.format IN ('cbr','cbz')` }

// SetComicSeriesAliasRules подключает настройки до начала запросов к каталогу.
func (s *Store) SetComicSeriesAliasRules(load func() map[string][]book.ComicSeriesAlias) {
	s.comicSeriesAliasRules = load
}

func (s *Store) comicAliasRules() map[string][]book.ComicSeriesAlias {
	if s.comicSeriesAliasRules == nil {
		return nil
	}
	return s.comicSeriesAliasRules()
}

type comicAliasMatch struct{ source, series string }

func confirmedComicMatches(rules map[string][]book.ComicSeriesAlias, key string, literal bool) []comicAliasMatch {
	if key == "" {
		return nil
	}
	var matches []comicAliasMatch
	for sourceID, aliases := range rules {
		for _, alias := range aliases {
			if (literal || alias.Variant != alias.Series) && book.ComicSeriesNameKey(alias.Variant) == key {
				matches = append(matches, comicAliasMatch{source: sourceID, series: alias.Series})
				break
			}
		}
	}
	return matches
}

func attachComicAliases(record *Record, rules map[string][]book.ComicSeriesAlias) {
	aliases := rules[record.SourceID]
	if len(aliases) == 0 || (record.Format != "cbz" && record.Format != "cbr") || record.Metadata.Series == "" {
		return
	}
	for _, alias := range aliases {
		if alias.Series == record.Metadata.Series {
			record.SeriesAliases = append(record.SeriesAliases, alias.Variant)
		}
	}
}

// appendComicAliasRows добавляет индексированные выпуски только при подтверждённом совпадении.
func appendComicAliasRows(query string, args []any, aliases []comicAliasMatch, volume string) (string, []any) {
	if len(aliases) == 0 {
		return query, args
	}
	aliasRow := `SELECT comic.rowid FROM books comic INDEXED BY books_comic_alias_lookup
		WHERE comic.format IN ('cbr','cbz') AND comic_series_name(CAST(comic.series AS TEXT))=? AND comic.source_id=? AND comic.series=?`
	if volume != "" {
		aliasRow += ` AND json_extract(comic.metadata,'$.series_volume')=?`
	}
	for _, alias := range aliases {
		args = append(args, book.ComicSeriesNameKey(alias.series), alias.source, alias.series)
		if volume != "" {
			args = append(args, volume)
		}
	}
	// Вложенная выборка сохраняет независимый предел UNION для каждого ключа.
	return query + ` UNION ALL SELECT * FROM (` + aliasRow + strings.Repeat(` UNION ALL `+aliasRow, len(aliases)-1) + `)`, args
}

func comicGroup(alias string) string {
	return `comic_group(CAST(` + alias + `.metadata AS TEXT),CAST(` + alias + `.source_id AS TEXT),CAST(` + alias + `.location AS TEXT))`
}

func comicIssue(alias string) string {
	return `comic_issue(CAST(COALESCE(json_extract(` + alias + `.metadata,'$.series_number'),'') AS TEXT),` +
		`CAST(COALESCE(json_extract(` + alias + `.metadata,'$.series_index'),0) AS REAL))`
}

func comicPosition(alias string) string {
	key := comicIssue(alias)
	return key + `='',` + key + `,` + alias + `.title_norm,` + alias + `.id`
}
