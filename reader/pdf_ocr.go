package reader

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/pdf"
	"libreshelf/source"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	ocrSchema          = "page-tsv-1"
	ocrDPI             = 200
	maxOCRPages        = 600
	maxOCRDocumentText = 8 << 20
	maxOCRPageData     = 4 << 20
	ocrJobTimeout      = 30 * time.Minute
)

type PDFOCRDraft struct {
	*book.Document
	Revision string
}

// PDFOCRLanguages проверяет установленные локальные модели, не обрабатывая книгу.
func (m *Manager) PDFOCRLanguages(ctx context.Context) ([]string, error) {
	if m.options.PDFOCRDir == "" {
		return nil, errors.New("OCR не настроено для этого профиля")
	}
	return pdf.OCRLanguages(ctx)
}

// RecognizePDF сохраняет подготовленные страницы, оставляя публикацию вызывающему коду.
func (m *Manager) RecognizePDF(ctx context.Context, loc source.Locator, expectedContentID, language string, report func(processed, total int) error) (*PDFOCRDraft, error) {
	if m.options.PDFOCRDir == "" {
		return nil, errors.New("OCR не настроено для этого профиля")
	}
	if language != "ru" && language != "en" && language != "ru+en" {
		return nil, errors.New("выберите ru, en или ru+en для OCR")
	}
	if loc.URL != "" {
		return nil, errors.New("сохраните PDF на устройстве или сервере перед OCR")
	}
	select {
	case m.ocrSlot <- struct{}{}:
		defer func() { <-m.ocrSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, ocrJobTimeout)
	defer cancel()

	handler, err := m.registry.ForFormat("pdf")
	if err != nil {
		return nil, err
	}
	renderer, canRender := handler.(format.PageRenderer)
	extractor, canExtract := handler.(format.PageTextExtractor)
	if !canRender || !canExtract {
		return nil, errors.New("PDF-движок не поддерживает рендеринг и слой физической страницы")
	}
	prepared, err := m.AcquirePreservingSessions(ctx, loc, "pdf")
	if err != nil {
		return nil, err
	}
	defer prepared.Close()
	doc, err := handler.Open(ctx, prepared.Path)
	if err != nil {
		return nil, err
	}
	clearCacheTitle(doc, prepared.Path)
	if expectedContentID != "" && doc.ContentID != expectedContentID {
		return nil, errors.New("PDF изменился; откройте текущую версию перед OCR")
	}
	if doc.TextError != nil {
		return nil, fmt.Errorf("не удалось определить страницы без встроенного текста: %w", doc.TextError)
	}
	if doc.Pages < 1 || len(doc.Chapters) != doc.Pages || doc.Pages > maxOCRPages {
		return nil, fmt.Errorf("%w: OCR поддерживает до %d физических страниц PDF", format.ErrLimit, maxOCRPages)
	}
	root := m.ocrPath(doc.ContentID)
	if root == "" {
		return nil, errors.New("у PDF отсутствует проверяемый идентификатор содержимого")
	}
	languages, err := m.PDFOCRLanguages(ctx)
	if err != nil {
		return nil, err
	}
	for code := range strings.SplitSeq(language, "+") {
		if !slices.Contains(languages, code) {
			return nil, fmt.Errorf("в Tesseract не установлена модель %s", code)
		}
	}
	version, err := pdf.OCRVersion(ctx)
	if err != nil {
		return nil, err
	}
	revision := fmt.Sprintf("%x", sha256.Sum256([]byte(ocrSchema+"\x00"+language+"\x00"+version)))
	folder := filepath.Join(root, revision)
	if report != nil {
		if err := report(0, doc.Pages); err != nil {
			return nil, err
		}
	}
	remaining := maxOCRDocumentText
	for page := 1; page <= doc.Pages; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !hasChapterText(doc.Chapters[page-1]) {
			path := ocrPagePath(folder, page)
			layer, found, err := readOCRPage(ctx, path, page)
			if err != nil {
				return nil, err
			}
			if !found {
				layer, err = m.recognizePDFPage(ctx, extractor, renderer, prepared.Path, page, language)
				if err != nil {
					return nil, fmt.Errorf("OCR, страница %d: %w", page, err)
				}
			}
			if remaining -= ocrTextSize(layer); remaining < 0 {
				return nil, fmt.Errorf("%w: OCR превышает 8 МиБ текста", format.ErrLimit)
			}
			if !found {
				if err := writeOCRData(ctx, path, layer); err != nil {
					return nil, err
				}
			}
		}
		if report != nil {
			if err := report(page, doc.Pages); err != nil {
				return nil, err
			}
		}
	}
	mixed, err := documentWithOCR(ctx, doc, folder)
	if err != nil {
		return nil, err
	}
	if mixed == doc {
		return &PDFOCRDraft{Document: doc}, nil
	}
	if err := writeOCRData(ctx, filepath.Join(folder, "complete.json"), doc.Pages); err != nil {
		return nil, err
	}
	return &PDFOCRDraft{Document: mixed, Revision: revision}, nil
}

func (m *Manager) recognizePDFPage(ctx context.Context, extractor format.PageTextExtractor, renderer format.PageRenderer, path string, page int, language string) (book.PageText, error) {
	select {
	case m.pageTextSlot <- struct{}{}:
	case <-ctx.Done():
		return book.PageText{}, ctx.Err()
	}
	embedded, err := extractor.ExtractPageText(ctx, path, page)
	<-m.pageTextSlot
	if err != nil {
		return book.PageText{}, err
	}
	empty := book.PageText{Page: page, Chapter: page - 1, Words: []book.PageTextWord{}}
	if len(embedded.Words) > 0 {
		return empty, nil
	}
	select {
	case m.renderSlots <- struct{}{}:
	case <-ctx.Done():
		return book.PageText{}, ctx.Err()
	}
	raster, mime, err := renderer.RenderPage(ctx, path, page, ocrDPI)
	<-m.renderSlots
	if err != nil {
		return book.PageText{}, err
	}
	if mime != "image/png" || len(raster) > maxPageBytes {
		return book.PageText{}, errors.New("рендерер вернул недопустимое изображение OCR")
	}
	layer, err := pdf.RecognizePage(ctx, language, raster)
	if err != nil || len(layer.Words) == 0 {
		return empty, err
	}
	layer.Page, layer.Chapter = page, page-1
	if embedded.Width > 0 && embedded.Height > 0 {
		x, y := embedded.Width/layer.Width, embedded.Height/layer.Height
		for i := range layer.Words {
			word := &layer.Words[i]
			word.XMin, word.XMax = word.XMin*x, word.XMax*x
			word.YMin, word.YMax = word.YMin*y, word.YMax*y
		}
		layer.Width, layer.Height = embedded.Width, embedded.Height
	}
	return layer, nil
}

func (m *Manager) ocrPath(contentID string) string {
	hash, ok := strings.CutPrefix(contentID, "sha256:")
	if !ok || !ocrHash(hash) || m.options.PDFOCRDir == "" {
		return ""
	}
	return filepath.Join(m.options.PDFOCRDir, hash)
}

func ocrHash(hash string) bool {
	if len(hash) != sha256.Size*2 || hash != strings.ToLower(hash) {
		return false
	}
	_, err := hex.DecodeString(hash)
	return err == nil
}

func (m *Manager) ocrPublication(ctx context.Context, contentID, revision string) (string, int, error) {
	root := m.ocrPath(contentID)
	if root == "" || revision == "" {
		return "", 0, nil
	}
	if !ocrHash(revision) {
		return "", 0, errors.New("некорректная ревизия OCR")
	}
	folder := filepath.Join(root, revision)
	var pages int
	found, err := readOCRData(ctx, filepath.Join(folder, "complete.json"), 1024, &pages)
	if err != nil || !found {
		return "", 0, err
	}
	if pages < 1 || pages > maxOCRPages {
		return "", 0, errors.New("некорректное описание готового OCR")
	}
	return folder, pages, nil
}

// PDFOCRReady проверяет наличие опубликованного OCR для точного хеша PDF.
func (m *Manager) PDFOCRReady(ctx context.Context, contentID, revision string) (bool, error) {
	folder, _, err := m.ocrPublication(ctx, contentID, revision)
	return folder != "", err
}

func (m *Manager) publishedOCRPage(ctx context.Context, doc *book.Document, page int, revision string) (book.PageText, bool, error) {
	folder, pages, err := m.ocrPublication(ctx, doc.ContentID, revision)
	if err != nil || folder == "" || pages != doc.Pages {
		return book.PageText{}, false, err
	}
	return readOCRPage(ctx, ocrPagePath(folder, page), page)
}

// DocumentWithPDFOCR добавляет опубликованные страницы, сохраняя исходный документ и ContentID.
func (m *Manager) DocumentWithPDFOCR(ctx context.Context, doc *book.Document, revision string) (*book.Document, error) {
	if doc.Format != "pdf" || len(doc.Chapters) != doc.Pages {
		return doc, nil
	}
	folder, pages, err := m.ocrPublication(ctx, doc.ContentID, revision)
	if err != nil || folder == "" || pages != doc.Pages {
		return doc, err
	}
	return documentWithOCR(ctx, doc, folder)
}

func documentWithOCR(ctx context.Context, doc *book.Document, folder string) (*book.Document, error) {
	result := doc
	remaining := maxOCRDocumentText
	for index, chapter := range doc.Chapters {
		if hasChapterText(chapter) {
			continue
		}
		layer, found, err := readOCRPage(ctx, ocrPagePath(folder, index+1), index+1)
		if err != nil {
			return doc, err
		}
		if !found || len(layer.Words) == 0 {
			continue
		}
		if remaining -= ocrTextSize(layer); remaining < 0 {
			return doc, fmt.Errorf("%w: OCR превышает 8 МиБ текста", format.ErrLimit)
		}
		if result == doc {
			mixed := *doc
			mixed.Chapters = slices.Clone(doc.Chapters)
			mixed.Capabilities.Text = true
			result = &mixed
		}
		chapter.Blocks = make([]book.Block, len(layer.Blocks))
		var body strings.Builder
		for i, line := range layer.Blocks {
			id := fmt.Sprintf("%s-ocr-%d", chapter.ID, i)
			chapter.Blocks[i] = book.Block{ID: id, Kind: "text", Text: line}
			fmt.Fprintf(&body, "<p id=\"%s\">%s</p>", html.EscapeString(id), html.EscapeString(line))
		}
		chapter.HTML = body.String()
		result.Chapters[index] = chapter
	}
	return result, ctx.Err()
}

func hasChapterText(chapter book.Chapter) bool {
	return slices.ContainsFunc(chapter.Blocks, func(block book.Block) bool {
		return strings.TrimSpace(block.Text) != ""
	})
}

func ocrTextSize(layer book.PageText) int {
	size := len(layer.Blocks)
	for _, block := range layer.Blocks {
		size += len(block)
	}
	return size
}

func ocrPagePath(folder string, page int) string {
	return filepath.Join(folder, fmt.Sprintf("%d.json", page))
}

func readOCRPage(ctx context.Context, path string, page int) (book.PageText, bool, error) {
	var layer book.PageText
	found, err := readOCRData(ctx, path, maxOCRPageData, &layer)
	if err == nil && found && (layer.Page != page || layer.Chapter != page-1) {
		return book.PageText{}, false, errors.New("сохранённый OCR принадлежит другой странице")
	}
	return layer, found, err
}

func readOCRData(ctx context.Context, path string, limit int64, target any) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(contextReader{ctx, file}, limit+1))
	if err != nil {
		return false, err
	}
	if int64(len(data)) > limit {
		return false, format.ErrLimit
	}
	return true, json.Unmarshal(data, target)
}

func writeOCRData(ctx context.Context, path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) > maxOCRPageData {
		return format.ErrLimit
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".ocr-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
