package reader

import (
	"context"
	"errors"
	"libreshelf/book"
	"libreshelf/format"
	"strings"
	"unicode/utf8"
)

const maxPageAnchorBytes = 512 << 10

// PageText извлекает координаты независимо от очереди рендеринга и связывает их с каноническим текстом.
func (m *Manager) PageText(ctx context.Context, id string, page int) (book.PageText, error) {
	return m.pageText(ctx, id, page, "")
}

// EmbeddedPageText извлекает встроенный текст с координатами исходной страницы.
func (m *Manager) EmbeddedPageText(ctx context.Context, id string, page int) (book.PageText, error) {
	return m.pageText(ctx, id, page, "")
}

// PDFPageText добавляет координаты зафиксированной каталогом ревизии OCR.
func (m *Manager) PDFPageText(ctx context.Context, id string, page int, revision string) (book.PageText, error) {
	return m.pageText(ctx, id, page, revision)
}

func (m *Manager) pageText(ctx context.Context, id string, page int, revision string) (book.PageText, error) {
	select {
	case m.pageTextSlot <- struct{}{}:
		defer func() { <-m.pageTextSlot }()
	case <-ctx.Done():
		return book.PageText{}, ctx.Err()
	}
	session, prepared, err := m.sessionFile(ctx, id)
	if err != nil {
		return book.PageText{}, err
	}
	defer prepared.Close()
	extractor, ok := session.Handler.(format.PageTextExtractor)
	if !ok {
		return book.PageText{}, errors.New("формат не поддерживает координатный текст")
	}
	if page < 1 || page > session.Document.Pages {
		return book.PageText{}, errors.New("страница отсутствует")
	}
	layer, err := extractor.ExtractPageText(ctx, prepared.Path, page)
	if ctx.Err() != nil {
		return book.PageText{}, ctx.Err()
	}
	if revision != "" && session.Document.Format == "pdf" && len(layer.Words) == 0 {
		recognized, found, loadErr := m.publishedOCRPage(ctx, session.Document, page, revision)
		if loadErr != nil {
			return book.PageText{}, loadErr
		}
		if found && len(recognized.Words) > 0 {
			return recognized, nil
		}
	}
	layer.Page, layer.Chapter = page, page-1
	if err != nil {
		layer.Words = []book.PageTextWord{}
		layer.Reason = "Текстовый слой страницы недоступен."
	} else if len(layer.Words) == 0 {
		layer.Reason = "На странице нет извлекаемого текста."
	} else if len(layer.Blocks) == 0 && layer.Chapter < len(session.Document.Chapters) {
		layer.Blocks = anchorPageWords(layer.Words, session.Document.Chapters[layer.Chapter].Blocks)
	}
	return layer, ctx.Err()
}

type pageAnchor struct {
	text   string
	block  int
	offset int
}

func anchorPageWords(words []book.PageTextWord, blocks []book.Block) []string {
	texts := make([]string, len(blocks))
	bytes := 0
	for i, block := range blocks {
		bytes += len(block.Text)
		if bytes > maxPageAnchorBytes {
			return nil
		}
		texts[i] = block.Text
	}
	anchors := make([]pageAnchor, 0, len(words))
	for i, text := range texts {
		rest, offset := text, 0
		for token := range strings.FieldsSeq(text) {
			start := strings.Index(rest, token)
			offset += utf8.RuneCountInString(rest[:start])
			anchors = append(anchors, pageAnchor{text: token, block: i, offset: offset})
			offset += utf8.RuneCountInString(token)
			rest = rest[start+len(token):]
		}
	}
	if sameWordOrder(words, anchors) {
		for i, anchor := range anchors {
			words[i].Block, words[i].Offset = &anchor.block, &anchor.offset
		}
		return texts
	}
	// Пространственный и канонический порядок могут различаться у страниц с колонками.
	unique := make(map[string]int, len(anchors))
	for i, anchor := range anchors {
		if _, repeated := unique[anchor.text]; repeated {
			unique[anchor.text] = 0
		} else {
			unique[anchor.text] = i + 1
		}
	}
	counts := make(map[string]int, len(words))
	for _, word := range words {
		counts[word.Text]++
	}
	anchored := false
	for i, word := range words {
		if match := unique[word.Text]; match > 0 && counts[word.Text] == 1 {
			anchor := anchors[match-1]
			words[i].Block, words[i].Offset = &anchor.block, &anchor.offset
			anchored = true
		}
	}
	if anchored {
		return texts
	}
	return nil
}

func sameWordOrder(words []book.PageTextWord, anchors []pageAnchor) bool {
	if len(words) != len(anchors) {
		return false
	}
	for i, word := range words {
		if word.Text != anchors[i].text {
			return false
		}
	}
	return true
}
