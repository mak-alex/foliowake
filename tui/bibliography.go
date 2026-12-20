package tui

import (
	"context"
	"libreshelf/catalog"
	"strings"
)

func (m *model) browseBibliography(series bool, filter string, offset int) {
	from, form := m.view, m.dialog
	query := m.effectiveQuery()
	query.Q, query.Offset = filter, offset
	title, prompt := m.tr("Каталог авторов", "Author catalog", "Авторлар каталогы"), m.tr("Поиск автора", "Search authors", "Авторды іздеу")
	if series {
		title, prompt = m.tr("Каталог серий", "Series catalog", "Сериялар каталогы"), m.tr("Поиск серии", "Search series", "Серияны іздеу")
		query.Series, query.SeriesAuthor, query.SeriesLanguage = "", nil, ""
	} else {
		query.Author = ""
	}
	unknownAuthor := m.tr("Автор не указан", "Author not specified", "Автор көрсетілмеген")
	m.enqueue("bibliography", func(ctx context.Context) (any, error) {
		return m.bibliographyEntries(ctx, query, series, unknownAuthor)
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
			m.openForm(prompt, []field{textField("q", m.tr("Имя или название", "Name or title", "Есім немесе атау"), filter, m.tr("Пустой запрос показывает весь каталог", "An empty query shows the entire catalog", "Бос сұрау бүкіл каталогты көрсетеді"))}, func(values map[string]string) error {
				m.browseBibliography(series, strings.TrimSpace(values["q"]), 0)
				return nil
			})
		}}}
		items = append(items, page.Items...)
		if offset > 0 {
			items = append(items, choice{label: m.tr("Предыдущая страница", "Previous page", "Алдыңғы бет"), action: func() { m.browseBibliography(series, filter, max(0, offset-page.Limit)) }})
		}
		if int64(offset+page.Limit) < page.Total {
			items = append(items, choice{label: m.tr("Следующая страница", "Next page", "Келесі бет"), action: func() { m.browseBibliography(series, filter, offset+page.Limit) }})
		}
		m.choices(title, m.formatNumbers(m.tr("Совпадений: %d · Enter — показать книги", "Matches: %d · Enter shows the books", "Сәйкестіктер: %d · Enter кітаптарды көрсетеді"), page.Total), items)
	})
}

func (m *model) bibliographyEntries(ctx context.Context, query catalog.Query, series bool, unknownAuthor string) (catalog.Page[choice], error) {
	if !series {
		page, err := m.app.Catalog.Authors(ctx, query)
		items := make([]choice, 0, len(page.Items))
		for _, author := range page.Items {
			items = append(items, choice{label: m.formatNumbers("%s · %d", author.Name, author.Count), action: func() {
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
			label = unknownAuthor
		}
		items = append(items, choice{label: m.formatNumbers("%s · %s · %s · %d", entry.Name, label, entry.Language, entry.Count), action: func() {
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
			m.toast(m.tr("Следующая книга серии не найдена", "Next book in the series was not found", "Серияның келесі кітабы табылмады"), false)
		}
	})
}
