package catalog

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// streamBookFacets за один проход считает фасеты широкой гостевой выборки.
func (s *Store) streamBookFacets(ctx context.Context, out *Facets) (bool, error) {
	where, args := restrictLocalBooks(ctx, bookVisibility, []any{ProfileID(ctx)})
	where, args = restrictHiddenCopies(ctx, where, args, false)
	rows, err := s.db.QueryContext(ctx, `SELECT b.language,b.format,b.source_id,b.genres `+facetSequentialBooks+` WHERE `+where, args...)
	if err != nil {
		return false, err
	}
	defer rows.Close()

	languages, formats, sources, genres := map[string]int64{}, map[string]int64{}, map[string]int64{}, map[string]int64{}
	var total int64
	var retainedValues, retainedBytes int
	add := func(counts map[string]int64, value string) bool {
		count := counts[value]
		if count == 0 {
			retainedValues++
			retainedBytes += len(value)
			if retainedValues > 8192 || retainedBytes > 4<<20 {
				return false
			}
		}
		counts[value] = count + 1
		return true
	}
	var values []string
	for rows.Next() {
		var language, format, source string
		var raw sql.RawBytes
		if err := rows.Scan(&language, &format, &source, &raw); err != nil {
			return false, err
		}
		// Необычная запись или слишком много значений возвращают запрос к прежней агрегации SQLite.
		clear(values) // JSON null оставляет прежнее значение строки.
		values = values[:0]
		if len(raw) > 64<<10 || !utf8.Valid(raw) || json.Unmarshal(raw, &values) != nil {
			return false, nil
		}
		if !add(languages, language) || !add(formats, format) || !add(sources, source) {
			return false, nil
		}
		hasUnicodeEscape := bytes.Contains(raw, []byte(`\u`))
		slices.Sort(values)
		for _, genre := range slices.Compact(values) {
			// Go и SQLite могут по-разному прочитать такие последовательности.
			if hasUnicodeEscape && strings.ContainsAny(genre, "\x00\uFFFD") {
				return false, nil
			}
			if genre != "" && !add(genres, genre) {
				return false, nil
			}
		}
		total++
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	out.Total = total
	out.Languages = sortedFacets(languages, true)
	out.Formats = sortedFacets(formats, true)
	out.Sources = sortedFacets(sources, false)
	for genre, count := range genres {
		out.Genres = append(out.Genres, Facet{Value: genre, Label: genre, Count: count})
	}
	sort.Slice(out.Genres, func(i, j int) bool {
		if out.Genres[i].Count != out.Genres[j].Count {
			return out.Genres[i].Count > out.Genres[j].Count
		}
		return out.Genres[i].Value > out.Genres[j].Value
	})
	out.Genres = out.Genres[:min(len(out.Genres), 1000)]
	return true, nil
}
