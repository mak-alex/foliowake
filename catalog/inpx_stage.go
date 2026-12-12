package catalog

import (
	"context"
	"database/sql"
	"encoding/json"

	"libreshelf/source"
)

// StageINPX проверяет взаимно противоречащие строки до обновления каталога.
func StageINPX(ctx context.Context, scan func(func(source.Entry) error) error, ready func(int) error, visit func(source.Entry) error) (conflicts, duplicates int, err error) {
	// Пустое имя SQLite создаёт отдельную временную базу, удаляемую при закрытии.
	db, err := sql.Open("sqlite", "")
	if err != nil {
		return 0, 0, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `CREATE TABLE entries (key TEXT PRIMARY KEY NOT NULL,
		data BLOB NOT NULL, conflict INTEGER NOT NULL DEFAULT 0, duplicates INTEGER NOT NULL DEFAULT 0)`)
	if err != nil {
		return 0, 0, err
	}
	insert, err := tx.PrepareContext(ctx, `INSERT INTO entries(key,data) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET conflict=conflict OR data IS NOT excluded.data, duplicates=duplicates+1`)
	if err != nil {
		return 0, 0, err
	}
	defer insert.Close()
	if err := scan(func(entry source.Entry) error {
		data, err := json.Marshal(source.Entry{Key: entry.Key, Location: entry.Location, Format: entry.Format,
			Size: entry.Size, Metadata: entry.Metadata, IndexDeleted: entry.IndexDeleted})
		if err != nil {
			return err
		}
		_, err = insert.ExecContext(ctx, entry.Key, data)
		return err
	}); err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	var total int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(conflict),0),COALESCE(SUM(duplicates),0) FROM entries`).Scan(&total, &conflicts, &duplicates); err != nil {
		return 0, 0, err
	}
	if err := ready(total - conflicts); err != nil {
		return conflicts, duplicates, err
	}
	rows, err := db.QueryContext(ctx, `SELECT data FROM entries WHERE conflict=0 ORDER BY rowid`)
	if err != nil {
		return conflicts, duplicates, err
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return conflicts, duplicates, err
		}
		var entry source.Entry
		if err := json.Unmarshal(data, &entry); err != nil {
			return conflicts, duplicates, err
		}
		if err := visit(entry); err != nil {
			return conflicts, duplicates, err
		}
	}
	return conflicts, duplicates, rows.Err()
}
