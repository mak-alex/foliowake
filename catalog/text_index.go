package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"libreshelf/book"
	"libreshelf/source"
)

const textSchema = `
CREATE TABLE IF NOT EXISTS text_archive_versions(source_id TEXT NOT NULL,path TEXT NOT NULL,version TEXT NOT NULL,PRIMARY KEY(source_id,path)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS text_documents(
 book_id TEXT PRIMARY KEY REFERENCES books(id),source_version TEXT NOT NULL,archive_version TEXT NOT NULL,content_id TEXT NOT NULL,state TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS pdf_ocr_publications(
 book_id TEXT PRIMARY KEY REFERENCES text_documents(book_id) ON DELETE CASCADE,revision TEXT NOT NULL
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS text_parts(
 id INTEGER PRIMARY KEY,book_id TEXT NOT NULL REFERENCES text_documents(book_id) ON DELETE CASCADE,
 chapter INTEGER NOT NULL,block INTEGER NOT NULL,page INTEGER NOT NULL,offset INTEGER NOT NULL,body TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS text_parts_book ON text_parts(book_id);
CREATE VIRTUAL TABLE IF NOT EXISTS text_fts USING fts5(body,content='text_parts',content_rowid='id',tokenize='unicode61 remove_diacritics 2',prefix='2 3');
CREATE TRIGGER IF NOT EXISTS text_parts_ai AFTER INSERT ON text_parts BEGIN
 INSERT INTO text_fts(rowid,body) VALUES(new.id,new.body);
END;
CREATE TRIGGER IF NOT EXISTS text_parts_ad AFTER DELETE ON text_parts BEGIN
 INSERT INTO text_fts(text_fts,rowid,body) VALUES('delete',old.id,old.body);
END;
`

// TextScope ограничивает полнотекстовый индекс источником и/или полкой.
type TextScope struct {
	SourceID     string `json:"source_id,omitempty"`
	CollectionID string `json:"collection_id,omitempty"`
}

// TextCoverage описывает полноту индекса среди доступных публикаций поддерживаемых форматов.
type TextCoverage struct {
	Eligible  int `json:"eligible"`
	Indexed   int `json:"indexed"`
	NoText    int `json:"no_text"`
	Unindexed int `json:"unindexed"`
}

// TextTarget фиксирует местоположение и версию публикации до фонового разбора.
type TextTarget struct {
	ID             string
	Location       source.Locator
	Format         string
	TextEncoding   string
	SourceVersion  string
	ArchiveVersion string
	OCRRevision    string
	ocrContentID   string
}

// TextPart хранит ограниченный участок исходного блока с его смысловыми координатами.
type TextPart struct {
	Chapter, Block, Page, Offset int
	Body                         string
}

// TextHit содержит выдержку и проверяемую привязку к определённому содержимому книги.
type TextHit struct {
	BookID   string        `json:"book_id"`
	Title    string        `json:"title"`
	Excerpt  string        `json:"excerpt"`
	Position book.Position `json:"position"`
}

const textSourceVersion = `(b.source_sig || CASE WHEN b.text_encoding<>'' THEN ':' || b.text_encoding ELSE '' END)`

const currentTextDocuments = ` FROM books b LEFT JOIN text_archive_versions av ON av.source_id=b.source_id AND av.path=b.archive
 LEFT JOIN text_documents d ON d.book_id=b.id AND d.source_version=` + textSourceVersion + ` AND d.archive_version=COALESCE(av.version,'') `

const textEligible = ` b.index_present=1 AND b.index_deleted=0 AND b.availability='present'
 AND ` + bookVisibility + ` AND b.format IN (SELECT value FROM json_each(?)) AND (?='' OR b.source_id=?) `

func (s *Store) textScope(ctx context.Context, scope TextScope, formats []string, includeHidden bool) (string, []any, error) {
	encoded, _ := json.Marshal(formats)
	where, args, err := s.collectionBookFilter(ctx, scope.CollectionID)
	where = textEligible + where
	args = append([]any{ProfileID(ctx), string(encoded), scope.SourceID, scope.SourceID}, args...)
	if scope.CollectionID == "" && !includeHidden {
		where, args = restrictHiddenCopies(ctx, where, args, false)
	}
	return where, args, err
}

// TextCoverage сверяет готовые записи с действующими версиями источников.
func (s *Store) TextCoverage(ctx context.Context, scope TextScope, formats []string) (TextCoverage, error) {
	var out TextCoverage
	where, args, err := s.textScope(ctx, scope, formats, false)
	if err != nil {
		return out, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT count(*),COALESCE(sum(d.state='indexed'),0),COALESCE(sum(d.state='no_text'),0)`+
		currentTextDocuments+`WHERE `+where, args...).Scan(&out.Eligible, &out.Indexed, &out.NoText)
	out.Unindexed = out.Eligible - out.Indexed - out.NoText
	return out, err
}

// TextTargets отбирает ограниченную порцию публикаций без готового индекса текущей версии.
func (s *Store) TextTargets(ctx context.Context, scope TextScope, ids, formats []string, limit int) ([]TextTarget, error) {
	where, args, err := s.textScope(ctx, scope, formats, len(ids) != 0)
	if err != nil {
		return nil, err
	}
	encoded, _ := json.Marshal(ids)
	rows, err := s.db.QueryContext(ctx, `SELECT b.id,b.location,b.format,b.text_encoding,`+textSourceVersion+`,COALESCE(av.version,'')`+currentTextDocuments+
		`WHERE `+where+` AND d.book_id IS NULL AND (? OR b.id IN (SELECT value FROM json_each(?)))
		ORDER BY b.source_id,b.archive,b.source_key LIMIT ?`, append(args, len(ids) == 0, string(encoded), limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TextTarget
	for rows.Next() {
		var loc string
		var target TextTarget
		if err := rows.Scan(&target.ID, &loc, &target.Format, &target.TextEncoding, &target.SourceVersion, &target.ArchiveVersion); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(loc), &target.Location); err != nil {
			return nil, err
		}
		out = append(out, target)
	}
	return out, rows.Err()
}

// PDFTextTarget фиксирует версию доступного PDF, включая уже проиндексированные книги.
func (s *Store) PDFTextTarget(ctx context.Context, id string) (TextTarget, string, error) {
	where, args, err := s.textScope(ctx, TextScope{}, []string{"pdf"}, true)
	if err != nil {
		return TextTarget{}, "", err
	}
	var location, indexedContent string
	var target TextTarget
	err = s.db.QueryRowContext(ctx, `SELECT b.id,b.location,b.format,b.text_encoding,`+textSourceVersion+
		`,COALESCE(av.version,''),COALESCE(d.content_id,''),COALESCE(o.revision,'')`+currentTextDocuments+
		` LEFT JOIN pdf_ocr_publications o ON o.book_id=d.book_id WHERE `+where+` AND b.id=?`, append(args, id)...).
		Scan(&target.ID, &location, &target.Format, &target.TextEncoding, &target.SourceVersion, &target.ArchiveVersion, &indexedContent, &target.OCRRevision)
	if err != nil {
		return TextTarget{}, "", err
	}
	if err = json.Unmarshal([]byte(location), &target.Location); err != nil {
		return TextTarget{}, "", err
	}
	target.ocrContentID = indexedContent
	return target, indexedContent, nil
}

// PDFOCRRevision возвращает ревизию текущего PDF, доступного указанному профилю.
func (s *Store) PDFOCRRevision(ctx context.Context, id, contentID string) (string, error) {
	target, indexed, err := s.PDFTextTarget(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil || contentID != indexed {
		return "", err
	}
	return target.OCRRevision, nil
}

// SaveTextIndex заменяет индекс книги только при сохранении версии, взятой до разбора.
func (s *Store) SaveTextIndex(ctx context.Context, target TextTarget, contentID string, parts []TextPart) (bool, error) {
	return s.saveTextIndex(ctx, target, contentID, "", parts)
}

// SavePDFOCRIndex публикует ревизию распознавания и её текст одним коммитом.
func (s *Store) SavePDFOCRIndex(ctx context.Context, target TextTarget, contentID, revision string, parts []TextPart) (bool, error) {
	if revision == "" || len(parts) == 0 {
		return false, errors.New("нет готового распознанного текста")
	}
	return s.saveTextIndex(ctx, target, contentID, revision, parts)
}

func (s *Store) saveTextIndex(ctx context.Context, target TextTarget, contentID, revision string, parts []TextPart) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var version, archiveVersion, previousOCR, previousContent string
	err = tx.QueryRowContext(ctx, `SELECT `+textSourceVersion+`,COALESCE(av.version,''),COALESCE(o.revision,''),COALESCE(d.content_id,'')`+
		currentTextDocuments+` LEFT JOIN pdf_ocr_publications o ON o.book_id=d.book_id
		WHERE b.id=? AND b.index_present=1 AND b.index_deleted=0 AND b.availability='present' AND `+bookVisibility,
		target.ID, ProfileID(ctx)).Scan(&version, &archiveVersion, &previousOCR, &previousContent)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil || version != target.SourceVersion || archiveVersion != target.ArchiveVersion ||
		previousOCR != target.OCRRevision || previousOCR != "" && (revision == "" || previousContent != target.ocrContentID) {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM text_documents WHERE book_id=?`, target.ID); err != nil {
		return false, err
	}
	state := "indexed"
	if len(parts) == 0 {
		state = "no_text"
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO text_documents(book_id,source_version,archive_version,content_id,state) VALUES(?,?,?,?,?)`, target.ID, version, archiveVersion, contentID, state); err != nil {
		return false, err
	}
	if revision != "" {
		if _, err = tx.ExecContext(ctx, `INSERT INTO pdf_ocr_publications(book_id,revision) VALUES(?,?)`, target.ID, revision); err != nil {
			return false, err
		}
	}
	if len(parts) > 0 {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO text_parts(book_id,chapter,block,page,offset,body) VALUES(?,?,?,?,?,?)`)
		if err != nil {
			return false, err
		}
		defer stmt.Close()
		for _, part := range parts {
			if _, err = stmt.ExecContext(ctx, target.ID, part.Chapter, part.Block, part.Page, part.Offset, part.Body); err != nil {
				return false, err
			}
		}
	}
	err = tx.Commit()
	return err == nil, err
}

func recordArchiveTextVersion(ctx context.Context, tx *sql.Tx, sourceID, path, version string) error {
	if version == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO text_archive_versions(source_id,path,version) VALUES(?,?,?)
		ON CONFLICT(source_id,path) DO UPDATE SET version=excluded.version WHERE version<>excluded.version`, sourceID, path, version)
	return err
}

// SearchText возвращает совпадения с координатами исходных блоков и физическими страницами PDF.
func (s *Store) SearchText(ctx context.Context, q string, scope TextScope, formats []string, limit, offset int) (Page[TextHit], error) {
	limit = max(1, min(200, limit))
	offset = max(0, offset)
	out := Page[TextHit]{Items: []TextHit{}, Limit: limit, Offset: offset}
	where, args, err := s.textScope(ctx, scope, formats, false)
	if err != nil {
		return out, err
	}
	match := searchTerms(q)
	if match == "" {
		return out, nil
	}
	from := ` FROM text_fts JOIN text_parts p ON p.id=text_fts.rowid JOIN text_documents d ON d.book_id=p.book_id
		JOIN books b ON b.id=p.book_id LEFT JOIN text_archive_versions av ON av.source_id=b.source_id AND av.path=b.archive
		WHERE text_fts MATCH ? AND d.source_version=` + textSourceVersion + ` AND d.archive_version=COALESCE(av.version,'') AND ` + where
	args = append([]any{match}, args...)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `SELECT count(*)`+from, args...).Scan(&out.Total); err != nil || out.Total <= int64(offset) {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT b.id,b.title,d.content_id,p.chapter,p.block,p.page,p.offset,p.body,
		instr(highlight(text_fts,0,char(1),char(2)),char(1))-1`+from+` ORDER BY rank,p.id LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var hit TextHit
		var text string
		var offset int
		p := &hit.Position
		if err := rows.Scan(&hit.BookID, &hit.Title, &p.ContentID, &p.Chapter, &p.Block, &p.Page, &p.Offset, &text, &offset); err != nil {
			return out, err
		}
		runes := []rune(text)
		offset = min(len(runes), max(0, offset))
		p.Offset += offset
		p.Quote = string(runes[offset:min(len(runes), offset+80)])
		hit.Excerpt = string(runes[max(0, offset-64):min(len(runes), offset+144)])
		out.Items = append(out.Items, hit)
	}
	return out, rows.Err()
}
