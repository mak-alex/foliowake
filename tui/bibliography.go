package tui

import (
	"context"
	"fmt"
	"libreshelf/catalog"
	"strings"
)

func (m *model) browseBibliography(series bool, filter string, offset int) {
	from, form := m.view, m.dialog
	query := m.effectiveQuery()
	query.Q, query.Offset = filter, offset
	title, prompt := "Каталог авторов", "Поиск автора"
	if series {
		title, prompt = "Каталог серий", "Поиск серии"
		query.Series, query.SeriesAuthor, query.SeriesLanguage = "", nil, ""
	} else {
		query.Author = ""
	}
	m.enqueue("bibliography", func(ctx context.Context) (any, error) {
		return m.bibliographyEntries(ctx, query, series)
	}, func(m *model, value any, err error) {
		if m.view != from || m.dialog != form {
			return
		}
		if err != nil {
			m.failure(err)
			return
		}
		page := value.(catalog.Page[choice])
		items := []choice{{label: prompt, action: func() {
			m.openForm(prompt, []field{textField("q", "Имя или название", filter, "Пустой запрос показывает весь каталог")}, func(values map[string]string) error {
				m.browseBibliography(series, strings.TrimSpace(values["q"]), 0)
				return nil
			})
		}}}
		items = append(items, page.Items...)
		if offset > 0 {
			items = append(items, choice{label: "Предыдущая страница", action: func() { m.browseBibliography(series, filter, max(0, offset-page.Limit)) }})
		}
		if int64(offset+page.Limit) < page.Total {
			items = append(items, choice{label: "Следующая страница", action: func() { m.browseBibliography(series, filter, offset+page.Limit) }})
		}
		m.choices(title, fmt.Sprintf("Совпадений: %d · Enter — показать книги", page.Total), items)
	})
}

func (m *model) bibliographyEntries(ctx context.Context, query catalog.Query, series bool) (catalog.Page[choice], error) {
	if !series {
		page, err := m.app.Catalog.Authors(ctx, query)
		items := make([]choice, 0, len(page.Items))
		for _, author := range page.Items {
			items = append(items, choice{label: fmt.Sprintf("%s · %d", author.Name, author.Count), action: func() {
				m.query.Author = author.Name
				m.showBibliographyBooks()
			}})
		}
		return catalog.Page[choice]{Items: items, Total: page.Total, Limit: page.Limit}, err
	}
	page, err := m.app.Catalog.Series(ctx, query)
	items := make([]choice, 0, len(page.Items))
	for _, entry := range page.Items {
		author := entry.Author
		label := author
		if label == "" {
			label = "Автор не указан"
		}
		items = append(items, choice{label: fmt.Sprintf("%s · %s · %s · %d", entry.Name, label, entry.Language, entry.Count), action: func() {
			m.query.Series, m.query.SeriesAuthor, m.query.SeriesLanguage = entry.Name, &author, entry.Language
			m.query.Sort = "series"
			m.showBibliographyBooks()
		}})
	}
	return catalog.Page[choice]{Items: items, Total: page.Total, Limit: page.Limit}, err
}

func (m *model) showBibliographyBooks() {
	m.query.Q, m.query.Offset = "", 0
	m.selection[libraryView] = 0
	m.page = catalog.Page[catalog.Record]{}
	m.show(libraryView)
}

func (m *model) nextInSeries() {
	session := m.session
	if session.BookID == "" || session.Metadata.Series == "" {
		return
	}
	m.enqueue("next-in-series", func(ctx context.Context) (any, error) {
		return m.app.Catalog.NextInSeries(ctx, session.BookID)
	}, func(m *model, value any, err error) {
		if m.session.ID != session.ID || m.view != readerView {
			return
		}
		if err != nil {
			m.failure(err)
			return
		}
		if next := value.(*catalog.Record); next != nil {
			m.openBook(next.ID, nil, "")
		} else {
			m.toast("Следующая книга серии не найдена", false)
		}
	})
}
