package catalog

import (
	"context"
	"database/sql"

	"libreshelf/source"
)

// INPXRevisions содержит независимые поколения двух индексов.
type INPXRevisions struct {
	Books, Comics int64
}

// INPXRevisions учитывает общий каталог и записи текущего профиля.
func (s *Store) INPXRevisions(ctx context.Context, sourceID string) (INPXRevisions, error) {
	query := `SELECT COALESCE(SUM(CASE WHEN comics=0 THEN revision END),0),
		COALESCE(SUM(CASE WHEN comics=1 THEN revision END),0)
		FROM inpx_export_revisions WHERE account_id IN ('',?)`
	args := []any{ProfileID(ctx)}
	if sourceID != "" {
		query += ` AND source_id=?`
		args = append(args, sourceID)
	}
	var result INPXRevisions
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&result.Books, &result.Comics)
	return result, err
}

func (s *Store) INPXFolderRevisions(ctx context.Context, sourceID, folder string) (INPXRevisions, error) {
	var result INPXRevisions
	err := s.db.QueryRowContext(ctx, `SELECT books,comics FROM inpx_export_folder_revisions WHERE source_id=? AND folder=?`, sourceID, folder).Scan(&result.Books, &result.Comics)
	return result, err
}

// SyncINPXFolderRevisions регистрирует папки в одной транзакции с чтением ревизии источника.
func (s *Store) SyncINPXFolderRevisions(ctx context.Context, sources []source.Definition) error {
	type watch struct{ sourceID, folder string }
	missing := make(map[watch]bool)
	for _, def := range sources {
		if def.Enabled && def.Kind == "files" && def.Recursive {
			for _, folder := range def.INPXFolders {
				missing[watch{def.ID, folder}] = true
			}
		}
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT source_id,folder FROM inpx_export_folder_revisions`)
	if err != nil {
		return err
	}
	var removed []watch
	for rows.Next() {
		var item watch
		if err := rows.Scan(&item.sourceID, &item.folder); err != nil {
			rows.Close()
			return err
		}
		if missing[item] {
			delete(missing, item)
		} else {
			removed = append(removed, item)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, item := range removed {
		if _, err := tx.ExecContext(ctx, `DELETE FROM inpx_export_folder_revisions WHERE source_id=? AND folder=?`, item.sourceID, item.folder); err != nil {
			return err
		}
	}
	for item := range missing {
		if _, err := tx.ExecContext(ctx, `INSERT INTO inpx_export_folder_revisions(source_id,folder,books,comics)
			SELECT ?1,?2,COALESCE(MAX(CASE WHEN comics=0 THEN revision END),0),COALESCE(MAX(CASE WHEN comics=1 THEN revision END),0)
			FROM inpx_export_revisions WHERE account_id='' AND source_id=?1`, item.sourceID, item.folder); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// INPXProfilePage перечисляет активные профили с импортом, включая записи до учёта ревизий.
func (s *Store) INPXProfilePage(ctx context.Context, sourcePrefix, after string, limit int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id FROM member_profiles p
		LEFT JOIN member_devices d ON d.profile_id=p.id
		WHERE p.id>? AND (d.profile_id IS NULL OR d.revoked_at=0)
		AND (EXISTS(SELECT 1 FROM inpx_export_revisions r WHERE r.account_id=p.id AND r.source_id=?||p.id)
			OR EXISTS(SELECT 1 FROM books b WHERE b.source_id=?||p.id AND b.account_id=p.id))
		ORDER BY p.id LIMIT ?`, after, sourcePrefix, sourcePrefix, limit)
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

var inpxScopeChanged = `old.account_id IS NOT new.account_id OR old.source_id IS NOT new.source_id OR ` + inpxComicRow("old") + `<>` + inpxComicRow("new")

func ensureINPXRevisions(ctx context.Context, db *sql.DB) error {
	var exists bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='inpx_export_folder_revisions')`).Scan(&exists); err != nil || exists {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DROP TRIGGER IF EXISTS inpx_export_books_insert;
		DROP TRIGGER IF EXISTS inpx_export_books_delete;
		DROP TRIGGER IF EXISTS inpx_export_books_update;`+inpxRevisionSchema); err != nil {
		return err
	}
	return tx.Commit()
}

// Триггеры фиксируют поколение вместе с записью книги, включая восстановление и импорт.
var inpxRevisionSchema = `
CREATE TABLE IF NOT EXISTS inpx_export_revisions (
	account_id TEXT NOT NULL, source_id TEXT NOT NULL, comics INTEGER NOT NULL, revision INTEGER NOT NULL,
	PRIMARY KEY(account_id,source_id,comics)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS inpx_export_folder_revisions (
	source_id TEXT NOT NULL, folder TEXT NOT NULL, books INTEGER NOT NULL, comics INTEGER NOT NULL,
	PRIMARY KEY(source_id,folder)
) WITHOUT ROWID;
CREATE TRIGGER IF NOT EXISTS inpx_export_books_insert AFTER INSERT ON books BEGIN
	` + inpxBumpRevision("new", inpxExportRow("new")) + `
	` + inpxMarkFolderRevision("new", inpxExportRow("new")) + `
END;
CREATE TRIGGER IF NOT EXISTS inpx_export_books_delete AFTER DELETE ON books BEGIN
	` + inpxBumpRevision("old", inpxExportRow("old")) + `
	` + inpxMarkFolderRevision("old", inpxExportRow("old")) + `
END;
CREATE TRIGGER IF NOT EXISTS inpx_export_books_update AFTER UPDATE OF
	account_id,source_id,source_key,format,index_present,index_deleted,library_id,location,archive,metadata,metadata_state,metadata_source,size,added_at ON books
WHEN old.account_id IS NOT new.account_id OR old.source_id IS NOT new.source_id OR old.format IS NOT new.format
	OR old.source_key IS NOT new.source_key
	OR old.index_present IS NOT new.index_present OR old.index_deleted IS NOT new.index_deleted
	OR old.library_id IS NOT new.library_id OR old.location IS NOT new.location OR old.archive IS NOT new.archive
	OR old.size IS NOT new.size OR old.added_at IS NOT new.added_at
	OR ` + inpxMetadataOrder("old") + `<>` + inpxMetadataOrder("new") + `
	OR CASE WHEN old.metadata IS NOT new.metadata
		THEN json_remove(old.metadata,'$.cover_id') IS NOT json_remove(new.metadata,'$.cover_id') ELSE 0 END
BEGIN
	` + inpxBumpRevision("new", inpxExportRow("new")) + `
	` + inpxBumpRevision("old", inpxExportRow("old")+` AND (COALESCE((`+inpxExportRow("new")+`),0)=0 OR `+inpxScopeChanged+`)`) + `
	` + inpxMarkFolderRevision("new", inpxExportRow("new")) + `
	` + inpxMarkFolderRevision("old", inpxExportRow("old")+` AND (COALESCE((`+inpxExportRow("new")+`),0)=0 OR `+inpxScopeChanged+` OR old.source_key IS NOT new.source_key)`) + `
END;
`

func inpxBumpRevision(alias, condition string) string {
	return `INSERT INTO inpx_export_revisions(account_id,source_id,comics,revision)
		SELECT ` + alias + `.account_id,` + alias + `.source_id,` + inpxComicRow(alias) + `,1 WHERE ` + condition + `
		ON CONFLICT(account_id,source_id,comics) DO UPDATE SET revision=revision+1;`
}

// Папка сохраняет последнюю затронувшую её ревизию источника и прежний формат отметки INPX.
func inpxMarkFolderRevision(alias, condition string) string {
	return `UPDATE inpx_export_folder_revisions SET (books,comics)=(
		SELECT CASE WHEN comics=0 THEN revision ELSE inpx_export_folder_revisions.books END,
			CASE WHEN comics=1 THEN revision ELSE inpx_export_folder_revisions.comics END
		FROM inpx_export_revisions WHERE account_id='' AND source_id=` + alias + `.source_id AND comics=` + inpxComicRow(alias) + `)
		WHERE source_id=` + alias + `.source_id AND ` + alias + `.account_id='' AND (` + condition + `)
		AND (` + alias + `.source_key>='file:'||folder||'/' AND ` + alias + `.source_key<'file:'||folder||'0'
			OR ` + alias + `.source_key>='zip:'||folder||'/' AND ` + alias + `.source_key<'zip:'||folder||'0');`
}
