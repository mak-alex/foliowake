package catalog

import (
	"context"
	"encoding/json"
	"os"

	"libreshelf/source"
)

// EnumerateINPX читает согласованную выборку физического каталога и сводит одну книгу по её местоположению.
func (s *Store) EnumerateINPX(ctx context.Context, sourceID string, comics bool, yield func(source.Entry) error) error {
	return s.enumerateINPX(ctx, sourceID, "", comics, bookVisibility, yield)
}

// EnumerateFolderINPX выбирает книги из вложенной папки действующего источника.
func (s *Store) EnumerateFolderINPX(ctx context.Context, sourceID, folder string, comics bool, yield func(source.Entry) error) error {
	if sourceID == "" {
		return os.ErrInvalid
	}
	if err := source.ValidateINPXFolders([]string{folder}); err != nil {
		return err
	}
	return s.enumerateINPX(ctx, sourceID, folder, comics, bookVisibility, yield)
}

// EnumeratePrivateINPX ограничивает экспорт собственными книгами проверенного профиля.
func (s *Store) EnumeratePrivateINPX(ctx context.Context, sourceID string, comics bool, yield func(source.Entry) error) error {
	if !ValidProfileID(ProfileID(ctx)) || sourceID == "" {
		return os.ErrPermission
	}
	return s.enumerateINPX(ctx, sourceID, "", comics, `b.account_id=?`, yield)
}

func inpxExportQuery(profile, sourceID, folder string, comics bool, visibility string) (string, []any) {
	from := "books"
	var args []any
	if folder != "" {
		const folderRange = `SELECT * FROM books WHERE source_id=? AND source_key>=? AND source_key<?`
		from = "(" + folderRange + " UNION ALL " + folderRange + ")"
		// Граница диапазона следует сразу за '/', исключая соседние папки.
		args = []any{sourceID, "file:" + folder + "/", "file:" + folder + "0", sourceID, "zip:" + folder + "/", "zip:" + folder + "0"}
	}
	query := `SELECT b.id,b.library_id,b.metadata,b.location,b.format,b.size,b.added_at
		FROM ` + from + ` b WHERE ` + inpxExportRow("b") + ` AND ` + visibility + ` AND ` + inpxComicRow("b") + `=?`
	args = append(args, profile, comics)
	if folder == "" && sourceID != "" {
		query += ` AND b.source_id=?`
		args = append(args, sourceID)
	}
	query += ` ORDER BY b.archive,b.member,json_extract(b.location,'$.path'),` + inpxMetadataOrder("b") + `,b.id`
	return query, args
}

func (s *Store) enumerateINPX(ctx context.Context, sourceID, folder string, comics bool, visibility string, yield func(source.Entry) error) error {
	query, args := inpxExportQuery(ProfileID(ctx), sourceID, folder, comics, visibility)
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
		if entry.Location == previous {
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

func inpxExportRow(alias string) string {
	return alias + `.index_present=1 AND ` + alias + `.index_deleted=0
		AND (` + alias + `.archive<>'' OR json_extract(` + alias + `.location,'$.path')<>'')
		AND COALESCE(json_extract(` + alias + `.location,'$.url'),'')=''`
}

func inpxComicRow(alias string) string {
	return `(` + alias + `.format IN ('cbr','cbz'))`
}

func inpxMetadataOrder(alias string) string {
	return `CASE WHEN ` + alias + `.metadata_state='manual' THEN 0 WHEN ` + alias + `.metadata_state='enriched' THEN 1
		WHEN ` + alias + `.metadata_source='inpx' THEN 2 ELSE 3 END`
}
