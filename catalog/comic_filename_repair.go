package catalog

import (
	"context"
	"encoding/json"
	"time"

	"libreshelf/book"
	"libreshelf/source"
)

const inferredComicMetadata = `metadata_source='catalog' AND metadata_state IN ('basic','failed')`

// Фильтр в SELECT позволяет завершить проход по ключам даже на странице без кандидатов.
const comicFilenameRepairPage = `SELECT id,source_key,metadata,location,` + inferredComicMetadata + `,
	account_id='' AND index_present=1 AND index_deleted=0 AND availability IN ('present','unknown')
	AND metadata_state<>'manual' AND metadata_source IN ('catalog','embedded')
	AND COALESCE(json_extract(location,'$.url'),'')=''
	AND (series='' OR NOT (` + comicHasIssue + `) OR COALESCE(json_extract(metadata,'$.series_volume'),'')=''
		OR (` + inferredComicMetadata + `))
	FROM books INDEXED BY books_comic_repair_seek
	WHERE source_id=? AND source_key>? AND format IN ('cbr','cbz')
	ORDER BY source_key LIMIT 128`

// BackfillComicFilenameBatch уточняет сведения известных выпусков по имени файла.
func (s *Store) BackfillComicFilenameBatch(ctx context.Context, sourceID, after string, infer func(source.Locator, bool) book.Metadata) (next string, examined, changed int, err error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", 0, 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, comicFilenameRepairPage, sourceID, after)
	if err != nil {
		return "", 0, 0, err
	}
	defer rows.Close()
	type candidate struct {
		id       string
		metadata book.Metadata
		location source.Locator
		inferred bool
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		var metadata, location []byte
		var eligible bool
		if err = rows.Scan(&c.id, &next, &metadata, &location, &c.inferred, &eligible); err != nil {
			return "", 0, 0, err
		}
		examined++
		if !eligible {
			continue
		}
		if err = json.Unmarshal(metadata, &c.metadata); err != nil {
			return "", 0, 0, err
		}
		if err = json.Unmarshal(location, &c.location); err != nil {
			return "", 0, 0, err
		}
		candidates = append(candidates, c)
	}
	if err = rows.Err(); err != nil {
		return "", 0, 0, err
	}
	if err = rows.Close(); err != nil {
		return "", 0, 0, err
	}
	now := time.Now().UnixMilli()
	for _, c := range candidates {
		m, found := c.metadata, infer(c.location, true)
		hasIssue := m.SeriesNumber != "" || m.SeriesIndex != 0
		issueKey := book.ComicIssueKey(m.SeriesNumber, m.SeriesIndex)
		if found.Series == "" || found.SeriesNumber == "" ||
			m.SeriesVolume != "" && found.SeriesVolume != "" && m.SeriesVolume != found.SeriesVolume ||
			hasIssue && issueKey != book.ComicIssueKey(found.SeriesNumber, found.SeriesIndex) {
			continue
		}
		if m.Series != "" && book.ComicSeriesNameKey(m.Series) != book.ComicSeriesNameKey(found.Series) {
			if !c.inferred {
				continue
			}
			// Вариант меняет только название, которое и без правил выводится из этого файла.
			original := infer(c.location, false)
			if book.ComicSeriesNameKey(original.Series) != book.ComicSeriesNameKey(m.Series) ||
				hasIssue && issueKey != book.ComicIssueKey(original.SeriesNumber, original.SeriesIndex) {
				continue
			}
			m.Series = found.Series
		}
		if m.Series == "" {
			m.Series = found.Series
		}
		if m.SeriesVolume == "" {
			m.SeriesVolume = found.SeriesVolume
		}
		if !hasIssue {
			m.SeriesNumber, m.SeriesIndex = found.SeriesNumber, found.SeriesIndex
		}
		if m.Series == c.metadata.Series && m.SeriesVolume == c.metadata.SeriesVolume &&
			m.SeriesNumber == c.metadata.SeriesNumber && m.SeriesIndex == c.metadata.SeriesIndex {
			continue
		}
		if _, err = tx.ExecContext(ctx, `UPDATE books SET series=?,updated_at=MAX(updated_at+1,?),
			metadata=json_set(metadata,'$.series',?,'$.series_volume',?,'$.series_number',?,'$.series_index',?)
			WHERE id=?`, m.Series, now, m.Series, m.SeriesVolume, m.SeriesNumber, m.SeriesIndex, c.id); err != nil {
			return "", 0, 0, err
		}
		changed++
	}
	return next, examined, changed, tx.Commit()
}
