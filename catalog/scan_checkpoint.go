package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"libreshelf/source"
)

type scanCheckpoint struct {
	Fingerprint string            `json:"fingerprint"`
	Generation  int64             `json:"generation"`
	Cursor      source.ScanCursor `json:"cursor"`
}

// BeginResumableScan возвращает зафиксированную позицию того же поколения неизменившегося источника.
func (s *Store) BeginResumableScan(ctx context.Context, sourceID, fingerprint string) (int64, source.ScanCursor, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var generation int64
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT generation,value FROM source_runs, catalog_meta WHERE source_id=? AND completed=0 AND key=?`, sourceID, "scan-cursor:"+sourceID).Scan(&generation, &raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, source.ScanCursor{}, err
	}
	var previous scanCheckpoint
	if err == nil && json.Unmarshal([]byte(raw), &previous) == nil && previous.Fingerprint == fingerprint && previous.Generation == generation {
		return generation, previous.Cursor, nil
	}
	generation, err = s.beginScan(ctx, sourceID)
	return generation, source.ScanCursor{}, err
}

// UpsertResumableBatch сохраняет записи и их позицию одной транзакцией SQLite.
func (s *Store) UpsertResumableBatch(ctx context.Context, entries []source.Entry, generation int64, fingerprint string, cursor source.ScanCursor) error {
	return s.upsertBatch(ctx, entries, generation, &scanCheckpoint{Fingerprint: fingerprint, Generation: generation, Cursor: cursor})
}

func writeScanCheckpoint(ctx context.Context, tx *sql.Tx, id string, checkpoint scanCheckpoint) error {
	raw, err := json.Marshal(checkpoint)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO catalog_meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, "scan-cursor:"+id, string(raw))
	return err
}
