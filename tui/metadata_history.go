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
			fields, details := m.metadataRevisionDetails(revision)
			label := time.UnixMilli(revision.CreatedAt).Format(m.tr("02.01.2006 15:04", "Jan 2, 2006 15:04", "02.01.2006 15:04")) + " · " + fields
			if revision.UndoneAt > 0 {
				label = m.tr("Отменено · ", "Undone · ", "Кері қайтарылды · ") + label
			}
			items = append(items, choice{label: label, detail: details, action: func() {
				m.dialog = history
				if revision.UndoneAt > 0 {
					m.dialog = &dialog{kind: "help", title: label, help: details, parent: history}
					return
				}
				m.confirm(m.tr("Отменить выбранное изменение?", "Undo the selected change?", "Таңдалған өзгерісті кері қайтару керек пе?"), m.tr("Поля операции: ", "Fields changed: ", "Өзгертілген өрістер: ")+fields+m.tr(".\n\nПоздние независимые правки сохранятся.", ".\n\nLater independent edits are preserved.", ".\n\nКейінгі тәуелсіз түзетулер сақталады."), func() {
					m.undoMetadataRevision(revision, history, offset)
				})
			}})
		}
		if offset > 0 {
			items = append(items, choice{label: m.tr("Предыдущая страница", "Previous page", "Алдыңғы бет"), action: func() { m.showMetadataHistory(id, max(0, offset-page.Limit)) }})
		}
		if int64(offset+page.Limit) < page.Total {
			items = append(items, choice{label: m.tr("Следующая страница", "Next page", "Келесі бет"), action: func() { m.showMetadataHistory(id, offset+page.Limit) }})
		}
		m.choices(m.tr("История метаданных", "Metadata history", "Метадеректер тарихы"), m.tr("Enter — отменить выбранную операцию", "Enter undoes the selected operation", "Enter таңдалған әрекетті кері қайтарады"), items)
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
		m.toast(m.tr("Изменение метаданных отменено", "Metadata change undone", "Метадеректер өзгерісі кері қайтарылды"), false)
		m.loadLibrary(true)
		if m.dialog == history {
			m.showMetadataHistory(revision.BookID, offset)
		}
	})
}

func (m *model) metadataRevisionDetails(revision catalog.MetadataRevision) (string, string) {
	labels := map[string]string{
		"title": m.tr("Название", "Title", "Атауы"), "authors": m.tr("Авторы", "Authors", "Авторлар"), "language": m.tr("Язык", "Language", "Тіл"), "genres": m.tr("Жанры", "Genres", "Жанрлар"),
		"series": m.tr("Серия", "Series", "Серия"), "series_index": m.tr("Номер в серии", "Series number", "Сериядағы нөмір"), "description": m.tr("Аннотация", "Description", "Сипаттама"),
		"publisher": m.tr("Издательство", "Publisher", "Баспагер"), "year": m.tr("Год", "Year", "Жыл"), "isbn": "ISBN", "cover_id": m.tr("ID обложки", "Cover ID", "Мұқаба ID"),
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
		fields = append(fields, m.tr("Обложка", "Cover", "Мұқаба"))
		details = append(details, m.tr("Источник обложки: ", "Cover source: ", "Мұқаба дереккөзі: ")+revision.CoverSourceBefore+" → "+revision.CoverSourceAfter)
	}
	if revision.SourceBefore != "" || revision.SourceAfter != "" {
		details = append(details, m.tr("Происхождение сведений: ", "Metadata source: ", "Метадеректер дереккөзі: ")+revision.SourceBefore+" → "+revision.SourceAfter)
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
