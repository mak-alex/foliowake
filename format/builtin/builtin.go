// Package builtin является явной точкой композиции стандартных обработчиков книг.
package builtin

import (
	"libreshelf/format"
	"libreshelf/format/audio"
	"libreshelf/format/cbr"
	"libreshelf/format/djvu"
	"libreshelf/format/epub"
	"libreshelf/format/fb2"
	"libreshelf/format/mobi"
	"libreshelf/format/pdf"
	"libreshelf/format/txt"
	"log/slog"
	"os"
	"runtime"
)

// New создаёт независимый реестр встроенных форматов без побочных эффектов init.
func New(options format.Options) *format.Registry {
	registry := format.NewRegistry()
	handlers := []format.Handler{fb2.New(options), epub.New(options), mobi.New(options), mobi.NewAZW3(options), txt.New(options), pdf.New(options), cbr.New(options), cbr.NewCBZ(options), audio.NewMP3(options), audio.NewM4B(options), audio.NewAlbum(options)}
	if dir := os.Getenv("FOLIOWAKE_DJVULIBRE_DIR"); runtime.GOOS != "android" && dir != "" {
		if handler, err := djvu.New(options, dir); err == nil {
			handlers = append(handlers, handler)
		} else {
			slog.Warn("DjVu недоступен", "error", err)
		}
	}
	for _, handler := range handlers {
		if err := registry.Register(handler); err != nil {
			panic("внутреннее противоречие встроенного реестра: " + err.Error())
		}
	}
	return registry
}
