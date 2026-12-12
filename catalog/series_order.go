package catalog

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
)

// SeriesOrderPage содержит записи в порядке каталожных номеров и первый том с файлом.
type SeriesOrderPage struct {
	Page[Record]
	Start           *Record   `json:"start"`
	RepeatedNumbers []float64 `json:"repeated_numbers"`
}

// SeriesOrder сохраняет отличия между записями с одинаковым номером и ненумерованными книгами.
func (s *Store) SeriesOrder(ctx context.Context, q Query) (SeriesOrderPage, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 60
	}
	out := SeriesOrderPage{
		Page:            Page[Record]{Items: []Record{}, Limit: min(limit, 200), Offset: max(q.Offset, 0)},
		RepeatedNumbers: []float64{},
	}
	if strings.TrimSpace(q.Series) == "" {
		return out, errors.New("укажите название серии")
	}

	where, params, err := scopedWhere(ctx, Query{
		Series: q.Series, SeriesGroup: q.SeriesGroup, SeriesAuthor: q.SeriesAuthor, SeriesLanguage: q.SeriesLanguage,
		IncludeDeleted: q.IncludeDeleted, Availability: q.Availability,
	})
	if err != nil {
		return out, err
	}
	from := ` FROM books b INDEXED BY books_series_lookup`
	number := seriesVolumeNumber("b")
	order := seriesPosition("b")
	numbered := number + `>0`
	comic := q.SeriesGroup != "" && q.SeriesGroup != booksSeriesGroup
	if comic {
		number = comicIssue("b")
		order = comicPosition("b")
		numbered = number + `<>''`
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()

	if err := tx.QueryRowContext(ctx, `SELECT count(*)`+from+where, params...).Scan(&out.Total); err != nil || out.Total == 0 {
		return out, err
	}
	if !comic {
		repeats, err := tx.QueryContext(ctx, `SELECT `+number+` AS volume`+from+where+`
		GROUP BY volume HAVING volume>0 AND count(*)>1 ORDER BY volume`, params...)
		if err != nil {
			return out, err
		}
		defer repeats.Close()
		for repeats.Next() {
			var volume float64
			if err := repeats.Scan(&volume); err != nil {
				return out, err
			}
			out.RepeatedNumbers = append(out.RepeatedNumbers, volume)
		}
		if err := repeats.Err(); err != nil {
			return out, err
		}
		repeats.Close()
	}

	withState := `SELECT ` + recordColumns + from + readingJoin + where
	args := append([]any{ProfileID(ctx)}, params...)
	first, err := scanRecord(tx.QueryRowContext(ctx, withState+
		` AND b.index_present=1 AND b.index_deleted=0 AND b.availability IN ('present','unknown') AND `+numbered+`
		ORDER BY `+number+`,b.availability<>'present',`+cardHasDetails+` DESC,b.title_norm,b.id LIMIT 1`, args...))
	if err == nil {
		out.Start = &first
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}

	if int64(out.Offset) >= out.Total {
		return out, nil
	}
	rows, err := tx.QueryContext(ctx, withState+` ORDER BY `+order+
		` LIMIT ? OFFSET ?`, append(slices.Clone(args), out.Limit, out.Offset)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		book, err := scanRecord(rows)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, book)
	}
	return out, rows.Err()
}
