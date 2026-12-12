package catalog

import (
	"context"
	"encoding/json"

	"libreshelf/source"
)

// EnumerateINPX читает согласованную выборку физического каталога и сводит одну книгу по её местоположению.
func (s *Store) EnumerateINPX(ctx context.Context, sourceID string, comics bool, yield func(source.Entry) error) error {
	query := `SELECT b.id,b.library_id,b.metadata,b.location,b.format,b.size,b.added_at
		FROM books b WHERE b.index_present=1 AND b.index_deleted=0 AND ` + bookVisibility + `
		AND (b.archive<>'' OR json_extract(b.location,'$.path')<>'')
		AND (b.format IN ('cbr','cbz'))=?`
	args := []any{ProfileID(ctx), comics}
	if sourceID != "" {
		query += ` AND b.source_id=?`
		args = append(args, sourceID)
	}
	query += ` ORDER BY b.archive,b.member,json_extract(b.location,'$.path'),
		CASE WHEN b.metadata_state='manual' THEN 0 WHEN b.metadata_state='enriched' THEN 1 WHEN b.metadata_source='inpx' THEN 2 ELSE 3 END,b.id`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var previous source.Locator
	for rows.Next() {
		var entry source.Entry
		var id, metadata, location string
		var addedAt int64
		if err := rows.Scan(&id, &entry.LibraryID, &metadata, &location, &entry.Format, &entry.Size, &addedAt); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(location), &entry.Location); err != nil {
			return err
		}
		if entry.Location.URL != "" || entry.Location == previous {
			continue
		}
		previous = entry.Location
		if err := json.Unmarshal([]byte(metadata), &entry.Metadata); err != nil {
			return err
		}
		if entry.LibraryID == "" || entry.LibraryID == "0" {
			entry.LibraryID = id
		}
		entry.Modified = addedAt / 1000
		if err := yield(entry); err != nil {
			return err
		}
	}
	return rows.Err()
}
