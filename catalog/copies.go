package catalog

import "context"

const maxCopyCandidates = 12
const copySizeIndex = `CREATE INDEX IF NOT EXISTS books_copy_size ON books(format,size,id) WHERE index_present=1 AND index_deleted=0;`
const hiddenCopyIDs = `SELECT book_id FROM hidden_copies WHERE account_id=?`

func restrictHiddenCopies(ctx context.Context, query string, args []any, onlyHidden bool) (string, []any) {
	if ctx.Value(localSourceScopeKey{}) != nil {
		if onlyHidden {
			return query + ` AND 0`, args
		}
		return query, args
	}
	operator := ` NOT IN `
	if onlyHidden {
		operator = ` IN `
	}
	// Поиск по rowid сохраняет покрывающие индексы подсчёта и фильтров.
	return query + ` AND b.rowid` + operator + `(SELECT copy.rowid FROM hidden_copies h JOIN books copy ON copy.id=h.book_id WHERE h.account_id=?)`, append(args, ProfileID(ctx))
}

// SetCopyHidden меняет видимость записи в профиле, сохраняя файл и состояние чтения.
func (s *Store) SetCopyHidden(ctx context.Context, id string, hidden bool) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.getRecord(ctx, id); err != nil {
		return err
	}
	statement := `DELETE FROM hidden_copies WHERE account_id=? AND book_id=?`
	if hidden {
		statement = `INSERT OR IGNORE INTO hidden_copies(account_id,book_id) VALUES(?,?)`
	}
	profile := ProfileID(ctx)
	result, err := s.db.ExecContext(ctx, statement, profile, id)
	if err == nil && s.onProfileFacetsChanged != nil {
		if affected, countErr := result.RowsAffected(); countErr != nil || affected > 0 {
			s.onProfileFacetsChanged(profile)
		}
	}
	return err
}

// CopyHidden определяет видимость кандидата в текущем профиле.
func (s *Store) CopyHidden(ctx context.Context, id string) (bool, error) {
	var hidden bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM hidden_copies WHERE account_id=? AND book_id=?)`, ProfileID(ctx), id).Scan(&hidden)
	return hidden, err
}

// CopyCandidates выбирает ограниченную группу доступных для сравнения локальных записей.
func (s *Store) CopyCandidates(ctx context.Context, id string) ([]Record, bool, error) {
	return s.copyCandidates(ctx, id, ` AND b.format=origin.format AND b.size=origin.size`, maxCopyCandidates)
}

// MetadataCopyCandidates выбирает одноимённые книги с тем же языком для проверки состава авторов.
func (s *Store) MetadataCopyCandidates(ctx context.Context, id string) ([]Record, bool, error) {
	return s.copyCandidates(ctx, id, "", 64)
}

func (s *Store) copyCandidates(ctx context.Context, id, exactFile string, limit int) ([]Record, bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+recordColumns+`
		FROM books origin JOIN books b INDEXED BY books_title ON b.title_norm=origin.title_norm
		`+readingJoin+`
		WHERE origin.id=? AND origin.account_id IN ('',?) AND `+bookVisibility+` AND b.id<>origin.id AND b.language=origin.language
		AND b.index_present=1 AND b.index_deleted=0 AND COALESCE(json_extract(b.location,'$.url'),'')=''
		`+exactFile+` ORDER BY b.id LIMIT ?`, ProfileID(ctx), id, ProfileID(ctx), ProfileID(ctx), limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var candidates []Record
	for rows.Next() {
		if len(candidates) == limit {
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

// EditionCandidates возвращает ограниченную группу одноимённых локальных изданий одного формата.
func (s *Store) EditionCandidates(ctx context.Context, formatID, title, language string) ([]Record, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+recordColumns+` FROM books b INDEXED BY books_title`+readingJoin+`
		WHERE `+bookVisibility+` AND b.title_norm=? AND b.language=? AND b.format=?
		AND b.index_present=1 AND b.index_deleted=0 AND b.availability IN ('present','unknown')
		AND COALESCE(json_extract(b.location,'$.url'),'')='' ORDER BY b.id LIMIT ?`, ProfileID(ctx), ProfileID(ctx), title, language, formatID, maxCopyCandidates)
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
