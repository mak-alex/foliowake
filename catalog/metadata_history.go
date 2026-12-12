package catalog

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"libreshelf/book"
	"sort"
	"strings"
	"time"
)

const metadataHistorySchema = `
CREATE TABLE IF NOT EXISTS metadata_history(
 seq INTEGER PRIMARY KEY,id TEXT NOT NULL UNIQUE,book_id TEXT NOT NULL REFERENCES books(id),created_at INTEGER NOT NULL,
 undone_at INTEGER NOT NULL DEFAULT 0,fields TEXT NOT NULL,source_before TEXT NOT NULL,source_after TEXT NOT NULL,
 cover_changed INTEGER NOT NULL,cover_before TEXT NOT NULL,cover_mime_before TEXT NOT NULL,cover_source_before TEXT NOT NULL,
 cover_after TEXT NOT NULL,cover_mime_after TEXT NOT NULL,cover_source_after TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS metadata_history_book ON metadata_history(book_id,seq DESC);
`

const metadataHistoryLimit = 24
const metadataRevisionColumns = `id,book_id,created_at,undone_at,fields,source_before,source_after,
 cover_changed,cover_before,cover_mime_before,cover_source_before,cover_after,cover_mime_after,cover_source_after`

// ErrMetadataConflict обозначает изменение затронутых полей после сохранения операции.
var ErrMetadataConflict = errors.New("изменение метаданных нельзя отменить")

// MetadataFieldChange хранит точные значения одного библиографического поля.
type MetadataFieldChange struct {
	Name   string          `json:"name"`
	Before json.RawMessage `json:"before"`
	After  json.RawMessage `json:"after"`
}

// MetadataRevision показывает сохранённую пользовательскую операцию и её происхождение.
type MetadataRevision struct {
	ID                string                `json:"id"`
	BookID            string                `json:"book_id"`
	CreatedAt         int64                 `json:"created_at"`
	UndoneAt          int64                 `json:"undone_at,omitempty"`
	Fields            []MetadataFieldChange `json:"fields"`
	SourceBefore      string                `json:"source_before"`
	SourceAfter       string                `json:"source_after"`
	CoverChanged      bool                  `json:"cover_changed"`
	CoverSourceBefore string                `json:"cover_source_before,omitempty"`
	CoverSourceAfter  string                `json:"cover_source_after,omitempty"`
	beforeCover       CoverChange
	afterCover        CoverChange
}

func scanMetadataRevision(row scanner) (MetadataRevision, error) {
	var revision MetadataRevision
	var fields string
	err := row.Scan(&revision.ID, &revision.BookID, &revision.CreatedAt, &revision.UndoneAt, &fields,
		&revision.SourceBefore, &revision.SourceAfter, &revision.CoverChanged, &revision.beforeCover.Path,
		&revision.beforeCover.MIME, &revision.CoverSourceBefore, &revision.afterCover.Path, &revision.afterCover.MIME, &revision.CoverSourceAfter)
	if err != nil {
		return revision, err
	}
	revision.beforeCover.Source = revision.CoverSourceBefore
	revision.afterCover.Source = revision.CoverSourceAfter
	err = json.Unmarshal([]byte(fields), &revision.Fields)
	return revision, err
}

// MetadataHistory возвращает страницу последних операций редактирования конкретной книги.
func (s *Store) MetadataHistory(ctx context.Context, id string, limit, offset int) (Page[MetadataRevision], error) {
	if limit <= 0 {
		limit = 24
	}
	out := Page[MetadataRevision]{Items: []MetadataRevision{}, Limit: min(limit, 48), Offset: max(offset, 0)}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT count(*),EXISTS(SELECT 1 FROM books WHERE id=?) FROM metadata_history WHERE book_id=?`, id, id).Scan(&out.Total, &exists); err != nil {
		return out, err
	}
	if !exists {
		return out, sql.ErrNoRows
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+metadataRevisionColumns+` FROM metadata_history WHERE book_id=? ORDER BY seq DESC LIMIT ? OFFSET ?`, id, out.Limit, out.Offset)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanMetadataRevision(rows)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

func metadataValues(value book.Metadata) (map[string]json.RawMessage, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	err = json.Unmarshal(raw, &fields)
	return fields, err
}

func metadataValue(fields map[string]json.RawMessage, name string) json.RawMessage {
	if value, ok := fields[name]; ok {
		return value
	}
	return json.RawMessage("null")
}

func metadataDifference(before, after book.Metadata) ([]MetadataFieldChange, error) {
	old, err := metadataValues(before)
	if err != nil {
		return nil, err
	}
	current, err := metadataValues(after)
	if err != nil {
		return nil, err
	}
	out := []MetadataFieldChange{}
	for name, value := range old {
		next := metadataValue(current, name)
		if !bytes.Equal(value, next) {
			out = append(out, MetadataFieldChange{Name: name, Before: value, After: next})
		}
	}
	for name, value := range current {
		if _, ok := old[name]; !ok {
			out = append(out, MetadataFieldChange{Name: name, Before: metadataValue(old, name), After: value})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func recordMetadataRevision(ctx context.Context, tx *sql.Tx, before, after Record) ([]string, error) {
	fields, err := metadataDifference(before.Metadata, after.Metadata)
	if err != nil {
		return nil, err
	}
	oldCover := CoverChange{Path: before.CoverPath, MIME: before.CoverMIME, Source: before.CoverSource}
	newCover := CoverChange{Path: after.CoverPath, MIME: after.CoverMIME, Source: after.CoverSource}
	coverChanged := oldCover != newCover
	if !coverChanged {
		oldCover, newCover = CoverChange{}, CoverChange{}
	}
	if len(fields) == 0 && !coverChanged && before.MetadataSource == after.MetadataSource {
		return nil, nil
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO metadata_history(`+metadataRevisionColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		NewID(), before.ID, time.Now().UnixMilli(), 0, string(encoded), before.MetadataSource, after.MetadataSource,
		coverChanged, oldCover.Path, oldCover.MIME, oldCover.Source, newCover.Path, newCover.MIME, newCover.Source); err != nil {
		return nil, err
	}
	return trimMetadataHistory(ctx, tx, before.ID, coverChanged)
}

func trimMetadataHistory(ctx context.Context, tx *sql.Tx, id string, coverChanged bool) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `DELETE FROM metadata_history WHERE seq IN (
		SELECT seq FROM metadata_history WHERE book_id=? AND cover_changed=? ORDER BY seq DESC LIMIT -1 OFFSET ?)
		RETURNING cover_before,cover_after`, id, coverChanged, metadataHistoryLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	paths := map[string]bool{}
	for rows.Next() {
		var before, after string
		if err := rows.Scan(&before, &after); err != nil {
			return nil, err
		}
		paths[before], paths[after] = true, true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	delete(paths, "")
	var expired []string
	for path := range paths {
		var used bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM books WHERE cover_path=?) OR
			EXISTS(SELECT 1 FROM metadata_history WHERE cover_before=? OR cover_after=?)`, path, path, path).Scan(&used)
		if err != nil {
			return nil, err
		}
		if !used {
			expired = append(expired, path)
		}
	}
	return expired, nil
}

// UndoMetadata восстанавливает поля только тогда, когда поздние операции сохранили их значения.
func (s *Store) UndoMetadata(ctx context.Context, id, revisionID string, checkCover func(string) error) (Record, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Record{}, err
	}
	defer tx.Rollback()
	revision, err := scanMetadataRevision(tx.QueryRowContext(ctx, `SELECT `+metadataRevisionColumns+` FROM metadata_history WHERE book_id=? AND id=?`, id, revisionID))
	if err != nil {
		return Record{}, err
	}
	if revision.UndoneAt != 0 {
		return Record{}, fmt.Errorf("%w: операция уже отменена", ErrMetadataConflict)
	}
	current, err := scanRecord(tx.QueryRowContext(ctx, getRecordSQL, ProfileID(ctx), id, ProfileID(ctx)))
	if err != nil {
		return current, err
	}
	values, err := metadataValues(current.Metadata)
	if err != nil {
		return current, err
	}
	conflicts := []string{}
	for _, field := range revision.Fields {
		if !bytes.Equal(metadataValue(values, field.Name), field.After) {
			conflicts = append(conflicts, field.Name)
		}
		values[field.Name] = field.Before
	}
	if revision.CoverChanged && (CoverChange{Path: current.CoverPath, MIME: current.CoverMIME, Source: current.CoverSource}) != revision.afterCover {
		conflicts = append(conflicts, "cover")
	}
	if len(conflicts) > 0 {
		return current, fmt.Errorf("%w: после операции изменены поля %s", ErrMetadataConflict, strings.Join(conflicts, ", "))
	}
	if revision.CoverChanged && revision.beforeCover.Path != "" && checkCover != nil {
		if err := checkCover(revision.beforeCover.Path); err != nil {
			return current, fmt.Errorf("%w: %v", ErrMetadataConflict, err)
		}
	}
	if len(revision.Fields) > 0 || revision.SourceBefore != revision.SourceAfter {
		raw, err := json.Marshal(values)
		if err != nil {
			return current, err
		}
		var restored book.Metadata
		if err := json.Unmarshal(raw, &restored); err != nil {
			return current, err
		}
		origin, err := metadataUndoSource(ctx, tx, current, revision)
		if err != nil {
			return current, err
		}
		if err := writeMetadata(ctx, tx, id, restored, true, origin); err != nil {
			return current, err
		}
	}
	if revision.CoverChanged {
		cover := revision.beforeCover
		if _, err := tx.ExecContext(ctx, `UPDATE books SET cover_path=?,cover_mime=?,cover_source=? WHERE id=?`, cover.Path, cover.MIME, cover.Source, id); err != nil {
			return current, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE metadata_history SET undone_at=? WHERE id=?`, time.Now().UnixMilli(), revisionID); err != nil {
		return current, err
	}
	updated, err := scanRecord(tx.QueryRowContext(ctx, getRecordSQL, ProfileID(ctx), id, ProfileID(ctx)))
	if err != nil {
		return current, err
	}
	return updated, tx.Commit()
}

func metadataUndoSource(ctx context.Context, tx *sql.Tx, current Record, revision MetadataRevision) (string, error) {
	if current.MetadataSource != revision.SourceAfter {
		return current.MetadataSource, nil
	}
	const affectsMetadata = ` AND (fields<>'[]' OR source_before<>source_after)`
	var latest string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM metadata_history WHERE book_id=? AND undone_at=0`+affectsMetadata+` ORDER BY seq DESC LIMIT 1`, current.ID).Scan(&latest); err != nil {
		return "", err
	}
	if latest != revision.ID {
		return current.MetadataSource, nil
	}
	var origin string
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(
		(SELECT source_after FROM metadata_history WHERE book_id=? AND id<>? AND undone_at=0`+affectsMetadata+` ORDER BY seq DESC LIMIT 1),
		(SELECT source_before FROM metadata_history WHERE book_id=?`+affectsMetadata+` ORDER BY seq LIMIT 1))`, current.ID, revision.ID, current.ID).Scan(&origin)
	return origin, err
}
