package catalog

import "context"

// UnenrichedFolderPage читает небольшую порцию по ключу, не пересматривая предыдущие записи папки.
func (s *Store) UnenrichedFolderPage(ctx context.Context, sourceID, folder, root, after string) ([]string, string, error) {
	location, bounds := localFolderLocation(root)
	selectPage := `SELECT b.id,b.source_key FROM books b WHERE b.source_id=? AND b.source_key>? AND b.source_key<?
		AND b.account_id='' AND b.index_present=1 AND b.index_deleted=0 AND b.metadata_state IN ('basic','failed')
		AND b.availability NOT IN ('missing','offline','error','remote')` + location + ` ORDER BY b.source_key LIMIT 128`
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
