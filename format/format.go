// Package format определяет расширяемый контракт чтения файлов электронной литературы.
package format

import (
	"context"
	"libreshelf/book"
	"time"
)

// Handler реализует один формат; физический файл подготавливается источником заранее.
type Handler interface {
	ID() string
	Extensions() []string
	Capabilities() book.Capabilities
	Inspect(context.Context, string) (book.Metadata, error)
	Open(context.Context, string) (*book.Document, error)
}

// PageRenderer является дополнительной возможностью обработчика фиксированных страниц.
type PageRenderer interface {
	RenderPage(context.Context, string, int, int) ([]byte, string, error)
}

// PageTextExtractor возвращает координатный текст физической страницы.
type PageTextExtractor interface {
	ExtractPageText(context.Context, string, int) (book.PageText, error)
}

// IsComic распознаёт форматы архивов с графическими страницами.
func IsComic(id string) bool { return id == "cbr" || id == "cbz" }

// IsAudio распознаёт самостоятельные издания аудиокниг.
func IsAudio(id string) bool { return id == "mp3" || id == "m4b" || id == "audiobook" }

// TextEncodingHandler создаёт неизменяемый обработчик с выбранной кодировкой.
type TextEncodingHandler interface {
	WithTextEncoding(string) (Handler, error)
}

// ValidTextEncoding проверяет пользовательский выбор, включая наследование профиля.
func ValidTextEncoding(encoding string) bool {
	switch encoding {
	case "", "auto", "utf-8", "windows-1251", "utf-16le", "utf-16be":
		return true
	default:
		return false
	}
}

// Options ограничивает объём одного документа и определяет внешние адаптеры PDF.
type Options struct {
	MaxFileBytes          int64
	MaxResourceBytes      int64
	PDFTextCommand        string
	PDFInfoCommand        string
	PDFRenderCommand      string
	TextEncoding          string
	MaxTotalResourceBytes int64
	MaxArchiveEntries     int
	MaxChapters           int
	MaxPages              int
	PDFTimeout            time.Duration
}
