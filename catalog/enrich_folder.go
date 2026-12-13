package catalog

import "context"

const folderIndexedBooks = `b.account_id='' AND b.index_present=1 AND b.index_deleted=0`
const folderNeedsMetadata = `b.metadata_state IN ('basic','failed') AND b.availability NOT IN ('missing','offline','error','remote')`

// FolderEnrichmentCounts считает записи текущего корня и кандидатов для извлечения.
func (s *Store) FolderEnrichmentCounts(ctx context.Context, sourceID, folder, root string) (indexed, needsMetadata int64, err error) {
	location, bounds := localFolderLocation(root)
	count := `SELECT count(*) AS indexed, count(*) FILTER(WHERE ` + folderNeedsMetadata + `) AS needs_metadata
		FROM books b WHERE b.source_id=? AND b.source_key>=? AND b.source_key<? AND ` + folderIndexedBooks + location
	args := make([]any, 0, 2*(3+len(bounds)))
	for _, keyRange := range folderBookKeyRanges(folder) {
		args = append(args, sourceID, keyRange[0], keyRange[1])
		args = append(args, bounds...)
	}
	query := `SELECT sum(indexed), sum(needs_metadata) FROM (` + count + ` UNION ALL ` + count + `)`
	err = s.db.QueryRowContext(ctx, query, args...).Scan(&indexed, &needsMetadata)
	return indexed, needsMetadata, err
}

// UnenrichedFolderPage читает небольшую порцию по ключу, не пересматривая предыдущие записи папки.
func (s *Store) UnenrichedFolderPage(ctx context.Context, sourceID, folder, root, after string) ([]string, string, error) {
	location, bounds := localFolderLocation(root)
	selectPage := `SELECT b.id,b.source_key FROM books b WHERE b.source_id=? AND b.source_key>? AND b.source_key<?
		AND ` + folderIndexedBooks + ` AND ` + folderNeedsMetadata + location + ` ORDER BY b.source_key LIMIT 128`
	args := make([]any, 0, 2*(3+len(bounds)))
	for _, keyRange := range folderBookKeyRanges(folder) {
		args = append(args, sourceID, max(keyRange[0], after), keyRange[1])
		args = append(args, bounds...)
	}
	query := `SELECT * FROM (` + selectPage + `) UNION ALL SELECT * FROM (` + selectPage + `) ORDER BY source_key LIMIT 128`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, after, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id, &after); err != nil {
			return nil, after, err
		}
		ids = append(ids, id)
	}
	return ids, after, rows.Err()
}
