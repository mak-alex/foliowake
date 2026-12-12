package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"libreshelf/catalog"
	"strings"
	"time"
)

func (m *model) showMetadataHistory(id string, offset int) {
	view, previous, limit := m.view, m.dialog, m.cfg.Library.PageSize
	m.enqueue("metadata-history", func(ctx context.Context) (any, error) {
		return m.app.Catalog.MetadataHistory(ctx, id, limit, offset)
	}, func(m *model, value any, err error) {
		if m.view != view || m.dialog != previous {
			return
		}
		if err != nil {
			m.failure(err)
			return
		}
		page := value.(catalog.Page[catalog.MetadataRevision])
		var history *dialog
		items := make([]choice, 0, len(page.Items)+2)
		for _, revision := range page.Items {
			fields, details := metadataRevisionDetails(revision)
			label := time.UnixMilli(revision.CreatedAt).Format("02.01.2006 15:04") + " · " + fields
			if revision.UndoneAt > 0 {
				label = "Отменено · " + label
			}
			items = append(items, choice{label: label, detail: details, action: func() {
				m.dialog = history
				if revision.UndoneAt > 0 {
					m.dialog = &dialog{kind: "help", title: label, help: details, parent: history}
					return
				}
				m.confirm("Отменить выбранное изменение?", "Поля операции: "+fields+".\n\nПоздние независимые правки сохранятся.", func() {
					m.undoMetadataRevision(revision, history, offset)
				})
			}})
		}
		if offset > 0 {
			items = append(items, choice{label: "Предыдущая страница", action: func() { m.showMetadataHistory(id, max(0, offset-page.Limit)) }})
		}
		if int64(offset+page.Limit) < page.Total {
			items = append(items, choice{label: "Следующая страница", action: func() { m.showMetadataHistory(id, offset+page.Limit) }})
		}
		m.choices("История метаданных", "Enter — отменить выбранную операцию", items)
		history = m.dialog
	})
}

func (m *model) undoMetadataRevision(revision catalog.MetadataRevision, history *dialog, offset int) {
	m.dialog = history
	m.mutate(func(ctx context.Context) (any, error) {
		return m.app.UndoMetadata(ctx, revision.BookID, revision.ID)
	}, func(m *model, _ any, err error) {
		if err != nil {
			m.failure(err)
			return
		}
		m.toast("Изменение метаданных отменено", false)
		m.loadLibrary(true)
		if m.dialog == history {
			m.showMetadataHistory(revision.BookID, offset)
		}
	})
}

func metadataRevisionDetails(revision catalog.MetadataRevision) (string, string) {
	labels := map[string]string{
		"title": "Название", "authors": "Авторы", "language": "Язык", "genres": "Жанры",
		"series": "Серия", "series_index": "Номер в серии", "description": "Аннотация",
		"publisher": "Издательство", "year": "Год", "isbn": "ISBN", "cover_id": "ID обложки",
	}
	fields := make([]string, 0, len(revision.Fields)+1)
	details := make([]string, 0, len(revision.Fields)+2)
	for _, change := range revision.Fields {
		label := labels[change.Name]
		if label == "" {
			label = change.Name
		}
		fields = append(fields, label)
		details = append(details, fmt.Sprintf("%s: %s → %s", label, metadataHistoryValue(change.Before), metadataHistoryValue(change.After)))
	}
	if revision.CoverChanged {
		fields = append(fields, "Обложка")
		details = append(details, "Источник обложки: "+revision.CoverSourceBefore+" → "+revision.CoverSourceAfter)
	}
	if revision.SourceBefore != "" || revision.SourceAfter != "" {
		details = append(details, "Происхождение сведений: "+revision.SourceBefore+" → "+revision.SourceAfter)
	}
	return strings.Join(fields, ", "), strings.Join(details, "\n\n")
}

func metadataHistoryValue(value json.RawMessage) string {
	var text string
	if err := json.Unmarshal(value, &text); err != nil {
		return string(value)
	}
	if text == "" {
		return "—"
	}
	return text
}
