package pdf

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"libreshelf/book"
	"libreshelf/format"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	maxPageTextBytes = 4 << 20
	maxPageWords     = 12000
)

var pageRotation = regexp.MustCompile(`(?m)^Page(?:\s+\d+)?\s+rot:\s*(0|90|180|270)\s*$`)

// ExtractPageText использует ту же область физической страницы, что и вывод pdftoppm.
func (h *Handler) ExtractPageText(ctx context.Context, name string, page int) (book.PageText, error) {
	if page < 1 {
		return book.PageText{}, errors.New("номер страницы PDF должен быть положительным")
	}
	absolute, err := filepath.Abs(name)
	if err != nil {
		return book.PageText{}, err
	}
	number := strconv.Itoa(page)
	raw, err := h.run(ctx, h.options.PDFTextCommand, []string{"-f", number, "-l", number, "-enc", "UTF-8", "-bbox", "-cropbox", absolute, "-"}, min(h.options.MaxResourceBytes, maxPageTextBytes))
	if err != nil {
		return book.PageText{}, err
	}
	info, err := h.run(ctx, h.options.PDFInfoCommand, []string{"-f", number, "-l", number, absolute}, 1<<20)
	if err != nil {
		return book.PageText{}, err
	}
	rotation := pageRotation.FindSubmatch(info)
	if len(rotation) != 2 {
		return book.PageText{}, fmt.Errorf("%w: не определён поворот PDF-страницы", format.ErrMalformed)
	}
	// Poppler поворачивает координаты слов, сохраняя исходный порядок размеров в XML.
	turned := string(rotation[1]) == "90" || string(rotation[1]) == "270"
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	for {
		if err := ctx.Err(); err != nil {
			return book.PageText{}, err
		}
		token, err := decoder.Token()
		if err != nil {
			return book.PageText{}, fmt.Errorf("%w: координаты текста PDF: %v", format.ErrMalformed, err)
		}
		if start, ok := token.(xml.StartElement); ok && start.Name.Local == "page" {
			return decodePageText(ctx, decoder, start, turned)
		}
	}
}

func decodePageText(ctx context.Context, decoder *xml.Decoder, start xml.StartElement, turned bool) (book.PageText, error) {
	var raw struct {
		Width  float64 `xml:"width,attr"`
		Height float64 `xml:"height,attr"`
		Words  []struct {
			Text string  `xml:",chardata"`
			XMin float64 `xml:"xMin,attr"`
			YMin float64 `xml:"yMin,attr"`
			XMax float64 `xml:"xMax,attr"`
			YMax float64 `xml:"yMax,attr"`
		} `xml:"word"`
	}
	if err := decoder.DecodeElement(&raw, &start); err != nil {
		return book.PageText{}, fmt.Errorf("%w: координаты текста PDF: %v", format.ErrMalformed, err)
	}
	if turned {
		raw.Width, raw.Height = raw.Height, raw.Width
	}
	if !finite(raw.Width) || !finite(raw.Height) || raw.Width <= 0 || raw.Height <= 0 {
		return book.PageText{}, fmt.Errorf("%w: размеры текстового слоя PDF", format.ErrMalformed)
	}
	if len(raw.Words) > maxPageWords {
		return book.PageText{}, fmt.Errorf("%w: число слов на странице PDF", format.ErrLimit)
	}
	layer := book.PageText{Width: raw.Width, Height: raw.Height, Words: make([]book.PageTextWord, 0, len(raw.Words))}
	for _, word := range raw.Words {
		if err := ctx.Err(); err != nil {
			return book.PageText{}, err
		}
		text := strings.TrimSpace(word.Text)
		if text == "" || !finite(word.XMin) || !finite(word.YMin) || !finite(word.XMax) || !finite(word.YMax) {
			continue
		}
		xMin, yMin := max(0, word.XMin), max(0, word.YMin)
		xMax, yMax := min(raw.Width, word.XMax), min(raw.Height, word.YMax)
		if xMin < xMax && yMin < yMax {
			layer.Words = append(layer.Words, book.PageTextWord{Text: text, XMin: xMin, YMin: yMin, XMax: xMax, YMax: yMax})
		}
	}
	return layer, nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
