// Package txt читает текстовые документы с явным управлением кодировкой.
package txt

import (
	"bytes"
	"context"
	"fmt"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
	"html"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/internal/content"
	"strings"
	"unicode/utf8"
)

// Handler реализует чтение TXT без изменения исходного файла.
type Handler struct{ options format.Options }

func New(o format.Options) *Handler   { return &Handler{options: o.WithDefaults()} }
func (*Handler) ID() string           { return "txt" }
func (*Handler) Extensions() []string { return []string{".txt", ".text"} }
func (*Handler) Capabilities() book.Capabilities {
	return book.Capabilities{Metadata: true, Text: true}
}

// WithTextEncoding сохраняет пределы стандартного обработчика при смене кодировки.
func (h *Handler) WithTextEncoding(encoding string) (format.Handler, error) {
	if !format.ValidTextEncoding(encoding) {
		return nil, fmt.Errorf("%w: кодировка TXT %q", format.ErrUnsupported, encoding)
	}
	if encoding == "" {
		return h, nil
	}
	options := h.options
	options.TextEncoding = encoding
	return &Handler{options: options}, nil
}
func (h *Handler) Inspect(ctx context.Context, name string) (book.Metadata, error) {
	f, err := content.OpenFile(ctx, name, h.options.MaxFileBytes)
	if err != nil {
		return book.Metadata{}, err
	}
	f.Close()
	return book.Metadata{Title: content.FileTitle(name)}, nil
}
func (h *Handler) Open(ctx context.Context, name string) (*book.Document, error) {
	raw, err := content.ReadFile(ctx, name, h.options.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	text, encoding, guessed, err := decode(raw, h.options.TextEncoding)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if int64(len(text)) > h.options.MaxFileBytes {
		return nil, fmt.Errorf("%w: декодированный текст", format.ErrLimit)
	}
	sample, sampleLimited := decodedSample(text)
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if strings.IndexByte(text, 0) >= 0 {
		return nil, fmt.Errorf("%w: текст содержит нулевые символы; проверьте кодировку", format.ErrMalformed)
	}
	d := &book.Document{Metadata: book.Metadata{Title: content.FileTitle(name)}, Format: h.ID(), ContentID: content.ContentID(raw),
		ResolvedEncoding: encoding, DecodedSample: sample, SampleLimited: sampleLimited, Capabilities: h.Capabilities(), Resources: make(map[string]book.Resource)}
	if defaultEncoding, _ := autoEncoding(raw); encoding != defaultEncoding {
		d.EncodingVariant = encoding
	}
	if guessed {
		d.Warnings = append(d.Warnings, "Кодировка предположительно Windows-1251; доступен явный выбор.")
	}
	if encoding != "utf-8" {
		d.Warnings = append(d.Warnings, "Текст декодирован как "+encoding+"; исходный файл не изменён.")
	}
	const chapterRunes = 60000
	runes := []rune(text)
	if len(runes) == 0 {
		d.Chapters = []book.Chapter{{ID: "c0", Title: d.Metadata.Title}}
		return d, nil
	}
	for start := 0; start < len(runes); {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(d.Chapters) >= h.options.MaxChapters {
			return nil, fmt.Errorf("%w: разделы TXT", format.ErrLimit)
		}
		end := start + chapterRunes
		if end > len(runes) {
			end = len(runes)
		} else {
			for back := end; back > start+chapterRunes/2; back-- {
				if runes[back-1] == '\n' {
					end = back
					break
				}
			}
		}
		part := string(runes[start:end])
		id := fmt.Sprintf("c%d", len(d.Chapters))
		title := d.Metadata.Title
		if len(runes) > chapterRunes {
			title = fmt.Sprintf("Часть %d", len(d.Chapters)+1)
		}
		var markup strings.Builder
		for _, paragraph := range strings.Split(part, "\n\n") {
			paragraph = strings.Trim(paragraph, "\n")
			if paragraph == "" {
				continue
			}
			markup.WriteString("<p>")
			markup.WriteString(strings.ReplaceAll(html.EscapeString(paragraph), "\n", "<br>"))
			markup.WriteString("</p>")
		}
		safe, blocks, err := content.HTML(ctx, markup.String(), content.HTMLPolicy{Prefix: id})
		if err != nil {
			return nil, err
		}
		d.Chapters = append(d.Chapters, book.Chapter{ID: id, Title: title, HTML: safe, Blocks: blocks})
		start = end
	}
	if len(d.Chapters) > 1 {
		d.Warnings = append(d.Warnings, "Части TXT построены программой по объёму текста; авторское оглавление отсутствует.")
	}
	return d, nil
}

func decodedSample(text string) (string, bool) {
	const maxSampleRunes = 1200
	length := 0
	for offset := range text {
		if length == maxSampleRunes {
			return strings.Clone(text[:offset]), true
		}
		length++
	}
	return text, false
}

func autoEncoding(raw []byte) (string, int) {
	switch {
	case bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}):
		return "utf-8", 3
	case bytes.HasPrefix(raw, []byte{0xff, 0xfe}):
		return "utf-16le", 2
	case bytes.HasPrefix(raw, []byte{0xfe, 0xff}):
		return "utf-16be", 2
	case utf8.Valid(raw):
		return "utf-8", 0
	default:
		return "windows-1251", 0
	}
}

func decode(raw []byte, choice string) (string, string, bool, error) {
	enc := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(choice), "_", "-"))
	guessed := false
	if enc == "" || enc == "auto" {
		var bom int
		enc, bom = autoEncoding(raw)
		raw = raw[bom:]
		guessed = enc == "windows-1251"
	}
	var decoder transform.Transformer
	switch enc {
	case "utf8", "utf-8":
		raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
		if !utf8.Valid(raw) {
			return "", "", false, fmt.Errorf("%w: некорректный UTF-8", format.ErrMalformed)
		}
		return string(raw), "utf-8", false, nil
	case "utf16", "utf-16":
		if !bytes.HasPrefix(raw, []byte{0xff, 0xfe}) && !bytes.HasPrefix(raw, []byte{0xfe, 0xff}) {
			return "", "", false, fmt.Errorf("%w: UTF-16 без BOM требует выбора порядка байтов", format.ErrMalformed)
		}
		if len(raw)%2 != 0 {
			return "", "", false, fmt.Errorf("%w: нечётная длина UTF-16", format.ErrMalformed)
		}
		decoder = unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder()
		enc, _ = autoEncoding(raw)
	case "utf16le", "utf-16le":
		raw = bytes.TrimPrefix(raw, []byte{0xff, 0xfe})
		if len(raw)%2 != 0 {
			return "", "", false, fmt.Errorf("%w: нечётная длина UTF-16", format.ErrMalformed)
		}
		decoder = unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewDecoder()
		enc = "utf-16le"
	case "utf16be", "utf-16be":
		raw = bytes.TrimPrefix(raw, []byte{0xfe, 0xff})
		if len(raw)%2 != 0 {
			return "", "", false, fmt.Errorf("%w: нечётная длина UTF-16", format.ErrMalformed)
		}
		decoder = unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM).NewDecoder()
		enc = "utf-16be"
	case "cp1251", "windows-1251", "win1251":
		decoder = charmap.Windows1251.NewDecoder()
		enc = "windows-1251"
	default:
		return "", "", false, fmt.Errorf("%w: кодировка TXT %q", format.ErrUnsupported, choice)
	}
	decoded, _, err := transform.Bytes(decoder, raw)
	if err != nil {
		return "", "", false, fmt.Errorf("%w: кодировка: %v", format.ErrMalformed, err)
	}
	return string(decoded), enc, guessed, nil
}
