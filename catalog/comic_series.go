package catalog

import (
	"database/sql/driver"
	"encoding/json"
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
