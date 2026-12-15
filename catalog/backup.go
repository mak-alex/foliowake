package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
)

// PersonalData содержит личные записи и книжные ссылки, необходимые для их восстановления.
type PersonalData struct {
	Books       []Record     `json:"books"`
	Annotations []Annotation `json:"annotations"`
	Collections []Collection `json:"collections"`
	Members     []Membership `json:"members"`
	StudyNotes  []StudyNote  `json:"study_notes,omitempty"`
}

// Membership связывает устойчивые идентификаторы обычной полки и книги.
type Membership struct {
	CollectionID string `json:"collection_id"`
	BookID       string `json:"book_id"`
}

// OpenSnapshotSource открывает каталог закрытого профиля исключительно на чтение.
func OpenSnapshotSource(ctx context.Context, path string) (*Store, error) {
	if err := registerComicQueries(); err != nil {
		return nil, err
	}
	u := sqliteFileURL(path)
	u.RawQuery = "mode=ro&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// CopySnapshot переносит согласованный каталог в отдельный файл с учётом журнала SQLite.
func (s *Store) CopySnapshot(ctx context.Context, path string) error {
	_, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}

// PersonalSnapshot читает все личные записи в согласованной транзакции SQLite.
func (s *Store) PersonalSnapshot(ctx context.Context, coverRoot string, maxBytes int64) (PersonalData, int64, error) {
	var data PersonalData
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return data, 0, err
	}
	defer tx.Rollback()
	var hasTextEncoding bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('books') WHERE name='text_encoding')`).Scan(&hasTextEncoding); err != nil {
		return data, 0, err
	}
	columns, encoding := recordColumns, `b.text_encoding<>'' OR `
	if !hasTextEncoding {
		columns, encoding = strings.Replace(columns, "b.text_encoding", "''", 1), ""
	}
	from, books, annotations, collections, memberships := legacyRecordFrom, "", "", "", ""
	var scoped bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('books') WHERE name='account_id')`).Scan(&scoped); err != nil {
		return data, 0, err
	}
	if scoped {
		from = legacyRecordFrom + ` AND r.account_id='' `
		books = `b.account_id='' AND `
		annotations = ` WHERE a.account_id=''`
		collections = ` WHERE account_id=''`
		memberships = ` WHERE collection_id IN (SELECT id FROM collections WHERE account_id='')`
	}
	data.Books, err = backupRows(ctx, tx, &maxBytes, scanRecord, `SELECT `+columns+from+`
		WHERE `+books+`(`+encoding+`r.book_id IS NOT NULL OR b.metadata_state='manual' OR
		(?<>'' AND substr(b.cover_path,1,length(?))=?) OR EXISTS(SELECT 1 FROM annotations a WHERE a.book_id=b.id`+strings.Replace(annotations, " WHERE ", " AND ", 1)+`)
		OR EXISTS(SELECT 1 FROM collection_books c WHERE c.book_id=b.id`+strings.Replace(memberships, " WHERE ", " AND ", 1)+`)) ORDER BY b.id`,
		coverRoot, coverRoot, coverRoot)
	if err != nil {
		return data, 0, err
	}
	var tagsColumn, reviewColumn bool
	if err := tx.QueryRowContext(ctx, `SELECT count(CASE WHEN name='tags' THEN 1 END),count(CASE WHEN name='review' THEN 1 END) FROM pragma_table_info('annotations')`).Scan(&tagsColumn, &reviewColumn); err != nil {
		return data, 0, err
	}
	noteColumns := strings.Replace(annotationColumns, "b.title,b.author_text,b.format", "'','',''", 1)
	if !tagsColumn {
		noteColumns = strings.Replace(noteColumns, "a.tags", "'[]'", 1)
	}
	if !reviewColumn {
		noteColumns = strings.Replace(noteColumns, "a.review", "NULL", 1)
	}
	data.Annotations, err = backupRows(ctx, tx, &maxBytes, scanAnnotation, `SELECT `+noteColumns+` FROM annotations a`+annotations+` ORDER BY a.id`)
	if err != nil {
		return data, 0, err
	}
	data.Collections, err = backupRows(ctx, tx, &maxBytes, func(row scanner) (Collection, error) {
		var c Collection
		err := row.Scan(&c.ID, &c.Name, &c.Description, &c.Query, &c.CreatedAt)
		return c, err
	}, `SELECT id,name,description,query,created_at FROM collections`+collections+` ORDER BY id`)
	if err != nil {
		return data, 0, err
	}
	data.Members, err = backupRows(ctx, tx, &maxBytes, func(row scanner) (Membership, error) {
		var member Membership
		err := row.Scan(&member.CollectionID, &member.BookID)
		return member, err
	}, `SELECT collection_id,book_id FROM collection_books`+memberships+` ORDER BY collection_id,book_id`)
	if err != nil {
		return data, 0, err
	}
	var studyNotesTable bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='study_notes')`).Scan(&studyNotesTable); err != nil {
		return data, 0, err
	}
	if studyNotesTable {
		data.StudyNotes, err = backupRows(ctx, tx, &maxBytes, scanStudyNote, `SELECT `+studyNoteColumns+
			` FROM study_notes n JOIN collections c ON c.id=n.collection_id WHERE c.account_id='' AND c.query='' ORDER BY n.id`)
		if err != nil {
			return data, 0, err
		}
	}
	return data, maxBytes, tx.Commit()
}

func backupRows[T any](ctx context.Context, tx *sql.Tx, remaining *int64, scan func(scanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []T
	for rows.Next() {
		value, err := scan(rows)
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		*remaining -= int64(len(raw) + 1)
		if *remaining < 0 {
			return nil, errors.New("личные данные превышают предельный размер копии")
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

// RestorePersonalData устанавливает проверенную копию в пустой каталог одной транзакцией.
func (s *Store) RestorePersonalData(ctx context.Context, data PersonalData) error {
	return s.applyPersonalData(ctx, data, false, "")
}

// MergePersonalData переносит данные, сохраняя текущие ручные правки и более новые записи.
func (s *Store) MergePersonalData(ctx context.Context, data PersonalData, coverRoot string) error {
	return s.applyPersonalData(ctx, data, true, coverRoot)
}

func (s *Store) applyPersonalData(ctx context.Context, data PersonalData, merge bool, coverRoot string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !merge {
		var occupied bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM books) OR EXISTS(SELECT 1 FROM collections)`).Scan(&occupied); err != nil {
			return err
		}
		if occupied {
			return errors.New("каталог для восстановления должен быть пустым")
		}
	}
	for _, r := range data.Books {
		var present bool
		if merge {
			present, err = mergePersonalBook(ctx, tx, r, coverRoot)
		}
		if err != nil {
			return err
		}
		if !present {
			if err = insertPersonalBook(ctx, tx, r); err != nil {
				return err
			}
		}
		if r.State.UpdatedAt != 0 {
			position, err := json.Marshal(r.State.Position)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO reading_states(book_id,favorite,status,rating,position,fraction,updated_at)
				VALUES(?,?,?,?,?,?,?) ON CONFLICT(account_id,book_id) DO UPDATE SET favorite=excluded.favorite,status=excluded.status,
				rating=excluded.rating,position=excluded.position,fraction=excluded.fraction,updated_at=excluded.updated_at
				WHERE excluded.updated_at>reading_states.updated_at`, r.ID, r.State.Favorite, r.State.Status, r.State.Rating, string(position),
				r.State.Position.Fraction, r.State.UpdatedAt); err != nil {
				return err
			}
		}
	}
	for _, a := range data.Annotations {
		position, err := json.Marshal(a.Position)
		if err != nil {
			return err
		}
		tags, err := NormalizeAnnotationTags(a.Tags)
		if err != nil {
			return err
		}
		tagData, err := json.Marshal(tags)
		if err != nil {
			return err
		}
		review, err := annotationReview(a.Review)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO annotations(id,book_id,kind,title,text,color,tags,position,created_at,updated_at,review)
			VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET kind=excluded.kind,title=excluded.title,text=excluded.text,
			color=excluded.color,tags=excluded.tags,position=excluded.position,updated_at=excluded.updated_at,review=COALESCE(excluded.review,annotations.review)
			WHERE annotations.account_id='' AND excluded.book_id=annotations.book_id AND excluded.updated_at>annotations.updated_at`,
			a.ID, a.BookID, a.Kind, a.Title, a.Text, a.Color, string(tagData), string(position), a.CreatedAt, a.UpdatedAt, review); err != nil {
			return err
		}
	}
	for _, c := range data.Collections {
		if _, err = tx.ExecContext(ctx, `INSERT INTO collections(id,name,description,query,created_at) VALUES(?,?,?,?,?) ON CONFLICT(id) DO NOTHING`,
			c.ID, c.Name, c.Description, c.Query, c.CreatedAt); err != nil {
			return err
		}
	}
	for _, member := range data.Members {
		if _, err = tx.ExecContext(ctx, `INSERT INTO collection_books(collection_id,book_id) SELECT id,? FROM collections WHERE id=? AND account_id='' ON CONFLICT DO NOTHING`,
			member.BookID, member.CollectionID); err != nil {
			return err
		}
	}
	for _, note := range data.StudyNotes {
		if err := note.Validate(); err != nil {
			return err
		}
		citations, err := json.Marshal(note.Citations)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO study_notes(id,collection_id,title,body,citations,revision)
			SELECT ?,id,?,?,?,? FROM collections WHERE id=? AND account_id='' AND query='' ON CONFLICT(id) DO NOTHING`,
			note.ID, note.Title, note.Body, string(citations), note.Revision, note.CollectionID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func insertPersonalBook(ctx context.Context, tx *sql.Tx, r Record) error {
	metadata, err := json.Marshal(r.Metadata)
	if err != nil {
		return err
	}
	location, err := json.Marshal(r.Location)
	if err != nil {
		return err
	}
	genres, err := json.Marshal(r.Metadata.Genres)
	if err != nil {
		return err
	}
	authors := strings.Join(r.Metadata.Authors, ", ")
	if _, err = tx.ExecContext(ctx, upsertSQL, r.ID, "", r.SourceID, r.Key, r.LibraryID, string(metadata), r.Metadata.Title,
		strings.ToLower(r.Metadata.Title), authors, strings.ToLower(authors), r.Metadata.Language, string(genres),
		r.Metadata.Series, r.Metadata.Description, r.Format, r.Size, string(location), r.Location.Archive,
		r.Location.Member, "unknown", r.IndexDeleted, "", 0, r.AddedAt, r.UpdatedAt); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE books SET index_present=?,metadata_state=?,metadata_source=?,text_encoding=?,
		cover_path=?,cover_mime=?,cover_source=? WHERE id=?`, r.IndexPresent, r.MetadataState, r.MetadataSource, r.TextEncoding,
		r.CoverPath, r.CoverMIME, r.CoverSource, r.ID)
	return err
}

func mergePersonalBook(ctx context.Context, tx *sql.Tx, r Record, coverRoot string) (bool, error) {
	var metadataState, coverPath, encoding string
	err := tx.QueryRowContext(ctx, `SELECT metadata_state,cover_path,text_encoding FROM books WHERE id=?`, r.ID).Scan(&metadataState, &coverPath, &encoding)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if r.MetadataState == "manual" && metadataState != "manual" {
		if err := writeMetadata(ctx, tx, r.ID, r.Metadata, true, r.MetadataSource); err != nil {
			return true, err
		}
	}
	if encoding == "" && r.TextEncoding != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE books SET text_encoding=? WHERE id=?`, r.TextEncoding, r.ID); err != nil {
			return true, err
		}
	}
	if r.CoverPath != "" && !strings.HasPrefix(filepath.Clean(coverPath), coverRoot) {
		_, err = tx.ExecContext(ctx, `UPDATE books SET cover_path=?,cover_mime=?,cover_source=? WHERE id=?`, r.CoverPath, r.CoverMIME, r.CoverSource, r.ID)
	}
	return true, err
}
