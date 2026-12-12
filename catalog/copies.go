package catalog

import "context"

const maxCopyCandidates = 12
const copySizeIndex = `CREATE INDEX IF NOT EXISTS books_copy_size ON books(format,size,id) WHERE index_present=1 AND index_deleted=0;`

// CopyCandidates выбирает ограниченную группу доступных для сравнения локальных записей.
func (s *Store) CopyCandidates(ctx context.Context, id string) ([]Record, bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+recordColumns+`
		FROM books origin JOIN books b INDEXED BY books_title ON b.title_norm=origin.title_norm
		`+readingJoin+`
		WHERE origin.id=? AND origin.account_id IN ('',?) AND `+bookVisibility+` AND b.id<>origin.id AND b.author_norm=origin.author_norm
		AND b.format=origin.format AND b.size=origin.size AND b.language=origin.language
		AND b.index_present=1 AND b.index_deleted=0 AND COALESCE(json_extract(b.location,'$.url'),'')=''
		ORDER BY b.id LIMIT ?`, ProfileID(ctx), id, ProfileID(ctx), ProfileID(ctx), maxCopyCandidates+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var candidates []Record
	for rows.Next() {
		if len(candidates) == maxCopyCandidates {
			return candidates, true, nil
		}
		candidate, err := scanRecord(rows)
		if err != nil {
			return nil, false, err
		}
		candidates = append(candidates, candidate)
	}
	return candidates, false, rows.Err()
}

// ImportCopyCandidates сужает побайтную сверку до доступных локальных книг того же размера.
func (s *Store) ImportCopyCandidates(ctx context.Context, size int64, format, title string) ([]Record, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+recordColumns+recordFrom+`
		WHERE `+bookVisibility+` AND b.format=? AND b.size=? AND b.index_present=1 AND b.index_deleted=0
		AND b.availability IN ('present','unknown') AND COALESCE(json_extract(b.location,'$.url'),'')=''
		ORDER BY (b.title_norm=?) DESC,b.id LIMIT 257`, ProfileID(ctx), ProfileID(ctx), format, size, title)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Record
	for rows.Next() {
		record, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, record)
	}
	return result, rows.Err()
}

// FB2EditionCandidates возвращает ограниченную группу одноимённых локальных изданий.
func (s *Store) FB2EditionCandidates(ctx context.Context, title, language string) ([]Record, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+recordColumns+` FROM books b INDEXED BY books_title`+readingJoin+`
		WHERE `+bookVisibility+` AND b.title_norm=? AND b.language=? AND b.format='fb2'
		AND b.index_present=1 AND b.index_deleted=0 AND b.availability IN ('present','unknown')
		AND COALESCE(json_extract(b.location,'$.url'),'')='' ORDER BY b.id LIMIT ?`, ProfileID(ctx), ProfileID(ctx), title, language, maxCopyCandidates)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []Record
	for rows.Next() {
		record, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

// IndexedFB2Copies находит проверяемые локальные записи по идентификатору исходного INPX.
func (s *Store) IndexedFB2Copies(ctx context.Context, sourceID, libraryID string) ([]Record, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+recordColumns+recordFrom+`
		WHERE `+bookVisibility+` AND b.source_id=? AND b.library_id=? AND b.format='fb2' AND b.index_present=1 AND b.index_deleted=0
		AND b.availability IN ('present','unknown') ORDER BY b.id LIMIT 8`, ProfileID(ctx), ProfileID(ctx), sourceID, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Record
	for rows.Next() {
		record, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, record)
	}
	return result, rows.Err()
}
