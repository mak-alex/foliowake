// Package metadata определяет сменные источники внешних библиографических сведений.
package metadata

import (
	"context"
	"libreshelf/book"
)

// Candidate сохраняет происхождение и основания сопоставления; оценка не является вероятностью.
type Candidate struct {
	ID         string        `json:"id"`
	Provider   string        `json:"provider"`
	SourceURL  string        `json:"source_url"`
	Kind       string        `json:"kind,omitempty"`
	Metadata   book.Metadata `json:"metadata"`
	CoverURL   string        `json:"cover_url,omitempty"`
	Confidence float64       `json:"confidence"`
	ExactISBN  bool          `json:"exact_isbn"`
	Reasons    []string      `json:"reasons"`
}

const (
	KindWork           = "work"
	KindCollection     = "collection"
	KindRelatedEdition = "related_edition"
)

// Provider возвращает проверяемые предложения, не изменяя локальный каталог самостоятельно.
type Provider interface {
	ID() string
	Search(context.Context, book.Metadata) ([]Candidate, error)
	Cover(context.Context, Candidate) ([]byte, string, error)
}
