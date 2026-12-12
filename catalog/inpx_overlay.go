package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"

	"libreshelf/book"
	"libreshelf/source"
)

// MetadataOriginINPX обозначает сведения, добавленные из отдельного каталога INPX.
const MetadataOriginINPX = "inpx"

// IndexedArchivePaths возвращает ограниченную выборку контейнеров уже известных книг.
func (s *Store) IndexedArchivePaths(ctx context.Context, sourceID string) ([]string, error) {
	// shortcut: первые 4096 известных архивов, остальные проверяются при обходе.
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT b.archive FROM books b
		WHERE b.source_id=? AND b.archive>'' AND b.index_present=1 AND `+bookVisibility+`
		ORDER BY b.archive LIMIT 4096`, sourceID, ProfileID(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, rows.Err()
}

// ApplyINPXBatch обновляет сведения только у уже проиндексированных записей.
func (s *Store) ApplyINPXBatch(ctx context.Context, sourceID string, entries []source.Entry, dryRun bool, merge func(current book.Metadata, indexed source.Entry) book.Metadata) (matched, changed, conflicts int, err error) {
	if !dryRun {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: dryRun})
	if err != nil {
		return 0, 0, 0, err
	}
	defer tx.Rollback()
	const find = `SELECT id,metadata,metadata_state,metadata_source,b.format,b.size FROM books b
		WHERE b.source_id=? AND b.source_key=? AND b.archive=? AND b.member=?
		AND b.index_present=1 AND ` + bookVisibility
	stmt, err := tx.PrepareContext(ctx, find)
	if err != nil {
		return 0, 0, 0, err
	}
	defer stmt.Close()
	for _, entry := range entries {
		var id, metadata, state, origin, format string
		var size int64
		err = stmt.QueryRowContext(ctx, sourceID, entry.Key, entry.Location.Archive, entry.Location.Member, ProfileID(ctx)).Scan(&id, &metadata, &state, &origin, &format, &size)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, 0, 0, err
		}
		if format != entry.Format || size != 0 && entry.Size != 0 && size != entry.Size {
			conflicts++
			continue
		}
		matched++
		// Пометка DEL позволяет заполнить пустую карточку, сохраняя доступность файла и приоритет актуальной записи.
		if state == "manual" || (entry.IndexDeleted && origin != "catalog") {
			continue
		}
		var previous book.Metadata
		if err = json.Unmarshal([]byte(metadata), &previous); err != nil {
			return 0, 0, 0, err
		}
		updated := merge(previous, entry)
		if reflect.DeepEqual(previous, updated) {
			continue
		}
		if !dryRun {
			if err := writeMetadataState(ctx, tx, id, updated, state, MetadataOriginINPX); err != nil {
				return 0, 0, 0, err
			}
		}
		changed++
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, 0, err
	}
	return matched, changed, conflicts, nil
}
