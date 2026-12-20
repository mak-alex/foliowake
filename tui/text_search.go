package tui

import (
	"context"
	"errors"
	"fmt"
	"libreshelf/catalog"
	"libreshelf/service"
	"strings"
)

func (m *model) openTextSearch(query string) {
	from := m.view
	m.enqueue("text-coverage", func(ctx context.Context) (any, error) {
		return m.app.TextCoverage(ctx, catalog.TextScope{})
	}, func(m *model, value any, err error) {
		if m.view != from || m.dialog != nil {
			return
		}
		if err != nil {
			m.failure(err)
			return
		}
		coverage := value.(catalog.TextCoverage)
		m.openForm("Поиск по текстам библиотеки", []field{
			textField("q", "Текст запроса", query, textCoverageLabel(coverage)),
		}, func(values map[string]string) error {
			q := strings.TrimSpace(values["q"])
			if q == "" {
				return errors.New(m.tr("введите запрос для поиска по текстам библиотеки", "enter a query to search the library texts", "кітапхана мәтіндері бойынша іздеу сұрауын енгізіңіз"))
			}
			m.findIndexedText(q, 0)
			return nil
		})
	})
}

func (m *model) findIndexedText(query string, offset int) {
	from, form, limit := m.view, m.dialog, m.cfg.Library.PageSize
	type results struct {
		page     catalog.Page[catalog.TextHit]
		coverage catalog.TextCoverage
	}
	m.enqueue("text-search", func(ctx context.Context) (any, error) {
		page, err := m.app.SearchText(ctx, query, catalog.TextScope{}, limit, offset)
		if err != nil {
			return nil, err
		}
		coverage, err := m.app.TextCoverage(ctx, catalog.TextScope{})
		return results{page, coverage}, err
	}, func(m *model, value any, err error) {
		if m.view != from || m.dialog != form {
			return
		}
		if err != nil {
			m.failure(err)
			return
		}
		result := value.(results)
		items := make([]choice, 0, len(result.page.Items)+3)
		for _, hit := range result.page.Items {
			items = append(items, choice{label: hit.Title + " · " + hit.Excerpt, detail: hit.Excerpt, action: func() {
				m.openBook(hit.BookID, &hit.Position, "")
			}})
		}
		if offset > 0 {
			items = append(items, choice{label: "Предыдущая страница", action: func() { m.findIndexedText(query, max(0, offset-result.page.Limit)) }})
		}
		if int64(offset+result.page.Limit) < result.page.Total {
			items = append(items, choice{label: "Следующая страница", action: func() { m.findIndexedText(query, offset+result.page.Limit) }})
		}
		items = append(items, choice{label: "Изменить запрос", action: func() { m.openTextSearch(query) }})
		m.choices("Результаты поиска по текстам", fmt.Sprintf("Совпадений: %d · %s", result.page.Total, textCoverageLabel(result.coverage)), items)
	})
}

func textCoverageLabel(coverage catalog.TextCoverage) string {
	return fmt.Sprintf("В индексе: %d/%d · Без текста: %d · Не обработано: %d", coverage.Indexed, coverage.Eligible, coverage.NoText, coverage.Unindexed)
}

func (m *model) selectTextIndexSource() {
	var items []choice
	for _, source := range m.sources {
		if source.Enabled && source.Kind != "opds" {
			items = append(items, choice{label: source.Name, action: func() { m.startTextIndex(source.ID) }})
		}
	}
	m.choices("Полнотекстовый индекс источника", "Одна задача обрабатывает до 50 книг", items)
}

func (m *model) startTextIndex(sourceID string) {
	m.mutate(func(ctx context.Context) (any, error) {
		return m.app.IndexText(ctx, service.TextIndexSelection{TextScope: catalog.TextScope{SourceID: sourceID}})
	}, func(m *model, _ any, err error) {
		if err != nil {
			m.failure(err)
			return
		}
		m.toast("Полнотекстовая индексация запущена · F7 задачи", false)
		m.refreshJobs()
	})
}
