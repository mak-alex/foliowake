// Package book задаёт независимую модель электронной публикации и положения чтения.
package book

import (
	"math"
	"strconv"
	"strings"
)

// Metadata содержит библиографические сведения, полученные из публикации или каталога.
type Metadata struct {
	Title        string   `json:"title"`
	Authors      []string `json:"authors"`
	Language     string   `json:"language"`
	Genres       []string `json:"genres"`
	Series       string   `json:"series,omitempty"`
	SeriesVolume string   `json:"series_volume,omitempty"`
	SeriesIndex  float64  `json:"series_index,omitempty"`
	SeriesNumber string   `json:"series_number,omitempty"`
	Description  string   `json:"description,omitempty"`
	Publisher    string   `json:"publisher,omitempty"`
	Year         string   `json:"year,omitempty"`
	ISBN         string   `json:"isbn,omitempty"`
	CoverID      string   `json:"cover_id,omitempty"`
	Narrator     string   `json:"narrator,omitempty"`
	DurationMS   int64    `json:"duration_ms,omitempty"`
}

// NormalizeSeriesVolume различает неизвестный том и допустимый том 0.
func NormalizeSeriesVolume(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", true
	}
	number, err := strconv.ParseInt(value, 10, 32)
	if err != nil || number < 0 {
		return "", false
	}
	return strconv.FormatInt(number, 10), true
}

// ComicIssueIndex возвращает числовой номер для прежних порядков чтения.
func ComicIssueIndex(number string) float64 {
	if index, err := strconv.ParseFloat(strings.TrimSpace(number), 64); err == nil && index > 0 && !math.IsInf(index, 0) {
		return index
	}
	return 0
}

// Capabilities описывает возможности конкретного обработчика без привязки к интерфейсу.
type Capabilities struct {
	Metadata      bool `json:"metadata"`
	Text          bool `json:"text"`
	TOC           bool `json:"toc"`
	Images        bool `json:"images"`
	FixedLayout   bool `json:"fixed_layout"`
	PageRendering bool `json:"page_rendering"`
}

// Resource хранит локальный ресурс публикации; байты передаются отдельным транспортом.
type Resource struct {
	ID   string `json:"id"`
	MIME string `json:"mime"`
	Data []byte `json:"-"`
}

// Block представляет текстовый блок, пригодный для терминального и графического чтения.
type Block struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// Chapter содержит безопасную разметку и эквивалентное текстовое представление раздела.
type Chapter struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	HTML      string     `json:"html"`
	Blocks    []Block    `json:"blocks"`
	FixedPage *FixedPage `json:"fixed_page,omitempty"`
}

// FixedPage описывает объявленный автором размер страницы и её место в режиме разворотов.
type FixedPage struct {
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	Direction     string `json:"direction,omitempty"`
	Spread        string `json:"spread,omitempty"`
	Placement     string `json:"placement,omitempty"`
	SpreadPartner int    `json:"spread_partner,omitempty"` // Номер соседней страницы, начиная с 1.
	Auxiliary     bool   `json:"auxiliary,omitempty"`
	InlineLayout  bool   `json:"inline_layout,omitempty"`
	BodyStyle     string `json:"body_style,omitempty"`
}

// TOCEntry связывает заголовок оглавления с устойчивой позицией документа.
type TOCEntry struct {
	Title   string `json:"title"`
	Chapter int    `json:"chapter"`
	Anchor  string `json:"anchor,omitempty"`
	Level   int    `json:"level"`
	Group   bool   `json:"group,omitempty"`
}

// AudioTrack указывает байтовый диапазон дорожки в неизменяемом файле издания.
type AudioTrack struct {
	MIME       string `json:"mime"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Offset     int64  `json:"-"`
	Size       int64  `json:"-"`
}

// AudioChapter задаёт позицию начала главы внутри дорожки.
type AudioChapter struct {
	Title   string `json:"title"`
	Track   int    `json:"track"`
	StartMS int64  `json:"start_ms"`
}

type AudioBook struct {
	Tracks   []AudioTrack   `json:"tracks"`
	Chapters []AudioChapter `json:"chapters"`
}

// Document является результатом открытия публикации; ресурсы доступны по идентификаторам.
type Document struct {
	Metadata         Metadata            `json:"metadata"`
	Format           string              `json:"format"`
	ContentID        string              `json:"content_id"`
	Capabilities     Capabilities        `json:"capabilities"`
	Chapters         []Chapter           `json:"chapters"`
	TOC              []TOCEntry          `json:"toc"`
	Resources        map[string]Resource `json:"-"`
	Pages            int                 `json:"pages,omitempty"`
	Warnings         []string            `json:"warnings,omitempty"`
	ResolvedEncoding string              `json:"resolved_encoding,omitempty"`
	EncodingVariant  string              `json:"-"`
	DecodedSample    string              `json:"-"`
	SampleLimited    bool                `json:"-"`
	TextError        error               `json:"-"`
	Audio            *AudioBook          `json:"audio,omitempty"`
}

// PageRegion задаёт доли видимой области физической страницы PDF от левого верхнего угла.
// Поворот в интерфейсе не влияет на сохранённые координаты.
type PageRegion struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Position задаёт место чтения независимо от размеров окна и установленного шрифта.
type Position struct {
	ContentID string     `json:"content_id,omitempty"`
	Chapter   int        `json:"chapter"`
	Block     int        `json:"block"`
	Offset    int        `json:"offset"`
	Page      int        `json:"page"`
	Fraction  float64    `json:"fraction"`
	Quote     string     `json:"quote,omitempty"`
	Region    PageRegion `json:"region,omitzero"`
	Ink       string     `json:"ink,omitempty"`
}

func (p Position) HasPageRegion() bool { return p.Region != (PageRegion{}) }

func (p Position) HasPDFGeometry() bool { return p.HasPageRegion() || p.Ink != "" }

// ValidPDFGeometry проверяет координаты пометки на физической странице этой версии PDF.
func (p Position) ValidPDFGeometry() bool {
	if !p.HasPDFGeometry() {
		return true
	}
	if p.ContentID == "" || p.Page <= 0 || p.Chapter != p.Page-1 || p.Block != 0 || p.Offset != 0 || p.Quote != "" {
		return false
	}
	if p.HasPageRegion() {
		return p.Ink == "" && p.Region.Valid()
	}
	// Точки SVG хранятся целыми долями страницы 0–10000, чтобы Position оставалась сравнимой.
	if len(p.Ink) > 512*12 {
		return false
	}
	count := 0
	for point := range strings.SplitSeq(p.Ink, " ") {
		x, y, ok := strings.Cut(point, ",")
		a, ax := strconv.ParseUint(x, 10, 14)
		b, by := strconv.ParseUint(y, 10, 14)
		if !ok || ax != nil || by != nil || a > 10000 || b > 10000 {
			return false
		}
		count++
	}
	return count >= 2 && count <= 512
}

func (r PageRegion) Valid() bool {
	return r.X >= 0 && r.Y >= 0 && r.Width > 0 && r.Height > 0 && r.X+r.Width <= 1 && r.Y+r.Height <= 1
}
