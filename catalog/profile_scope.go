package catalog

import (
	"context"
	"database/sql"
)

const readingStateSchema = `CREATE TABLE IF NOT EXISTS reading_states(
 account_id TEXT NOT NULL DEFAULT '',book_id TEXT NOT NULL REFERENCES books(id),
 favorite INTEGER NOT NULL DEFAULT 0,status TEXT NOT NULL DEFAULT 'unread',rating INTEGER NOT NULL DEFAULT 0,
 position TEXT NOT NULL DEFAULT '{}',fraction REAL NOT NULL DEFAULT 0,updated_at INTEGER NOT NULL,
 PRIMARY KEY(account_id,book_id)
);`

func migrateProfileScope(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"books", "reading_states", "annotations", "collections"} {
		var upgraded bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info(?) WHERE name='account_id')`, table).Scan(&upgraded); err != nil {
			return err
		}
		if upgraded {
			continue
		}
		if table == "reading_states" {
			_, err = tx.ExecContext(ctx, `ALTER TABLE reading_states RENAME TO previous_reading_states;`+readingStateSchema+`
				INSERT INTO reading_states(book_id,favorite,status,rating,position,fraction,updated_at)
				SELECT book_id,favorite,status,rating,position,fraction,updated_at FROM previous_reading_states;
				DROP TABLE previous_reading_states;`)
		} else {
			_, err = tx.ExecContext(ctx, `ALTER TABLE `+table+` ADD COLUMN account_id TEXT NOT NULL DEFAULT ''`)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// BookVisibility применяет допуск к общей коллекции и книгам текущего профиля.
const bookVisibility = `b.account_id IN ('',?)`
