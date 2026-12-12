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
	ID     string  `json:"id"`
	Title  string  `json:"title"`
	HTML   string  `json:"html"`
	Blocks []Block `json:"blocks"`
}

// TOCEntry связывает заголовок оглавления с устойчивой позицией документа.
type TOCEntry struct {
	Title   string `json:"title"`
	Chapter int    `json:"chapter"`
	Anchor  string `json:"anchor,omitempty"`
	Level   int    `json:"level"`
	Group   bool   `json:"group,omitempty"`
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
}

// Position задаёт место чтения независимо от размеров окна и установленного шрифта.
type Position struct {
	ContentID string  `json:"content_id,omitempty"`
	Chapter   int     `json:"chapter"`
	Block     int     `json:"block"`
	Offset    int     `json:"offset"`
	Page      int     `json:"page"`
	Fraction  float64 `json:"fraction"`
	Quote     string  `json:"quote,omitempty"`
}
