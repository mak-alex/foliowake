package service

import (
	"context"
	"errors"
	"libreshelf/catalog"
	"libreshelf/reader"
	"strings"
)

const maxPDFExportAnnotations = 128

// ExportPDFAnnotations экспортирует только записи владельца открытой сессии для одной книги.
func (a *App) ExportPDFAnnotations(ctx context.Context, sessionID string, ids []string) (*reader.PreparedFile, string, error) {
	if len(ids) == 0 || len(ids) > maxPDFExportAnnotations {
		return nil, "", errors.New("выберите от 1 до 128 аннотаций PDF")
	}
	session, err := a.Reader.Get(sessionID)
	if err != nil {
		return nil, "", err
	}
	if session.ProfileID != catalog.ProfileID(ctx) || session.BookID == "" {
		return nil, "", errors.New("сессия чтения завершена; откройте книгу повторно")
	}
	if session.Document.Format != "pdf" {
		return nil, "", errors.New("экспорт доступен для открытого PDF")
	}
	seen := make(map[string]bool, len(ids))
	selected := make([]reader.PDFAnnotation, 0, len(ids))
	total := 0
	var withQuote bool
	var title string
	for _, id := range ids {
		if id == "" || len(id) > 128 || seen[id] {
			return nil, "", errors.New("список аннотаций PDF недействителен")
		}
		seen[id] = true
		note, err := a.Catalog.GetAnnotation(ctx, id)
		if err != nil && !catalog.IsNotFound(err) {
			return nil, "", err
		}
		if err != nil || note.BookID != session.BookID || (note.Kind != "note" && note.Kind != "highlight") {
			return nil, "", errors.New("одна из выбранных аннотаций недоступна в этой книге")
		}
		total += len(note.Text) + len(note.Title) + len(note.Position.Quote)
		if total > 4<<20 {
			return nil, "", errors.New("слишком много текста для одного экспорта PDF; выберите меньше аннотаций")
		}
		title = note.BookTitle
		withQuote = withQuote || note.Position.Quote != ""
		selected = append(selected, reader.PDFAnnotation{ID: note.ID, Kind: note.Kind, Title: note.Title, Text: note.Text, Color: note.Color, Position: note.Position})
	}
	var revision string
	if withQuote {
		revision, err = a.Catalog.PDFOCRRevision(ctx, session.BookID, session.Document.ContentID)
		if err != nil {
			return nil, "", err
		}
	}
	output, err := a.Reader.ExportAnnotatedPDF(ctx, sessionID, revision, selected)
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Foliowake"
	}
	return output, title, err
}
