package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
)

const (
	maxStudyNotes      = 1000
	maxStudyRevision   = 1<<53 - 1
	studyReceiptWindow = 64
)

var (
	ErrStudyNoteConflict  = errors.New("конспект изменён в другом сеансе")
	ErrStudyQuoteConflict = errors.New("выбранная цитата изменилась или недоступна")
)

type StudyNoteMutation struct {
	NoteID         string `json:"note_id,omitempty"`
	OperationID    string `json:"operation_id,omitempty"`
	Title          string `json:"title"`
	Body           string `json:"body"`
	CitationID     string `json:"citation_id"`
	CitationSHA256 string `json:"citation_sha256,omitempty"`
	Revision       int64  `json:"revision"`
}

type StudyQuote struct {
	AnnotationID string `json:"annotation_id"`
	Quote        string `json:"quote"`
	Title        string `json:"book_title"`
	Author       string `json:"author"`
	Format       string `json:"format"`
	Chapter      int    `json:"chapter"`
	Page         int    `json:"page"`
}

type StudyNote struct {
	ID           string       `json:"id"`
	CollectionID string       `json:"collection_id"`
	Title        string       `json:"title"`
	Body         string       `json:"body"`
	Citations    []StudyQuote `json:"citations,omitempty"`
	Revision     int64        `json:"revision"`
}

func (n StudyNote) Validate() error {
	if !validStudyID(n.ID) || n.Revision < 1 || n.Revision > maxStudyRevision {
		return errors.New("неверный идентификатор или версия конспекта")
	}
	if strings.TrimSpace(n.Title) == "" || len(n.Title) > 512 || len(n.Body) > 128<<10 ||
		strings.ContainsAny(n.Title, "\r\n\x00") || strings.ContainsRune(n.Body, 0) {
		return errors.New("нужен заголовок до 512 байт и текст до 128 КиБ")
	}
	if len(n.Citations) > 30 {
		return errors.New("в конспекте допускается до 30 цитат")
	}
	for _, c := range n.Citations {
		if !validStudyID(c.AnnotationID) || strings.TrimSpace(c.Quote) == "" || len(c.Quote) > 8192 ||
			c.Page < 0 || c.Chapter < 0 {
			return errors.New("в записи нет доступной цитаты")
		}
	}
	return nil
}

func validStudyID(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 32 && strings.ToLower(id) == id && err == nil
}

const studyNoteColumns = `n.id,n.collection_id,n.title,n.body,n.citations,n.revision`
const studyNotesProfile = ` FROM study_notes n JOIN collections c ON c.id=n.collection_id
	WHERE c.account_id=? AND c.query='' AND n.collection_id=?`

func scanStudyNote(row scanner) (StudyNote, error) {
	var note StudyNote
	var citations string
	err := row.Scan(&note.ID, &note.CollectionID, &note.Title, &note.Body, &citations, &note.Revision)
	if err == nil {
		err = json.Unmarshal([]byte(citations), &note.Citations)
	}
	return note, err
}

func (s *Store) StudyNote(ctx context.Context, collectionID, id string) (StudyNote, error) {
	return scanStudyNote(s.db.QueryRowContext(ctx, `SELECT `+studyNoteColumns+studyNotesProfile+` AND n.id=?`, ProfileID(ctx), collectionID, id))
}

func (s *Store) StudyNotes(ctx context.Context, collectionID, q string) ([]StudyNote, error) {
	collection, err := s.CollectionDetails(ctx, collectionID)
	if err != nil {
		return nil, err
	}
	if collection.Query != "" {
		return nil, sql.ErrNoRows
	}
	term := strings.ToLower(strings.TrimSpace(q))
	body := "''"
	if term != "" {
		body = "n.body"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT n.id,n.title,n.revision,`+body+studyNotesProfile+` ORDER BY n.title,n.id`, ProfileID(ctx), collectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []StudyNote{}
	for rows.Next() {
		var n StudyNote
		var text string
		if err := rows.Scan(&n.ID, &n.Title, &n.Revision, &text); err != nil {
			return nil, err
		}
		if strings.Contains(strings.ToLower(n.Title+"\n"+text), term) {
			items = append(items, n)
			if len(items) == maxStudyNotes {
				break
			}
		}
	}
	return items, rows.Err()
}

func (s *Store) SaveStudyNote(ctx context.Context, collectionID, id, title, body, citationID string, revision int64) (StudyNote, error) {
	return s.ApplyStudyNote(ctx, collectionID, id == "", StudyNoteMutation{
		NoteID: id, Title: title, Body: body, CitationID: citationID, Revision: revision,
	})
}

// ApplyStudyNote сохраняет конспект и подтверждение повтора одной транзакцией.
func (s *Store) ApplyStudyNote(ctx context.Context, collectionID string, create bool, m StudyNoteMutation) (StudyNote, error) {
	m.Title = strings.TrimSpace(m.Title)
	n := StudyNote{ID: m.NoteID, CollectionID: collectionID, Title: m.Title, Body: m.Body, Revision: m.Revision + 1}
	idempotent := m.OperationID != ""
	if idempotent {
		if !validStudyID(m.NoteID) || !validStudyID(m.OperationID) || create && m.Revision != 0 {
			return n, errors.New("неверный идентификатор или основание операции конспекта")
		}
	} else if create && m.NoteID != "" || m.CitationSHA256 != "" {
		return n, errors.New("для идентификатора или отпечатка нужен идентификатор операции")
	}
	if m.CitationID != "" && idempotent {
		digest, err := hex.DecodeString(m.CitationSHA256)
		if err != nil || len(digest) != sha256.Size || hex.EncodeToString(digest) != m.CitationSHA256 {
			return n, errors.New("для цитаты нужен отпечаток выбранного текста")
		}
	} else if m.CitationSHA256 != "" {
		return n, errors.New("отпечаток передан без ссылки на цитату")
	}
	if create {
		n.Revision = 1
		if n.ID == "" {
			n.ID = NewID()
		}
	}
	if err := n.Validate(); err != nil {
		return n, err
	}
	requestHash := ""
	if idempotent {
		raw, err := json.Marshal(struct {
			StudyNoteMutation
			Create bool `json:"create"`
		}{m, create})
		if err != nil {
			return n, err
		}
		hash := sha256.Sum256(raw)
		requestHash = hex.EncodeToString(hash[:])
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return n, err
	}
	defer tx.Rollback()
	profile := ProfileID(ctx)
	var manualShelf bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM collections WHERE id=? AND account_id=? AND query='')`,
		collectionID, profile).Scan(&manualShelf); err != nil {
		return n, err
	}
	if !manualShelf {
		return n, sql.ErrNoRows
	}
	if !create || idempotent {
		current, err := scanStudyNote(tx.QueryRowContext(ctx, `SELECT `+studyNoteColumns+studyNotesProfile+` AND n.id=?`, profile, collectionID, n.ID))
		if idempotent && err == nil {
			var hash string
			var revision int64
			var citations int
			receiptErr := tx.QueryRowContext(ctx, `SELECT request_hash,revision,citation_count FROM study_note_receipt_history WHERE note_id=? AND operation_id=?
				UNION ALL SELECT request_hash,revision,? FROM study_note_receipts WHERE note_id=? AND operation_id=? AND revision=? LIMIT 1`,
				n.ID, m.OperationID, len(current.Citations), n.ID, m.OperationID, current.Revision).Scan(&hash, &revision, &citations)
			if receiptErr == nil {
				if hash != requestHash || revision != n.Revision || revision > current.Revision || citations < 0 || citations > len(current.Citations) {
					return n, ErrStudyNoteConflict
				}
				// Цитаты только добавляются, а исходные заголовок и текст уже сверены по хэшу запроса.
				n.Citations = current.Citations[:citations]
				return n, nil
			}
			if !errors.Is(receiptErr, sql.ErrNoRows) {
				return n, receiptErr
			}
		}
		if create {
			if err == nil {
				return n, ErrStudyNoteConflict
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return n, err
			}
		} else {
			if err != nil {
				return n, err
			}
			if m.Revision != current.Revision {
				return n, ErrStudyNoteConflict
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO study_note_receipt_history(note_id,revision,operation_id,request_hash,citation_count)
				SELECT note_id,revision,operation_id,request_hash,? FROM study_note_receipts WHERE note_id=? AND revision=?`,
				len(current.Citations), n.ID, current.Revision); err != nil {
				return n, err
			}
			n.Citations = current.Citations
		}
	}
	if m.CitationID != "" {
		a, err := scanAnnotation(tx.QueryRowContext(ctx, `SELECT `+annotationColumns+
			` FROM annotations a JOIN books b ON b.id=a.book_id WHERE a.id=? AND a.account_id=?`, m.CitationID, profile))
		if idempotent && errors.Is(err, sql.ErrNoRows) {
			return n, ErrStudyQuoteConflict
		}
		if err != nil {
			return n, err
		}
		if idempotent {
			hash := sha256.Sum256([]byte(a.Position.Quote))
			if hex.EncodeToString(hash[:]) != m.CitationSHA256 {
				return n, ErrStudyQuoteConflict
			}
		}
		for _, citation := range n.Citations {
			if citation.AnnotationID == a.ID {
				return n, errors.New("цитата уже есть в конспекте")
			}
		}
		n.Citations = append(n.Citations, StudyQuote{a.ID, a.Position.Quote, a.BookTitle, a.BookAuthor, a.BookFormat, a.Position.Chapter, a.Position.Page})
	}
	if err := n.Validate(); err != nil {
		return n, err
	}
	raw, err := json.Marshal(n.Citations)
	if err != nil {
		return n, err
	}
	var res sql.Result
	if create {
		res, err = tx.ExecContext(ctx, `INSERT INTO study_notes(id,collection_id,title,body,citations,revision) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`,
			n.ID, collectionID, n.Title, n.Body, string(raw), n.Revision)
	} else {
		res, err = tx.ExecContext(ctx, `UPDATE study_notes SET title=?,body=?,citations=?,revision=? WHERE id=? AND collection_id=? AND revision=?`,
			n.Title, n.Body, string(raw), n.Revision, n.ID, collectionID, m.Revision)
	}
	if err != nil {
		return n, err
	}
	if count, err := res.RowsAffected(); err != nil {
		return n, err
	} else if count != 1 {
		return n, ErrStudyNoteConflict
	}
	if idempotent {
		if _, err := tx.ExecContext(ctx, `INSERT INTO study_note_receipts(note_id,operation_id,request_hash,revision) VALUES(?,?,?,?)
			ON CONFLICT(note_id) DO UPDATE SET operation_id=excluded.operation_id,request_hash=excluded.request_hash,revision=excluded.revision`,
			n.ID, m.OperationID, requestHash, n.Revision); err != nil {
			return n, err
		}
	}
	if n.Revision > studyReceiptWindow {
		if _, err := tx.ExecContext(ctx, `DELETE FROM study_note_receipt_history WHERE note_id=? AND revision<=?`,
			n.ID, n.Revision-studyReceiptWindow); err != nil {
			return n, err
		}
	}
	return n, tx.Commit()
}
