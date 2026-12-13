// Package source определяет независимые источники книжного каталога и местоположения файлов.
package source

import (
	"context"
	"io"
	"libreshelf/book"
	"strings"
)

const DefaultOPDSURL = "https://flibusta.is/opds"

// DefaultOPDS возвращает общедоступный каталог, доступный при первом запуске.
func DefaultOPDS() Definition {
	return Definition{ID: "flibusta-opds", Kind: "opds", Name: "Flibusta OPDS", URL: DefaultOPDSURL, Enabled: true}
}

// IsDefaultOPDS распознаёт ранее подключённое определение того же каталога.
func IsDefaultOPDS(def Definition) bool {
	return def.Kind == "opds" && strings.TrimRight(def.URL, "/") == DefaultOPDSURL
}

// Definition задаёт сериализуемую конфигурацию источника для файла настроек и интерфейсов.
type Definition struct {
	ID             string   `json:"id"`
	Kind           string   `json:"kind"`
	Name           string   `json:"name"`
	Path           string   `json:"path,omitempty"`
	ArchiveRoot    string   `json:"archive_root,omitempty"`
	URL            string   `json:"url,omitempty"`
	Enabled        bool     `json:"enabled"`
	Recursive      bool     `json:"recursive"`
	MaintainINPX   bool     `json:"maintain_inpx,omitempty"`
	INPXFolders    []string `json:"inpx_folders,omitempty"`
	IncludeDeleted bool     `json:"include_deleted"`
	MaxPages       int      `json:"max_pages,omitempty"`
	Extensions     []string `json:"extensions,omitempty"`

	ComicSeriesAliases []book.ComicSeriesAlias `json:"comic_series_aliases,omitempty"`
}

// Locator определяет физическое или сетевое местоположение без изменения идентичности книги.
type Locator struct {
	Path    string `json:"path,omitempty"`
	Archive string `json:"archive,omitempty"`
	Member  string `json:"member,omitempty"`
	URL     string `json:"url,omitempty"`
}

// Entry является наблюдением источника; пометка удаления не определяет доступность файла.
type Entry struct {
	Key          string        `json:"key"`
	LibraryID    string        `json:"library_id,omitempty"`
	SourceID     string        `json:"source_id"`
	Location     Locator       `json:"location"`
	Format       string        `json:"format"`
	Size         int64         `json:"size"`
	Modified     int64         `json:"modified"`
	Revision     string        `json:"revision,omitempty"`
	CRC32        uint32        `json:"crc32,omitempty"`
	Metadata     book.Metadata `json:"metadata"`
	IndexDeleted bool          `json:"index_deleted"`
	Availability string        `json:"availability"`
	Links        []Link        `json:"links,omitempty"`

	ComicAmbiguity *book.ComicFilenameAmbiguity `json:"-"`
}

// Provider перечисляет записи потоково и не владеет каталогом или пользовательским интерфейсом.
type Provider interface {
	Kind() string
	Scan(context.Context, Definition, func(Entry) error) error
}

// ScanCursor обозначает последнюю зафиксированную строку неизменившегося источника.
type ScanCursor struct {
	Member  int `json:"member"`
	Line    int `json:"line"`
	Entries int `json:"entries"`
}

// ResumableProvider перечисляет записи после сохранённой позиции в источнике.
type ResumableProvider interface {
	Provider
	ScanFrom(context.Context, Definition, ScanCursor, func(Entry, ScanCursor) error) error
}

// Link представляет переход внутри внешнего каталога или способ получения публикации.
type Link struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Rel         string `json:"rel"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
	Format      string `json:"format,omitempty"`
	Size        int64  `json:"size,omitempty"`
}

// Feed является одной страницей OPDS, включающей навигацию и доступные публикации.
type Feed struct {
	Title       string   `json:"title"`
	URL         string   `json:"url"`
	Entries     []Entry  `json:"entries"`
	Links       []Link   `json:"links"`
	Next        string   `json:"next,omitempty"`
	Search      string   `json:"search,omitempty"`
	SearchType  string   `json:"search_type,omitempty"`
	SearchModes []string `json:"search_modes,omitempty"`
}

// Browser расширяет источник навигацией без неконтролируемого обхода всего сервера.
type Browser interface {
	Browse(context.Context, Definition, string) (Feed, error)
}

// Resolver обеспечивает ограниченное чтение файла, записи ZIP или сетевого ресурса.
type Resolver interface {
	Open(context.Context, Locator) (io.ReadCloser, error)
}
