package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const (
	discoveryHistoryLimit = 256
	discoveryGenreCount   = 8
	discoveryGenreSample  = 96
	discoveryGenreScan    = 384
	discoveryVolumeCount  = 8
)

const discoveryUnread = ` AND b.index_present=1 AND COALESCE(r.status,'unread') IN ('unread','planned') AND COALESCE(r.fraction,0)=0`

// DiscoveryItem представляет книгу или группу следующих томов с сохранением данных каталога.
type DiscoveryItem struct {
	Book       Record   `json:"book"`
	Books      []Record `json:"books,omitempty"`
	Genre      string   `json:"genre,omitempty"`
	GenreLabel string   `json:"genre_label,omitempty"`
}

type discoverySeries struct{ name, language string }

type discoveryBook struct {
	id     string
	series discoverySeries
	number float64
}

type discoveryGenre struct {
	code   string
	weight int
}

type discoveryChoice struct {
	book   discoveryBook
	genre  string
	ids    []string
	score  float64
	detail bool
}

// Discovery строит ограниченную выборку рекомендаций по истории текущего профиля.
func (s *Store) Discovery(ctx context.Context, lane, seed string, q Query) (Page[DiscoveryItem], error) {
	if q.Limit <= 0 {
		q.Limit = 12
	}
	out := Page[DiscoveryItem]{Items: []DiscoveryItem{}, Limit: min(q.Limit, 50), Offset: max(q.Offset, 0)}
	if lane != "genres" && lane != "series" && lane != "next" {
		return out, fmt.Errorf("неизвестная подборка %q", lane)
	}
	if len(seed) > 128 || len(q.Languages) > 20 {
		return out, fmt.Errorf("слишком много параметров подборки")
	}
	where, args, err := scopedWhere(ctx, Query{Languages: q.Languages, Availability: q.Availability})
	if err != nil {
		return out, err
	}
	where += discoveryUnread
	profile := ProfileID(ctx)
	args = append([]any{profile}, args...)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	genres, series, err := discoveryHistory(ctx, tx, profile)
	if err != nil {
		return out, err
	}
	var choices []discoveryChoice
	if lane == "next" {
		for _, start := range series {
			if start.number <= 0 {
				continue
			}
			ids, err := discoveryVolumes(ctx, tx, where, args, start, discoveryVolumeCount, true)
			if err != nil {
				return out, err
			}
			if len(ids) > 0 {
				choices = append(choices, discoveryChoice{ids: ids})
			}
		}
	} else {
		choices, err = discoverySamples(ctx, tx, lane, seed, where, args, genres, series)
		if err != nil {
			return out, err
		}
	}
	out.Total = int64(len(choices))
	if out.Offset >= len(choices) {
		return out, nil
	}
	choices = choices[out.Offset:min(len(choices), out.Offset+out.Limit)]
	var ids []string
	for i := range choices {
		choice := &choices[i]
		switch lane {
		case "genres":
			choice.ids = []string{choice.book.id}
		case "series":
			choice.ids, err = discoveryVolumes(ctx, tx, where, args, choice.book, 1, false)
			if err != nil {
				return out, err
			}
		}
		ids = append(ids, choice.ids...)
	}
	records, err := discoveryRecords(ctx, tx, profile, ids)
	if err != nil {
		return out, err
	}
	for _, choice := range choices {
		if len(choice.ids) == 0 {
			continue
		}
		item := DiscoveryItem{Book: records[choice.ids[0]], Genre: choice.genre}
		if lane == "next" {
			for _, id := range choice.ids {
				item.Books = append(item.Books, records[id])
			}
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

func discoveryHistory(ctx context.Context, tx *sql.Tx, profile string) ([]discoveryGenre, []discoveryBook, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT b.id,b.series,b.language,
			COALESCE(json_extract(b.metadata,'$.series_index'),0),b.genres,r.status
		FROM reading_states r CROSS JOIN books b ON b.id=r.book_id
		WHERE r.account_id=? AND `+bookVisibility+` AND (r.status IN ('reading','finished') OR r.fraction>0)
		ORDER BY r.updated_at DESC,b.id LIMIT ?`, profile, profile, discoveryHistoryLimit)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var series []discoveryBook
	positions := map[discoverySeries]int{}
	weights := map[string]int{}
	for rows.Next() {
		var item discoveryBook
		var raw, status string
		if err := rows.Scan(&item.id, &item.series.name, &item.series.language, &item.number, &raw, &status); err != nil {
			return nil, nil, err
		}
		var genres []string
		if err := json.Unmarshal([]byte(raw), &genres); err != nil {
			return nil, nil, err
		}
		for _, genre := range genres {
			if genre == "" {
				continue
			}
			weights[genre] += 2
			if status == "reading" {
				weights[genre]++
			}
		}
		if item.series.name == "" {
			continue
		}
		if index, found := positions[item.series]; !found {
			positions[item.series] = len(series)
			series = append(series, item)
		} else if item.number > series[index].number {
			series[index] = item
		}
	}
	ranked := make([]discoveryGenre, 0, len(weights))
	for genre, weight := range weights {
		ranked = append(ranked, discoveryGenre{code: genre, weight: weight})
	}
	slices.SortFunc(ranked, func(a, b discoveryGenre) int {
		if a.weight != b.weight {
			return b.weight - a.weight
		}
		return strings.Compare(a.code, b.code)
	})
	return ranked[:min(len(ranked), discoveryGenreCount)], series, rows.Err()
}

func discoverySamples(ctx context.Context, tx *sql.Tx, lane, seed, where string, args []any, genres []discoveryGenre, history []discoveryBook) ([]discoveryChoice, error) {
	if lane == "series" {
		where += ` AND b.series<>''`
	}
	started := make(map[discoverySeries]bool, len(history))
	for _, item := range history {
		started[item.series] = true
	}
	var ranked []discoveryChoice
	for _, genre := range genres {
		samples := make([]discoveryChoice, 0, discoveryGenreSample)
		pivot := ID(lane+seed, genre.code)
		for _, half := range []string{">=", "<"} {
			// Ограничение до фильтрации сохраняет время отклика при редких совпадениях.
			query := `WITH selected AS MATERIALIZED (
				SELECT book_id FROM book_genres INDEXED BY genres_lookup WHERE genre=? AND book_id` + half + `?
				ORDER BY book_id LIMIT ?
			) SELECT b.id,b.series,b.language,` + cardHasDetails + `
				FROM selected CROSS JOIN books b ON b.id=selected.book_id` + readingJoin + where + ` LIMIT ?`
			params := append([]any{genre.code, pivot, discoveryGenreScan}, args...)
			params = append(params, discoveryGenreSample-len(samples))
			rows, err := tx.QueryContext(ctx, query, params...)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				choice := discoveryChoice{genre: genre.code}
				b := &choice.book
				if err := rows.Scan(&b.id, &b.series.name, &b.series.language, &choice.detail); err != nil {
					rows.Close()
					return nil, err
				}
				if lane != "series" || !started[b.series] {
					samples = append(samples, choice)
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return nil, err
			}
			if len(samples) == discoveryGenreSample {
				break
			}
		}
		slices.SortFunc(samples, func(a, b discoveryChoice) int {
			return strings.Compare(ID(seed, a.book.id), ID(seed, b.book.id))
		})
		for i := range samples {
			samples[i].score = float64(i+1) / float64(genre.weight)
		}
		ranked = append(ranked, samples...)
	}
	slices.SortStableFunc(ranked, func(a, b discoveryChoice) int {
		switch {
		case a.detail != b.detail:
			if a.detail {
				return -1
			}
			return 1
		case a.score < b.score:
			return -1
		case a.score > b.score:
			return 1
		default:
			return 0
		}
	})
	seenBook := map[string]bool{}
	seenSeries := map[discoverySeries]bool{}
	out := ranked[:0]
	for _, choice := range ranked {
		if seenBook[choice.book.id] || (lane == "series" && seenSeries[choice.book.series]) {
			continue
		}
		seenBook[choice.book.id] = true
		seenSeries[choice.book.series] = true
		out = append(out, choice)
	}
	return out, nil
}

func discoveryVolumes(ctx context.Context, tx *sql.Tx, where string, args []any, start discoveryBook, limit int, after bool) ([]string, error) {
	number := seriesVolumeNumber("b")
	params := append(slices.Clone(args), start.series.name, start.series.language)
	where += ` AND b.series<>'' AND b.series=? AND b.language=?`
	if after {
		where += ` AND ` + number + `>?`
		params = append(params, start.number)
	}
	rows, err := tx.QueryContext(ctx, `
		WITH volumes AS (
			SELECT b.id,b.title_norm AS title,`+number+` AS number,`+cardHasDetails+` AS detail
			FROM books b INDEXED BY books_series_lookup`+readingJoin+where+`
		), editions AS (
			SELECT id,title,number,ROW_NUMBER() OVER (
				PARTITION BY number,CASE WHEN number=0 THEN title ELSE '' END ORDER BY detail DESC,title,id
			) AS edition FROM volumes
		) SELECT id FROM editions WHERE edition=1 ORDER BY number=0,number,title,id LIMIT ?`, append(params, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func discoveryRecords(ctx context.Context, tx *sql.Tx, profile string, ids []string) (map[string]Record, error) {
	result := make(map[string]Record, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	args := make([]any, 0, len(ids)+2)
	for _, id := range ids {
		args = append(args, id)
	}
	// Выборка начинается с идентификаторов страницы, чтобы не обходить весь профиль.
	values := strings.Repeat("(?),", len(ids)-1) + "(?)"
	rows, err := tx.QueryContext(ctx, `WITH selected(id) AS (VALUES `+values+`)
		SELECT `+recordColumns+` FROM selected CROSS JOIN books b ON b.id=selected.id`+readingJoin+`WHERE `+bookVisibility,
		append(args, profile, profile)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		record, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		result[record.ID] = record
	}
	return result, rows.Err()
}
