// Package mobi разбирает локальные книги Mobipocket и передаёт разметку общему фильтру HTML.
package mobi

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/text/encoding/charmap"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/internal/content"
)

type Handler struct{ options format.Options }

func New(options format.Options) *Handler { return &Handler{options.WithDefaults()} }
func (*Handler) ID() string               { return "mobi" }
func (*Handler) Extensions() []string     { return []string{".mobi", ".azw", ".prc"} }
func (*Handler) Capabilities() book.Capabilities {
	return book.Capabilities{Metadata: true, Text: true, TOC: true, Images: true}
}

type publication struct {
	input                   io.ReaderAt
	offsets                 []int64
	recordCount, textLength int
	compression, encoding   uint32
	trailing                uint16
	firstImage, huffStart   uint32
	huffCount               uint32
	cover                   int64
	metadata                book.Metadata
}

var invalid = fmt.Errorf("%w: структура MOBI", format.ErrMalformed)

func load(ctx context.Context, input io.ReaderAt, size int64, options format.Options, title string) (*publication, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var header [78]byte
	if _, err := input.ReadAt(header[:], 0); err != nil || string(header[60:68]) != "BOOKMOBI" {
		return nil, invalid
	}
	count := int(binary.BigEndian.Uint16(header[76:]))
	if count > options.MaxArchiveEntries {
		return nil, fmt.Errorf("%w: записи MOBI", format.ErrLimit)
	}
	if count < 2 || size < int64(78+count*8) {
		return nil, invalid
	}
	entries := make([]byte, count*8)
	if _, err := input.ReadAt(entries, 78); err != nil {
		return nil, err
	}
	p := &publication{input: input, offsets: make([]int64, count+1), cover: -1, firstImage: ^uint32(0), metadata: book.Metadata{Title: title}}
	previous := int64(78 + count*8 - 1)
	for i := range count {
		offset := int64(binary.BigEndian.Uint32(entries[i*8:]))
		if offset <= previous || offset >= size {
			return nil, invalid
		}
		p.offsets[i], previous = offset, offset
	}
	p.offsets[count] = size
	main, err := p.record(ctx, 0, 1<<20)
	if err != nil {
		return nil, err
	}
	if len(main) < 40 || string(main[16:20]) != "MOBI" {
		return nil, invalid
	}
	end := 16 + int(binary.BigEndian.Uint32(main[20:]))
	if end < 40 || end > len(main) {
		return nil, invalid
	}
	if binary.BigEndian.Uint16(main[12:]) != 0 {
		return nil, fmt.Errorf("%w: MOBI с DRM", format.ErrUnsupported)
	}
	version := binary.BigEndian.Uint32(main[36:])
	if version >= 8 {
		return nil, fmt.Errorf("%w: Kindle KF8", format.ErrUnsupported)
	}
	p.recordCount = int(binary.BigEndian.Uint16(main[8:]))
	p.textLength = int(binary.BigEndian.Uint32(main[4:]))
	if p.recordCount < 1 || p.recordCount >= count || p.textLength == 0 {
		return nil, invalid
	}
	if int64(p.textLength) > options.MaxFileBytes {
		return nil, fmt.Errorf("%w: распакованный текст MOBI", format.ErrLimit)
	}
	p.compression = uint32(binary.BigEndian.Uint16(main[0:]))
	if p.compression != 1 && p.compression != 2 && p.compression != huffCompression {
		return nil, fmt.Errorf("%w: сжатие MOBI %d", format.ErrUnsupported, p.compression)
	}
	p.encoding = binary.BigEndian.Uint32(main[28:])
	if p.encoding != 65001 && p.encoding != 1252 && p.encoding != 1251 {
		return nil, fmt.Errorf("%w: кодировка MOBI %d", format.ErrUnsupported, p.encoding)
	}
	if end >= 92 {
		offset, length := int64(binary.BigEndian.Uint32(main[84:])), int64(binary.BigEndian.Uint32(main[88:]))
		if length > 0 && offset >= int64(end) && offset+length <= int64(len(main)) {
			p.metadata.Title = p.field(main[offset : offset+length])
		}
	}
	if end >= 96 {
		p.metadata.Language = map[uint32]string{4: "zh", 7: "de", 9: "en", 10: "es", 12: "fr", 16: "it", 17: "ja", 19: "nl", 21: "pl", 22: "pt", 25: "ru", 34: "uk"}[binary.BigEndian.Uint32(main[92:])&0x3ff]
	}
	if end >= 112 {
		p.firstImage = binary.BigEndian.Uint32(main[108:])
	}
	if end >= 120 {
		p.huffStart, p.huffCount = binary.BigEndian.Uint32(main[112:]), binary.BigEndian.Uint32(main[116:])
	}
	if end >= 244 && version >= 5 {
		p.trailing = binary.BigEndian.Uint16(main[242:])
	}
	if end >= 132 && binary.BigEndian.Uint32(main[128:])&0x40 != 0 {
		if err := p.readEXTH(ctx, main[end:]); err != nil {
			return nil, err
		}
	}
	if p.metadata.Title == "" {
		p.metadata.Title = title
	}
	return p, ctx.Err()
}

func (p *publication) record(ctx context.Context, index int, limit int64) ([]byte, error) {
	if index < 0 || index >= len(p.offsets)-1 {
		return nil, invalid
	}
	start, end := p.offsets[index], p.offsets[index+1]
	if end-start > limit {
		return nil, fmt.Errorf("%w: запись MOBI", format.ErrLimit)
	}
	return content.ReadAll(ctx, io.NewSectionReader(p.input, start, end-start), limit)
}

func (p *publication) decoded(data []byte) string {
	switch p.encoding {
	case 1251:
		data, _ = charmap.Windows1251.NewDecoder().Bytes(data)
	case 1252:
		data, _ = charmap.Windows1252.NewDecoder().Bytes(data)
	}
	return strings.ToValidUTF8(string(data), "�")
}

func (p *publication) field(data []byte) string {
	return strings.TrimSpace(p.decoded(bytes.Trim(data, "\x00")))
}

func (p *publication) readEXTH(ctx context.Context, data []byte) error {
	if len(data) < 12 || string(data[:4]) != "EXTH" {
		return invalid
	}
	end, count := int(binary.BigEndian.Uint32(data[4:])), int(binary.BigEndian.Uint32(data[8:]))
	if end < 12 || end > len(data) || count > (end-12)/8 {
		return invalid
	}
	data = data[12:end]
	for range count {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(data) < 8 {
			return invalid
		}
		id, length := binary.BigEndian.Uint32(data), int(binary.BigEndian.Uint32(data[4:]))
		if length < 8 || length > len(data) {
			return invalid
		}
		value := data[8:length]
		data = data[length:]
		switch id {
		case 100:
			if name := p.field(value); name != "" {
				p.metadata.Authors = append(p.metadata.Authors, name)
			}
		case 101:
			p.metadata.Publisher = p.field(value)
		case 103:
			_, blocks, err := content.HTML(ctx, p.field(value), content.HTMLPolicy{})
			if err == nil {
				parts := make([]string, 0, len(blocks))
				for _, block := range blocks {
					parts = append(parts, block.Text)
				}
				p.metadata.Description = strings.Join(parts, "\n")
			}
		case 104:
			p.metadata.ISBN = p.field(value)
		case 105:
			if genre := p.field(value); genre != "" {
				p.metadata.Genres = append(p.metadata.Genres, genre)
			}
		case 106:
			date := p.field(value)
			if len(date) >= 4 {
				if _, err := strconv.Atoi(date[:4]); err == nil {
					p.metadata.Year = date[:4]
				}
			}
		case 201:
			if len(value) == 4 {
				p.cover = int64(binary.BigEndian.Uint32(value))
			}
		case 503:
			if title := p.field(value); title != "" {
				p.metadata.Title = title
			}
		case 524:
			if lang := p.field(value); lang != "" {
				p.metadata.Language = lang
			}
		}
	}
	return nil
}

func (h *Handler) Inspect(ctx context.Context, name string) (book.Metadata, error) {
	metadata, _, err := h.InspectWithCover(ctx, name, 0)
	return metadata, err
}

// InspectWithCover извлекает описание и запись обложки без распаковки текста MOBI.
func (h *Handler) InspectWithCover(ctx context.Context, name string, maxCoverBytes int64) (book.Metadata, book.Resource, error) {
	file, err := content.OpenFile(ctx, name, h.options.MaxFileBytes)
	if err != nil {
		return book.Metadata{}, book.Resource{}, err
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		return book.Metadata{}, book.Resource{}, err
	}
	p, err := load(ctx, file, st.Size(), h.options, content.FileTitle(name))
	if err != nil {
		return book.Metadata{}, book.Resource{}, err
	}
	var cover book.Resource
	if maxCoverBytes > 0 {
		if data, err := p.image(ctx, p.cover, min(h.options.MaxResourceBytes, maxCoverBytes)); err == nil {
			resources := content.NewResourceSet(h.options)
			if id, err := resources.AddImage(data); err == nil {
				p.metadata.CoverID = id
				cover = resources.Values[id]
			}
		}
	}
	return p.metadata, cover, ctx.Err()
}

func (p *publication) image(ctx context.Context, relative, maxBytes int64) ([]byte, error) {
	index := int64(p.firstImage) + relative
	if relative < 0 || index <= int64(p.recordCount) || index >= int64(len(p.offsets)-1) {
		return nil, invalid
	}
	return p.record(ctx, int(index), maxBytes)
}

func (h *Handler) Open(ctx context.Context, name string) (*book.Document, error) {
	raw, err := content.ReadFile(ctx, name, h.options.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	p, err := load(ctx, bytes.NewReader(raw), int64(len(raw)), h.options, content.FileTitle(name))
	if err != nil {
		return nil, err
	}
	body, err := p.text(ctx, h.options.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	resources := content.NewResourceSet(h.options)
	imageIDs := make(map[int64]string)
	imageAt := func(relative int64) string {
		if relative < 0 {
			return ""
		}
		if id, ok := imageIDs[relative]; ok {
			return id
		}
		var id string
		if data, err := p.image(ctx, relative, h.options.MaxResourceBytes); err == nil {
			id, _ = resources.AddImage(data)
		}
		imageIDs[relative] = id
		return id
	}
	p.metadata.CoverID = imageAt(p.cover)
	doc := &book.Document{Metadata: p.metadata, ContentID: content.ContentID(raw), Format: h.ID(), Capabilities: h.Capabilities(), Resources: resources.Values}
	if err := chapters(ctx, doc, body, h.options.MaxChapters, imageAt); err != nil {
		return nil, err
	}
	return doc, ctx.Err()
}

func chapters(ctx context.Context, doc *book.Document, source string, maxChapters int, imageAt func(int64) string) error {
	var section strings.Builder
	hasContent := false
	flush := func() error {
		if !hasContent {
			section.Reset()
			return nil
		}
		if len(doc.Chapters) >= maxChapters {
			return fmt.Errorf("%w: разделы MOBI", format.ErrLimit)
		}
		n := len(doc.Chapters)
		id := fmt.Sprintf("c%d", n)
		safe, blocks, err := content.HTML(ctx, section.String(), content.HTMLPolicy{
			Prefix: id,
			Image: func(src string) string {
				value, ok := strings.CutPrefix(src, "mobi-image:")
				if index, err := strconv.ParseInt(value, 10, 32); ok && err == nil {
					if id := imageAt(index - 1); id != "" {
						return "bookres://" + id
					}
				}
				return ""
			},
		})
		if err != nil {
			return err
		}
		section.Reset()
		hasContent = false
		if len(blocks) == 0 {
			return nil
		}
		title := doc.Metadata.Title
		if blocks[0].Kind == "heading" {
			title = blocks[0].Text
		} else if n > 0 {
			title = fmt.Sprintf("Часть %d", n+1)
		}
		doc.Chapters = append(doc.Chapters, book.Chapter{ID: id, Title: title, HTML: safe, Blocks: blocks})
		doc.TOC = append(doc.TOC, book.TOCEntry{Title: title, Chapter: n, Level: 1})
		return nil
	}
	tokens := html.NewTokenizer(content.Reader{Context: ctx, Source: strings.NewReader(source)})
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			if !errors.Is(tokens.Err(), io.EOF) {
				return tokens.Err()
			}
			if err := flush(); err != nil {
				return err
			}
			if len(doc.Chapters) == 0 {
				return fmt.Errorf("%w: в MOBI нет читаемого текста", format.ErrMalformed)
			}
			return ctx.Err()
		case html.TextToken:
			hasContent = hasContent || strings.TrimSpace(string(tokens.Raw())) != ""
		case html.StartTagToken, html.SelfClosingTagToken:
			tag, more := tokens.TagName()
			switch string(tag) {
			case "mbp:pagebreak", "pagebreak":
				if err := flush(); err != nil {
					return err
				}
				continue
			case "h1", "h2":
				if hasContent && section.Len() > 256 {
					if err := flush(); err != nil {
						return err
					}
				}
			case "img":
				token := html.Token{Type: html.SelfClosingTagToken, Data: "img"}
				for more {
					key, value, next := tokens.TagAttr()
					more = next
					switch string(key) {
					case "recindex":
						token.Attr = append(token.Attr, html.Attribute{Key: "src", Val: "mobi-image:" + string(value)})
					case "alt", "title", "id":
						token.Attr = append(token.Attr, html.Attribute{Key: string(key), Val: string(value)})
					}
				}
				section.WriteString(token.String())
				hasContent = true
				continue
			}
		}
		section.Write(tokens.Raw())
	}
}
