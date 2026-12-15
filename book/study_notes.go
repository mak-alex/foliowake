package book

import (
	"encoding/hex"
	"errors"
	"strings"
)

const maxStudyRevision = 1<<53 - 1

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
	if !ValidStudyID(n.ID) || n.Revision < 1 || n.Revision > maxStudyRevision {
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
		if !ValidStudyID(c.AnnotationID) || strings.TrimSpace(c.Quote) == "" || len(c.Quote) > 8192 ||
			c.Page < 0 || c.Chapter < 0 {
			return errors.New("в записи нет доступной цитаты")
		}
	}
	return nil
}

func ValidStudyID(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 32 && strings.ToLower(id) == id && err == nil
}
