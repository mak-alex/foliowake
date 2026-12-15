// Package catalog хранит каталог и пользовательские данные независимо от источников и интерфейсов.
package catalog

import (
	"libreshelf/book"
	"libreshelf/source"
)

// Page является типизированной страницей результатов с ограниченным числом элементов.
type Page[T any] struct {
	Items  []T   `json:"items"`
	Total  int64 `json:"total"`
	Limit  int   `json:"limit"`
	Offset int   `json:"offset"`
}

// State хранится отдельно от внешних метаданных и переживает повторную индексацию.
type State struct {
	Favorite  bool          `json:"favorite"`
	Status    string        `json:"status"`
	Rating    int           `json:"rating"`
	Position  book.Position `json:"position"`
	UpdatedAt int64         `json:"updated_at"`
}

// Record представляет конкретный ресурс книги; перевод и формат не объединяются по названию.
type Record struct {
	ID             string         `json:"id"`
	SourceID       string         `json:"source_id"`
	Key            string         `json:"key"`
	LibraryID      string         `json:"library_id,omitempty"`
	Metadata       book.Metadata  `json:"metadata"`
	Format         string         `json:"format"`
	SeriesGroup    string         `json:"series_group,omitempty"`
	TextEncoding   string         `json:"text_encoding,omitempty"`
	Size           int64          `json:"size"`
	Location       source.Locator `json:"location"`
	Availability   string         `json:"availability"`
	IndexDeleted   bool           `json:"index_deleted"`
	IndexPresent   bool           `json:"index_present"`
	MetadataSource string         `json:"metadata_source"`
	CoverSource    string         `json:"cover_source"`
	MetadataState  string         `json:"metadata_state"`
	AddedAt        int64          `json:"added_at"`
	UpdatedAt      int64          `json:"updated_at"`
	State          State          `json:"state"`
	CoverPath      string         `json:"-"`
	CoverMIME      string         `json:"-"`

	SeriesAliases []string `json:"series_aliases,omitempty"`
}

// Query задаёт комбинируемые фильтры; разные значения одного фасета объединяются по ИЛИ.
type Query struct {
	Q              string
	Languages      []string
	Formats        []string
	Genres         []string
	Author         string
	Series         string
	SeriesGroup    string
	SeriesAuthor   *string
	SeriesLanguage string
	Rules          *Rule
	Status         string
	Favorite       *bool
	SourceID       string
	CollectionID   string
	IncludeDeleted bool
	LocalOriginals bool
	HiddenCopies   bool
	IndexDeleted   *bool
	Availability   string
	Sort           string
	Limit          int
	Offset         int

	metadataMatch            string
	comicAliasMatches        []comicAliasMatch
	comicLiteralAliasMatches []comicAliasMatch
}

// Facet представляет код и локализуемую подпись фильтра.
type Facet struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Count int64  `json:"count"`
}

// Facets описывает реальные значения, обнаруженные в текущем каталоге.
type Facets struct {
	Languages []Facet `json:"languages"`
	Genres    []Facet `json:"genres"`
	Formats   []Facet `json:"formats"`
	Sources   []Facet `json:"sources"`
	Statuses  []Facet `json:"statuses"`
	Total     int64   `json:"total"`
}

// Stats содержит агрегаты без привязки к визуальному представлению.
type Stats struct {
	Books       int64 `json:"books"`
	Reading     int64 `json:"reading"`
	Finished    int64 `json:"finished"`
	Favorites   int64 `json:"favorites"`
	Notes       int64 `json:"notes"`
	Collections int64 `json:"collections"`
	Sources     int64 `json:"sources"`
	Missing     int64 `json:"missing"`
	Unverified  int64 `json:"unverified"`
	Deleted     int64 `json:"deleted"`
}

// StatePatch различает отсутствие свойства и его явное обнуление.
type StatePatch struct {
	Favorite           *bool          `json:"favorite,omitempty"`
	Status             *string        `json:"status,omitempty"`
	StatusBase         *string        `json:"status_base,omitempty"`
	Rating             *int           `json:"rating,omitempty"`
	Position           *book.Position `json:"position,omitempty"`
	PositionBase       *book.Position `json:"position_base,omitempty"`
	StateUpdatedAtBase *int64         `json:"state_updated_at_base,omitempty"`
	StartReading       bool           `json:"-"`
}

// Annotation связывает пользовательский текст с устойчивой позицией ресурса.
type Annotation struct {
	ID         string           `json:"id"`
	BookID     string           `json:"book_id"`
	BookTitle  string           `json:"book_title"`
	BookAuthor string           `json:"-"`
	BookFormat string           `json:"-"`
	Kind       string           `json:"kind"`
	Title      string           `json:"title"`
	Text       string           `json:"text"`
	Color      string           `json:"color"`
	Tags       []string         `json:"tags,omitempty"`
	Review     *book.ReviewCard `json:"review,omitempty"`
	Position   book.Position    `json:"position"`
	CreatedAt  int64            `json:"created_at"`
	UpdatedAt  int64            `json:"updated_at"`
}

// Collection является обычной полкой либо сохранённым запросом.
type Collection struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Query       string `json:"query"`
	Count       int64  `json:"count"`
	CreatedAt   int64  `json:"created_at"`
}
