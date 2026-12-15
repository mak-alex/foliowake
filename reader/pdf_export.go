package reader

import (
	"context"
	"errors"
	"fmt"
	"libreshelf/book"
	"libreshelf/format/pdf"
	"os"
	"strings"
	"unicode"
)

type PDFAnnotation struct {
	ID, Kind, Title, Text, Color string
	Position                     book.Position
}

// ExportAnnotatedPDF закрепляет версию открытого PDF до готовности отдельной копии.
func (m *Manager) ExportAnnotatedPDF(ctx context.Context, id, revision string, selected []PDFAnnotation) (*PreparedFile, error) {
	select {
	case m.pdfExportSlot <- struct{}{}:
	default:
		return nil, errors.New("дождитесь завершения предыдущего экспорта PDF")
	}
	ready := false
	defer func() {
		if !ready {
			<-m.pdfExportSlot
		}
	}()
	session, file, err := m.sessionFile(ctx, id)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if session.Document.Format != "pdf" {
		return nil, errors.New("экспорт доступен для открытого PDF")
	}

	marks := make([]pdf.ExportAnnotation, 0, len(selected))
	layers := make(map[int]book.PageText)
	pageNotes := make(map[int]int)
	quads := 0
	for index, item := range selected {
		located, err := LocateAnnotation(ctx, session.Document, item.Position)
		if err != nil {
			return nil, err
		}
		p := located.Position
		unresolved := fmt.Errorf("аннотация %d из выбранных не привязана к текущей версии PDF. Откройте её в читалке или снимите выбор", index+1)
		if p.Page < 1 || p.Page > session.Document.Pages {
			return nil, unresolved
		}
		if located.Status == "unresolved" &&
			(revision == "" || p.Quote == "" || p.HasPageRegion() || p.ContentID != session.Document.ContentID ||
				p.Page != p.Chapter+1 || p.Chapter >= len(session.Document.Chapters) || hasChapterText(session.Document.Chapters[p.Chapter])) {
			return nil, unresolved
		}
		mark := pdf.ExportAnnotation{ID: "foliowake-" + item.ID, Page: p.Page, Title: item.Title, Text: item.Text, Color: item.Color}
		switch {
		case p.Ink != "":
			return nil, errors.New("рукописные штрихи доступны в читалке Foliowake")
		case p.HasPageRegion():
			mark.Kind, mark.Areas = "area", []book.PageRegion{p.Region}
		case p.Quote != "" || item.Kind == "highlight":
			layer, ok := layers[p.Page]
			if !ok {
				layer, err = m.PDFPageText(ctx, id, p.Page, revision)
				if err != nil {
					return nil, err
				}
				if len(layers) == 8 {
					clear(layers)
				}
				layers[p.Page] = layer
			}
			mark.Kind, mark.Areas = "highlight", quoteAreas(layer, p)
			if len(mark.Areas) == 0 {
				return nil, fmt.Errorf("не удалось точно выделить текст аннотации %d. Выделите целые слова заново или снимите выбор", index+1)
			}
			if strings.TrimSpace(mark.Text) == "" {
				mark.Text = p.Quote
			}
		default:
			mark.Kind = "note"
			// Страничные заметки размещаются у верхнего края в пределах страницы.
			i := pageNotes[p.Page]
			pageNotes[p.Page]++
			mark.Areas = []book.PageRegion{{X: .87 - float64(i%12)*.07, Y: .02 + float64(i/12)*.06, Width: .05, Height: .05}}
		}
		quads += len(mark.Areas)
		if quads > 4096 {
			return nil, errors.New("слишком много областей для одного экспорта PDF; выберите меньше аннотаций")
		}
		marks = append(marks, mark)
	}
	path, err := pdf.WriteAnnotatedCopy(ctx, file.Path, m.options.CacheDir, marks)
	if err != nil {
		return nil, err
	}
	ready = true
	return &PreparedFile{Path: path, release: func() {
		_ = os.Remove(path)
		<-m.pdfExportSlot
	}}, nil
}

func quoteAreas(layer book.PageText, p book.Position) []book.PageRegion {
	if layer.Width <= 0 || layer.Height <= 0 || p.Block < 0 || p.Block >= len(layer.Blocks) || p.Offset < 0 || p.Quote == "" {
		return nil
	}
	quote, block := []rune(p.Quote), []rune(layer.Blocks[p.Block])
	if p.Offset > len(block) || len(quote) > len(block)-p.Offset || string(block[p.Offset:p.Offset+len(quote)]) != p.Quote {
		return nil
	}
	covered := make([]bool, len(quote))
	var areas []book.PageRegion
	for _, word := range layer.Words {
		if word.Block == nil || word.Offset == nil || *word.Block != p.Block {
			continue
		}
		start := *word.Offset - p.Offset
		end := start + len([]rune(word.Text))
		if end <= 0 || start >= len(quote) {
			continue
		}
		if start < 0 || end > len(quote) || word.XMax > layer.Width || word.YMax > layer.Height {
			return nil
		}
		x, y := word.XMin/layer.Width, word.YMin/layer.Height
		area := book.PageRegion{X: x, Y: y, Width: word.XMax/layer.Width - x, Height: word.YMax/layer.Height - y}
		if !area.Valid() {
			return nil
		}
		for i := start; i < end; i++ {
			covered[i] = true
		}
		areas = append(areas, area)
	}
	for i, r := range quote {
		if !covered[i] && !unicode.IsSpace(r) {
			return nil
		}
	}
	return areas
}
