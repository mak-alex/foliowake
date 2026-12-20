package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gdamore/tcell/v2"
	"libreshelf/catalog"
	"libreshelf/metadata"
	"libreshelf/service"
	"libreshelf/source"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (m *model) key(e *tcell.EventKey) {
	if m.quitting {
		return
	}
	if m.paste != nil {
		m.capturePaste(e)
		return
	}
	if e.Key() == tcell.KeyCtrlQ || e.Key() == tcell.KeyCtrlC {
		m.quit()
		return
	}
	if e.Key() == tcell.KeyF1 {
		m.help()
		return
	}
	if m.dialog != nil {
		m.dialogKey(e)
		return
	}
	if e.Key() >= tcell.KeyF2 && e.Key() <= tcell.KeyF8 {
		m.show(view(e.Key() - tcell.KeyF2))
		return
	}
	if e.Key() == tcell.KeyF9 {
		m.backupMenu()
		return
	}
	if e.Key() == tcell.KeyCtrlF && m.view == libraryView {
		m.openTextSearch("")
		return
	}
	if m.view == libraryView && e.Key() == tcell.KeyRune && e.Modifiers()&tcell.ModAlt != 0 {
		switch e.Rune() {
		case 'a', 'A':
			m.browseBibliography(false, "", 0)
			return
		case 's', 'S':
			m.browseBibliography(true, "", 0)
			return
		}
	}
	if e.Key() == tcell.KeyCtrlK {
		m.commandPalette()
		return
	}
	if e.Key() == tcell.KeyRune && e.Modifiers()&tcell.ModAlt != 0 && e.Rune() >= '1' && e.Rune() <= '7' {
		m.show(view(e.Rune() - '1'))
		return
	}
	if m.searchEditing {
		switch e.Key() {
		case tcell.KeyEnter:
			m.searchEditing = false
			m.searchDue = time.Time{}
			switch m.view {
			case libraryView:
				m.searchNotice = true
				m.refreshLibrary()
			case notesView:
				m.refreshNotes()
			case readerView:
				m.searchBook()
			}
		case tcell.KeyEsc:
			m.searchEditing = false
		case tcell.KeyTab, tcell.KeyBacktab:
			m.searchEditing = false
		default:
			if m.search.key(e, false) {
				m.searchChanged()
			}
		}
		m.dirty = true
		return
	}
	if e.Key() == tcell.KeyCtrlS {
		if m.view == settingsView {
			m.saveSettings()
		} else if m.view == readerView {
			m.savePosition()
			m.toast(m.tr("Сохраняем позицию…", "Saving the reading position…", "Оқу орны сақталып жатыр…"), false)
		}
		return
	}
	if e.Key() == tcell.KeyEsc {
		if m.inspector {
			m.inspector = false
			m.focus = 0
		} else if m.view == sourcesView && m.feed != nil {
			m.feedBack()
		} else if m.view == readerView {
			m.savePosition()
			m.show(libraryView)
		} else {
			m.show(libraryView)
		}
		m.dirty = true
		return
	}
	if e.Key() == tcell.KeyTab || e.Key() == tcell.KeyBacktab {
		step := 1
		if e.Key() == tcell.KeyBacktab {
			step = 2
		}
		switch m.view {
		case settingsView:
			m.settingsFocus = !m.settingsFocus
		case libraryView:
			m.focus = (m.focus + step) % 3
		case readerView:
			width, _ := m.screen.Size()
			if width >= splitReaderWidth {
				m.focus = (m.focus + step) % 3
			} else {
				m.focus = 0
				m.toast(m.tr("t — оглавление · B — закладки и заметки", "t — contents · B — bookmarks and notes", "t — мазмұны · B — бетбелгілер мен жазбалар"), false)
			}
		}
		m.dirty = true
		return
	}
	if m.view == settingsView {
		m.settingsKey(e)
		return
	}
	if m.view == readerView {
		m.readerKey(e)
		return
	}
	switch e.Key() {
	case tcell.KeyUp:
		m.move(-1)
	case tcell.KeyDown:
		m.move(1)
	case tcell.KeyHome:
		m.selection[m.view] = 0
		m.dirty = true
	case tcell.KeyEnd:
		m.selection[m.view] = m.rowCount() - 1
		m.clampSelection(m.view, m.rowCount())
		m.dirty = true
	case tcell.KeyPgUp:
		if m.view == libraryView && m.query.Offset > 0 {
			m.query.Offset -= m.cfg.Library.PageSize
			if m.query.Offset < 0 {
				m.query.Offset = 0
			}
			m.selection[libraryView] = 0
			m.refreshLibrary()
		} else {
			m.move(-10)
		}
	case tcell.KeyPgDn:
		if m.view == libraryView && int64(m.query.Offset+m.cfg.Library.PageSize) < m.page.Total {
			m.query.Offset += m.cfg.Library.PageSize
			m.selection[libraryView] = 0
			m.refreshLibrary()
		} else {
			m.move(10)
		}
	case tcell.KeyEnter:
		m.activate()
	case tcell.KeyRune:
		m.runeKey(e.Rune())
	}
}
func (m *model) move(delta int) {
	if m.view == libraryView && m.focus == 1 {
		m.sidebar += delta
		if m.sidebar < 0 {
			m.sidebar = 0
		}
		if m.sidebar > 6 {
			m.sidebar = 6
		}
	} else if m.view == libraryView && m.focus == 2 {
		m.detailOffset += delta
		if m.detailOffset < 0 {
			m.detailOffset = 0
		}
	} else {
		m.selection[m.view] += delta
		m.clampSelection(m.view, m.rowCount())
	}
	m.dirty = true
}
func (m *model) rowCount() int {
	switch m.view {
	case libraryView:
		return len(m.page.Items)
	case notesView:
		return len(m.notes)
	case collectionsView:
		return len(m.collections)
	case sourcesView:
		if m.feed != nil {
			return len(m.feed.Entries) + len(m.feed.Links)
		}
		return len(m.sources)
	case jobsView:
		return len(m.jobList)
	}
	return 0
}
func (m *model) activate() {
	index := m.selection[m.view]
	switch m.view {
	case libraryView:
		if m.focus == 1 {
			m.quickFilter(m.sidebar)
			m.focus = 0
			return
		}
		if (m.pending["library"] && !m.libraryBackground) || !m.searchDue.IsZero() {
			m.toast(m.tr("Дождитесь результатов поиска", "Wait for search results", "Іздеу нәтижелерін күтіңіз"), false)
			return
		}
		if record, ok := m.selectedBook(); ok {
			m.openBook(record.ID, nil, "")
		}
	case notesView:
		if index < len(m.notes) {
			m.openAnnotation(m.notes[index])
		}
	case collectionsView:
		if index >= len(m.collections) {
			return
		}
		c := m.collections[index]
		if len(m.addBooksToCollection) > 0 {
			m.addToChosenCollection(c)
			return
		}
		query := catalog.Query{Limit: m.cfg.Library.PageSize, Sort: "title", IncludeDeleted: m.cfg.Library.ShowDeleted}
		if strings.TrimSpace(c.Query) != "" {
			var err error
			query, err = m.collectionQuery(c.Query, m.cfg.Library.PageSize)
			if err != nil {
				m.failure(err)
				return
			}
		} else {
			query.CollectionID = c.ID
		}
		query.Offset = 0
		m.query = query
		m.explicitQuery = true
		m.allLanguages = len(query.Languages) == 0
		m.show(libraryView)
	case sourcesView:
		if m.feed != nil {
			m.activateFeed(index)
			return
		}
		if index < len(m.sources) {
			s := m.sources[index]
			if s.Kind == "opds" {
				m.browse(s.ID, "", false)
			} else {
				m.scanSource(s.ID)
			}
		}
	}
}
func (m *model) runeKey(r rune) {
	switch r {
	case '/':
		if m.view == sourcesView && m.feed != nil {
			m.searchOPDS()
		} else if m.view == libraryView || m.view == notesView {
			m.beginSearch()
		}
		return
	case '?':
		m.help()
		return
	}
	index := m.selection[m.view]
	switch m.view {
	case libraryView:
		record, ok := m.selectedBook()
		switch r {
		case 'f':
			m.filterForm()
		case 'g':
			m.facetPicker("genres")
		case 'l':
			m.facetPicker("languages")
		case 'o':
			m.facetPicker("formats")
		case 'u':
			m.facetPicker("sources")
		case 'c':
			m.collectionForm(&catalog.Collection{Name: m.tr("Новая подборка", "New selection", "Жаңа топтама"), Query: m.effectiveQuery().Values().Encode()})
		case 'R':
			if ok && m.query.CollectionID != "" {
				collectionID := m.query.CollectionID
				m.mutate(func(ctx context.Context) (any, error) {
					return nil, m.app.Catalog.RemoveFromCollection(ctx, collectionID, record.ID)
				}, func(m *model, _ any, e error) {
					if e != nil {
						m.failure(e)
						return
					}
					m.toast(m.tr("Книга убрана с полки; исходник сохранён", "Book removed from shelf; the original file is preserved", "Кітап сөреден алынды; түпнұсқа файл сақталды"), false)
					m.refreshLibrary()
				})
			}
		case 'i':
			m.inspector = !m.inspector
			m.focus = 2
			m.dirty = true
		case 'r':
			m.refreshLibrary()
		case '[':
			if m.query.Offset > 0 {
				m.query.Offset -= m.cfg.Library.PageSize
				if m.query.Offset < 0 {
					m.query.Offset = 0
				}
				m.refreshLibrary()
			}
		case ']':
			if int64(m.query.Offset+m.cfg.Library.PageSize) < m.page.Total {
				m.query.Offset += m.cfg.Library.PageSize
				m.refreshLibrary()
			}
		case ' ':
			if ok {
				favorite := !record.State.Favorite
				m.mutate(func(ctx context.Context) (any, error) {
					return m.app.Catalog.PatchState(ctx, record.ID, catalog.StatePatch{Favorite: &favorite})
				}, func(m *model, _ any, e error) {
					if e != nil {
						m.failure(e)
						return
					}
					m.refreshLibrary()
				})
			}
		case 's':
			if ok {
				var list []choice
				for _, value := range []string{"unread", "reading", "planned", "finished"} {
					status := value
					list = append(list, choice{label: m.statusName(status), action: func() {
						m.mutate(func(ctx context.Context) (any, error) {
							return m.app.Catalog.PatchState(ctx, record.ID, catalog.StatePatch{Status: &status})
						}, func(m *model, _ any, e error) {
							if e != nil {
								m.failure(e)
								return
							}
							m.refreshLibrary()
						})
					}})
				}
				m.choices(m.tr("Статус чтения", "Reading status", "Оқу күйі"), m.tr("Статус независим от избранного и полок", "Reading status is independent of favorites and shelves", "Оқу күйі таңдаулы және сөрелерге тәуелді емес"), list)
			}
		case 'a':
			if ok {
				m.chooseCollection([]string{record.ID})
			}
		case 'm':
			if ok {
				m.markBook(record.ID)
			}
		case 'A':
			m.markPage()
		case 'U':
			m.marked = make(map[string]bool)
			m.toast(m.tr("Выбор книг снят", "Book selection cleared", "Кітап таңдауы алынып тасталды"), false)
		case 'B':
			m.bulkMenu()
		case 'v':
			if ok {
				m.ratingForm(record)
			}
		case 'X':
			if ok {
				m.exportBookForm(record.ID, record)
			}
		case 'e':
			if ok {
				m.metadataForm(record)
			}
		case 'H':
			if ok {
				m.showMetadataHistory(record.ID, 0)
			}
		case 'K':
			if ok {
				m.showTextEncoding(record.ID)
			}
		case 'E':
			if ok {
				m.mutate(func(context.Context) (any, error) { return m.app.EnrichBook(record.ID) }, func(m *model, _ any, e error) {
					if e != nil {
						m.failure(e)
						return
					}
					m.toast(m.tr("Извлечение встроенных сведений поставлено в очередь", "Embedded metadata extraction queued", "Кірістірілген метадеректерді шығару кезекке қойылды"), false)
					m.refreshJobs()
				})
			}
		case 'M':
			if ok {
				m.remoteMetadata(record)
			}
		case 'x':
			m.exportNotesForm()
		}
	case notesView:
		switch r {
		case 'r':
			m.refreshNotes()
		case 'n':
			m.noteEditor(nil)
		case 'e':
			if index < len(m.notes) {
				a := m.notes[index]
				m.noteEditor(&a)
			}
		case 't':
			if index < len(m.notes) {
				m.editAnnotationTags(m.notes[index])
			}
		case 'g':
			m.filterAnnotationTag()
		case 'b':
			if m.noteKind == "bookmark" {
				m.noteKind = ""
			} else {
				m.noteKind = "bookmark"
			}
			m.refreshNotes()
		case 'd':
			if index < len(m.notes) {
				id := m.notes[index].ID
				m.confirm(m.tr("Удалить заметку?", "Delete this note?", "Бұл жазбаны жою керек пе?"), m.tr("Книга и другие заметки сохраняются.", "The book and other notes are kept.", "Кітап пен басқа жазбалар сақталады."), func() {
					m.mutate(func(ctx context.Context) (any, error) { return nil, m.app.Catalog.DeleteAnnotation(ctx, id) }, func(m *model, _ any, e error) {
						if e != nil {
							m.failure(e)
							return
						}
						m.toast(m.tr("Заметка удалена", "Note deleted", "Жазба жойылды"), false)
						m.refreshNotes()
						m.refreshBookAnnotations()
					})
				})
			}
		case 'x':
			m.exportNotesForm()
		}
	case collectionsView:
		switch r {
		case 'n':
			m.collectionForm(nil)
		case 'e':
			if index < len(m.collections) {
				c := m.collections[index]
				m.collectionForm(&c)
			}
		case 'r':
			m.refreshCollections()
		case 'd':
			if index < len(m.collections) {
				id := m.collections[index].ID
				m.confirm(m.tr("Удалить коллекцию?", "Delete collection?", "Жинақты жою керек пе?"), m.tr("Исходные книги и читательские данные сохраняются.", "Original books and reading data are preserved.", "Түпнұсқа кітаптар мен оқу деректері сақталады."), func() {
					m.mutate(func(ctx context.Context) (any, error) {
						return nil, m.app.Catalog.DeleteCollectionCompare(ctx, id, nil)
					}, func(m *model, _ any, e error) {
						if e != nil {
							m.failure(e)
							return
						}
						m.refreshCollections()
					})
				})
			}
		case 'c':
			m.addBooksToCollection = nil
			m.toast(m.tr("Выбор книги для коллекции отменён", "Book selection for the collection canceled", "Жинақ үшін кітап таңдау тоқтатылды"), false)
		}
	case sourcesView:
		if m.feed != nil {
			switch r {
			case 'a':
				m.acquireSelected()
			case ']':
				if m.feed.Next != "" {
					m.browse(m.feedSource, m.feed.Next, true)
				}
			case 'r':
				m.browse(m.feedSource, m.feed.URL, false)
			}
			return
		}
		switch r {
		case 'n':
			m.sourceForm(nil)
		case 'e':
			if index < len(m.sources) {
				s := m.sources[index]
				m.sourceForm(&s)
			}
		case 's':
			if index < len(m.sources) {
				m.scanSource(m.sources[index].ID)
			}
		case 'T':
			if index < len(m.sources) && m.sources[index].Enabled && m.sources[index].Kind != "opds" {
				m.startTextIndex(m.sources[index].ID)
			}
		case 'P':
			if index < len(m.sources) {
				m.rebindSourceForm(m.sources[index])
			}
		case 'r':
			m.refreshSources()
		case 'd':
			if index < len(m.sources) {
				id := m.sources[index].ID
				m.confirm(m.tr("Отключить источник?", "Disconnect source?", "Дереккөзді ажырату керек пе?"), m.tr("Определение будет удалено. Каталог, книги и прогресс сохранятся.", "The source definition will be removed. Catalog, books and progress are preserved.", "Дереккөз анықтамасы жойылады. Каталог, кітаптар және оқу орны сақталады."), func() {
					m.mutate(func(context.Context) (any, error) { return nil, m.app.DeleteSource(id) }, func(m *model, _ any, e error) {
						if e != nil {
							m.failure(e)
							return
						}
						m.refreshSources()
					})
				})
			}
		}
	case jobsView:
		if index >= len(m.jobList) {
			return
		}
		id := m.jobList[index].ID
		action := ""
		switch r {
		case 'p':
			action = "pause"
		case 'r':
			action = "resume"
		case 'c':
			action = "cancel"
		}
		if action != "" {
			m.mutate(func(context.Context) (any, error) { return nil, m.app.Jobs.Control(id, action) }, func(m *model, _ any, e error) {
				if e != nil {
					m.failure(e)
					return
				}
				m.refreshJobs()
			})
		}
	}
}
func (m *model) readerKey(e *tcell.EventKey) {
	width, height := m.screen.Size()
	m.fitReaderFocus(width)
	if m.focus == 1 && (e.Key() == tcell.KeyUp || e.Key() == tcell.KeyDown || e.Key() == tcell.KeyEnter) {
		if e.Key() == tcell.KeyUp && m.sidebar > 0 {
			m.sidebar--
		}
		if e.Key() == tcell.KeyDown && m.sidebar+1 < len(m.session.TOC) {
			m.sidebar++
		}
		if e.Key() == tcell.KeyEnter && m.sidebar < len(m.session.TOC) {
			entry := m.session.TOC[m.sidebar]
			block := 0
			for i, b := range m.document.Chapters[entry.Chapter].Blocks {
				if b.ID == entry.Anchor || (b.Kind == "heading" && b.Text == entry.Title) {
					block = i
					break
				}
			}
			m.jump(entry.Chapter, block, 0)
			m.focus = 0
		}
		m.dirty = true
		return
	}
	if m.focus == 2 && (e.Key() == tcell.KeyUp || e.Key() == tcell.KeyDown || e.Key() == tcell.KeyEnter) {
		index := m.selection[readerView]
		if e.Key() == tcell.KeyUp && index > 0 {
			index--
		}
		if e.Key() == tcell.KeyDown && index+1 < len(m.bookmarks) {
			index++
		}
		m.selection[readerView] = index
		if e.Key() == tcell.KeyEnter && index < len(m.bookmarks) {
			m.openAnnotation(m.bookmarks[index])
		}
		m.dirty = true
		return
	}
	page := height - 11
	if page < 1 {
		page = 1
	}
	switch e.Key() {
	case tcell.KeyUp:
		m.scrollReader(-1)
	case tcell.KeyDown:
		m.scrollReader(1)
	case tcell.KeyPgUp:
		m.scrollReader(-page)
	case tcell.KeyPgDn:
		m.scrollReader(page)
	case tcell.KeyHome:
		m.line = 0
		m.markPosition()
	case tcell.KeyEnd:
		if len(m.lines) > 0 {
			m.line = len(m.lines) - 1
			m.markPosition()
		}
	case tcell.KeyRune:
		switch e.Rune() {
		case '/':
			m.beginSearch()
		case 'j':
			m.scrollReader(1)
		case 'k':
			m.scrollReader(-1)
		case ' ':
			m.scrollReader(page)
		case ',':
			m.changeChapter(-1)
		case '.':
			m.changeChapter(1)
		case 't':
			m.toc()
		case 'b':
			m.addBookmark()
		case 'B':
			m.bookAnnotations()
		case 'R':
			m.reanchorAnnotation()
		case 'G':
			m.showPageHandoff()
		case 'K':
			if m.session.BookID != "" {
				m.showTextEncoding(m.session.BookID)
			}
		case 'n':
			m.noteEditor(nil)
		case 'N':
			m.nextInSeries()
		case 'h':
			m.highlightForm()
		case 'X':
			if m.session.BookID != "" {
				m.exportBookForm(m.session.BookID, catalog.Record{Metadata: m.session.Metadata, Format: m.session.Format})
			}
		case 'f':
			m.nextHit(1)
		case 'F':
			m.nextHit(-1)
		case '?':
			m.help()
		}
	}
}
func (m *model) mouse(e *tcell.EventMouse) {
	x, y := e.Position()
	buttons := e.Buttons()
	if buttons&tcell.WheelUp != 0 {
		if m.view == readerView {
			m.scrollReader(-3)
		} else {
			m.move(-3)
		}
		return
	}
	if buttons&tcell.WheelDown != 0 {
		if m.view == readerView {
			m.scrollReader(3)
		} else {
			m.move(3)
		}
		return
	}
	if buttons&tcell.Button1 == 0 || m.dialog != nil {
		return
	}
	if y == 3 && (m.view == libraryView || m.view == notesView || m.view == readerView) {
		m.beginSearch()
		return
	}
	if y == 1 {
		offset := 1
		for i := range tabNames {
			length := displayWidth(m.tabName(i)) + 2
			if x >= offset && x < offset+length {
				m.show(view(i))
				return
			}
			offset += length
		}
	}
	if m.view == libraryView {
		nav, main, _ := m.libraryRects()
		if x < nav.x+nav.w && y >= 7 && y < 14 {
			m.sidebar = y - 7
			m.focus = 1
			m.quickFilter(m.sidebar)
			return
		}
		if x >= main.x && x < main.x+main.w && y >= 7 {
			start := listStart(m.selection[libraryView], (main.h-3)/m.rowStride())
			index := start + (y-7)/m.rowStride()
			if index < len(m.page.Items) {
				m.selection[libraryView] = index
				m.focus = 0
				m.dirty = true
			}
		}
	}
}

func (m *model) filterForm() {
	favorite := ""
	if m.query.Favorite != nil {
		favorite = strconv.FormatBool(*m.query.Favorite)
	}
	indexDeleted := ""
	if m.query.IndexDeleted != nil {
		indexDeleted = strconv.FormatBool(*m.query.IndexDeleted)
	}
	languages := strings.Join(m.query.Languages, ",")
	if m.allLanguages {
		languages = "*"
	}
	fields := []field{
		textField("q", m.tr("Поиск", "Search", "Іздеу"), m.query.Q, m.tr("Название, автор, серия, аннотация", "Title, author, series, description", "Атауы, авторы, сериясы, сипаттамасы")),
		textField("languages", m.tr("Языки", "Languages", "Тілдер"), languages, m.tr("Коды через запятую; * — все; пусто — предпочтения", "Comma-separated codes; * for all; leave blank for preferences", "Кодтар үтірмен бөлінеді; * — барлығы; бос қалса — таңдаулы тілдер")),
		textField("formats", m.tr("Форматы", "Formats", "Пішімдер"), strings.Join(m.query.Formats, ","), "fb2,epub,pdf,txt"),
		textField("genres", m.tr("Жанры", "Genres", "Жанрлар"), strings.Join(m.query.Genres, ","), m.tr("Исходные коды жанров через запятую", "Original genre codes separated by commas", "Бастапқы жанр кодтары үтірмен бөлінеді")),
		m.choiceField("status", m.tr("Статус", "Status", "Күйі"), m.query.Status, "", "unread", "reading", "planned", "finished"),
		m.choiceField("favorite", m.tr("Избранное", "Favorite", "Таңдаулы"), favorite, "", "true", "false"),
		m.choiceField("availability", m.tr("Доступность", "Availability", "Қолжетімділік"), m.query.Availability, "", "present", "missing", "offline", "unknown", "remote", "error"),
		m.choiceField("deleted", m.tr("Показывать удалённые INPX", "Show deleted INPX entries", "Жойылған INPX жазбаларын көрсету"), strconv.FormatBool(m.query.IncludeDeleted), "false", "true"),
		m.choiceField("index_deleted", m.tr("Пометка удаления INPX", "INPX deletion flag", "INPX жою белгісі"), indexDeleted, "", "true", "false"),
		textField("source", m.tr("Источник", "Source", "Дереккөз"), m.query.SourceID, m.tr("ID источника; пусто — все", "Source ID; leave blank for all", "Дереккөз ID; бос қалса — барлығы")),
		textField("collection", m.tr("Коллекция", "Collection", "Жинақ"), m.query.CollectionID, m.tr("ID полки; пусто — все", "Shelf ID; leave blank for all", "Сөре ID; бос қалса — барлығы")),
		m.choiceField("sort", m.tr("Сортировка", "Sort", "Сұрыптау"), m.query.Sort, "title", "author", "recent", "progress", "added", "series"),
	}
	fields = append(fields, textField("author", m.tr("Точное имя автора", "Exact author name", "Автордың нақты есімі"), m.query.Author, m.tr("Пусто — все авторы", "Leave blank for all authors", "Бос қалса — барлық авторлар")), textField("series", m.tr("Точное название серии", "Exact series title", "Серияның нақты атауы"), m.query.Series, m.tr("Пусто — все серии", "Leave blank for all series", "Бос қалса — барлық сериялар")))
	m.openForm(m.tr("Комбинированные фильтры", "Combined filters", "Біріктірілген сүзгілер"), fields, func(values map[string]string) error {
		q := catalog.Query{Q: values["q"], Languages: comma(values["languages"]), Formats: comma(values["formats"]), Genres: comma(values["genres"]), Status: values["status"], Availability: values["availability"], IncludeDeleted: values["deleted"] == "true", SourceID: values["source"], CollectionID: values["collection"], Sort: values["sort"], Limit: m.cfg.Library.PageSize}
		q.Author, q.Series = strings.TrimSpace(values["author"]), strings.TrimSpace(values["series"])
		if q.Series == m.query.Series && q.Series != "" {
			q.SeriesAuthor, q.SeriesLanguage = m.query.SeriesAuthor, m.query.SeriesLanguage
		}
		if values["favorite"] != "" {
			v, err := strconv.ParseBool(values["favorite"])
			if err != nil {
				return err
			}
			q.Favorite = &v
		}
		if values["index_deleted"] != "" {
			v, err := strconv.ParseBool(values["index_deleted"])
			if err != nil {
				return err
			}
			q.IndexDeleted = &v
			q.IncludeDeleted = true
		}
		m.allLanguages = strings.TrimSpace(values["languages"]) == "*"
		if m.allLanguages {
			q.Languages = nil
		}
		m.query = q
		m.explicitQuery = false
		m.selection[libraryView] = 0
		m.dialog = nil
		m.show(libraryView)
		return nil
	})
}
func (m *model) metadataForm(record catalog.Record) {
	meta := record.Metadata
	fields := []field{
		textField("title", m.tr("Название", "Title", "Атауы"), meta.Title, m.tr("Название произведения", "Title of the work", "Шығарма атауы")),
		textField("authors", m.tr("Авторы", "Authors", "Авторлар"), strings.Join(meta.Authors, ","), m.tr("Имена через запятую", "Names separated by commas", "Атауларды үтірмен бөліңіз")),
		textField("language", m.tr("Язык", "Language", "Тіл"), meta.Language, m.tr("Код языка, например ru или en", "Language code, e.g. ru or en", "Тіл коды, мысалы ru немесе en")),
		textField("genres", m.tr("Жанры", "Genres", "Жанрлар"), strings.Join(meta.Genres, ","), m.tr("Исходные коды через запятую", "Original codes separated by commas", "Бастапқы кодтарды үтірмен бөліңіз")),
		textField("series", m.tr("Серия", "Series", "Серия"), meta.Series, m.tr("Название цикла", "Series title", "Серия атауы")),
		textField("number", m.tr("Номер в серии", "Series number", "Сериядағы нөмір"), strconv.FormatFloat(meta.SeriesIndex, 'f', -1, 64), m.tr("Допускается дробный номер", "Fractional numbers are allowed", "Бөлшек нөмірлерге рұқсат етіледі")),
		textField("description", m.tr("Аннотация", "Description", "Сипаттама"), meta.Description, m.tr("Enter открывает многострочный редактор", "Enter opens the multiline editor", "Enter көпжолды редакторды ашады")),
		textField("publisher", m.tr("Издатель", "Publisher", "Баспагер"), meta.Publisher, ""),
		textField("year", m.tr("Год", "Year", "Жыл"), meta.Year, ""),
		textField("isbn", "ISBN", meta.ISBN, ""),
	}
	fields[6].multiline = true
	m.openForm(m.tr("Метаданные · ручная правка", "Metadata · edit manually", "Метадеректер · қолмен өңдеу"), fields, func(v map[string]string) error {
		if strings.TrimSpace(v["title"]) == "" {
			return errors.New(m.tr("название не может быть пустым", "the title cannot be empty", "атауы бос болмауы керек"))
		}
		number, e := strconv.ParseFloat(v["number"], 64)
		if e != nil {
			return errors.New(m.tr("номер в серии должен быть числом", "the series number must be a number", "сериядағы нөмір сан болуы керек"))
		}
		meta.Title = v["title"]
		meta.Authors = comma(v["authors"])
		meta.Language = v["language"]
		meta.Genres = comma(v["genres"])
		meta.Series = v["series"]
		meta.SeriesIndex = number
		meta.Description = v["description"]
		meta.Publisher = v["publisher"]
		meta.Year = v["year"]
		meta.ISBN = v["isbn"]
		dlg := m.dialog
		m.mutate(func(ctx context.Context) (any, error) {
			return nil, m.app.Catalog.SetMetadata(ctx, record.ID, meta, true)
		}, func(m *model, _ any, e error) {
			if e != nil {
				m.failure(e)
				return
			}
			if m.dialog == dlg {
				m.dialog = nil
			}
			m.toast(m.tr("Ручные сведения сохранены", "Manual metadata saved", "Қолмен енгізілген метадеректер сақталды"), false)
			m.refreshLibrary()
		})
		return nil
	})
}

func (m *model) collectionForm(existing *catalog.Collection) {
	value := catalog.Collection{}
	if existing != nil {
		value = *existing
	}
	fields := []field{textField("name", m.tr("Название", "Name", "Атауы"), value.Name, ""), textField("description", m.tr("Описание", "Description", "Сипаттама"), value.Description, m.tr("Enter — многострочный редактор", "Enter opens the multiline editor", "Enter көпжолды редакторды ашады")), textField("query", m.tr("Умный запрос", "Smart query", "Ақылды сұрау"), value.Query, m.tr(`Параметры, обычный текст или JSON {"Rules":{…}}; пусто — обычная полка`, `Parameters, plain text or JSON {"Rules":{…}}; blank for a regular shelf`, `Параметрлер, кәдімгі мәтін немесе JSON {"Rules":{…}}; бос қалса — кәдімгі сөре`))}
	fields[1].multiline = true
	fields[2].multiline = true
	m.openForm(m.tr("Коллекция", "Collection", "Жинақ"), fields, func(v map[string]string) error {
		value.Name = v["name"]
		value.Description = v["description"]
		value.Query = strings.TrimSpace(v["query"])
		if value.Query != "" {
			query, e := m.collectionQuery(value.Query, m.cfg.Library.PageSize)
			if e != nil {
				return e
			}
			value.Query = query.Values().Encode()
		}
		dlg := m.dialog
		m.mutate(func(ctx context.Context) (any, error) { return m.app.Catalog.SaveCollection(ctx, value) }, func(m *model, _ any, e error) {
			if e != nil {
				m.failure(e)
				return
			}
			if m.dialog == dlg {
				m.dialog = nil
			}
			m.toast(m.tr("Коллекция сохранена", "Collection saved", "Жинақ сақталды"), false)
			m.refreshCollections()
		})
		return nil
	})
	form := m.dialog
	form.onPreview = func() error { return m.previewCollection(form, &form.fields[2].value) }
}
func (m *model) sourceForm(existing *source.Definition) {
	value := source.Definition{Kind: "auto", Enabled: true, Recursive: true}
	if existing != nil {
		value = *existing
	}
	kind := m.choiceField("kind", m.tr("Тип", "Type", "Түрі"), value.Kind, "auto", "files", "inpx", "opds")
	path := textField("path", m.tr("Локальный путь", "Local path", "Жергілікті жол"), value.Path, m.tr("Папка, ZIP или INPX", "Folder, ZIP or INPX", "Қалта, ZIP немесе INPX"))
	archive := textField("archive_root", m.tr("Папка ZIP", "ZIP folder", "ZIP қалтасы"), value.ArchiveRoot, m.tr("Для INPX; пусто — рядом с INPX", "For INPX; leave blank to use the INPX directory", "INPX үшін; бос қалса, INPX қалтасы пайдаланылады"))
	if existing != nil {
		kind.readonly = true
		if value.Kind != "opds" {
			path.readonly, archive.readonly = true, true
			path.help, archive.help = m.tr("P в разделе источников — перепривязка", "Press P in Sources to relink", "Дереккөздерде қайта байланыстыру үшін P пернесін басыңыз"), m.tr("P в разделе источников — перепривязка", "Press P in Sources to relink", "Дереккөздерде қайта байланыстыру үшін P пернесін басыңыз")
		}
	}
	fields := []field{
		kind,
		textField("name", m.tr("Название", "Name", "Атауы"), value.Name, m.tr("Понятное имя источника", "A descriptive source name", "Дереккөздің түсінікті атауы")),
		path,
		archive,
		textField("url", m.tr("URL OPDS", "OPDS URL", "OPDS URL"), value.URL, m.tr("Только для сетевого источника", "Network sources only", "Тек желілік дереккөз үшін")),
		m.choiceField("enabled", m.tr("Включён", "Enabled", "Қосылған"), strconv.FormatBool(value.Enabled), "true", "false"),
		m.choiceField("recursive", m.tr("Подкаталоги", "Subdirectories", "Ішкі қалталар"), strconv.FormatBool(value.Recursive), "true", "false"),
		m.choiceField("deleted", m.tr("Удалённые INPX", "Deleted INPX entries", "Жойылған INPX жазбалары"), strconv.FormatBool(value.IncludeDeleted), "false", "true"),
		textField("pages", m.tr("Предел OPDS-страниц", "OPDS page limit", "OPDS беттерінің шегі"), strconv.Itoa(value.MaxPages), m.tr("0 — предел по умолчанию; до 1000", "0 uses the default limit; maximum 1000", "0 — әдепкі шек; ең көбі 1000")),
		textField("extensions", m.tr("Форматы", "Formats", "Пішімдер"), strings.Join(value.Extensions, ","), m.tr("Пусто — все поддерживаемые; fb2,epub,pdf,txt", "Leave blank for all supported formats; fb2,epub,pdf,txt", "Бос қалса, барлық қолдау көрсетілетін пішімдер; fb2,epub,pdf,txt")),
	}
	m.openForm(m.tr("Источник коллекции", "Collection source", "Жинақ дереккөзі"), fields, func(v map[string]string) error {
		pages, e := strconv.Atoi(v["pages"])
		if e != nil {
			return e
		}
		value.Kind = v["kind"]
		value.Name = v["name"]
		value.Path = v["path"]
		value.ArchiveRoot = v["archive_root"]
		value.URL = v["url"]
		value.Enabled = v["enabled"] == "true"
		value.Recursive = v["recursive"] == "true"
		value.IncludeDeleted = v["deleted"] == "true"
		value.MaxPages = pages
		value.Extensions = comma(v["extensions"])
		if value.Kind == "opds" && strings.TrimSpace(value.URL) == "" {
			return errors.New(m.tr("укажите URL OPDS", "enter the OPDS URL", "OPDS URL мекенжайын көрсетіңіз"))
		}
		if value.Kind != "opds" && strings.TrimSpace(value.Path) == "" && (value.Kind != "auto" || strings.TrimSpace(value.URL) == "") {
			return errors.New(m.tr("укажите путь источника", "enter the source path", "дереккөз жолын көрсетіңіз"))
		}
		if existing == nil {
			m.previewSourceChange(value, m.dialog, "")
		} else {
			m.saveSourceForm(value, m.dialog)
		}
		return nil
	})
}

func (m *model) scanSource(id string) {
	m.mutate(func(context.Context) (any, error) { return m.app.ScanSource(id) }, func(m *model, _ any, e error) {
		if e != nil {
			m.failure(e)
			return
		}
		m.toast(m.tr("Индексация поставлена в очередь · F7 задачи", "Indexing queued · F7 Tasks", "Индекстеу кезекке қойылды · F7 Тапсырмалар"), false)
		m.refreshJobs()
		m.refreshSources()
	})
}
func (m *model) browse(sourceID, address string, history bool) {
	previous := ""
	if m.feed != nil {
		previous = m.feed.URL
	}
	m.enqueue("opds", func(ctx context.Context) (any, error) { return m.app.BrowseSource(ctx, sourceID, address) }, func(m *model, v any, e error) {
		if e != nil {
			m.failure(e)
			return
		}
		feed := v.(source.Feed)
		if history && previous != "" {
			m.feedHistory = append(m.feedHistory, previous)
		}
		m.feed = &feed
		m.feedSource = sourceID
		m.view = sourcesView
		m.selection[sourcesView] = 0
		m.toast(m.tr("OPDS: Enter раздел · a добавить книгу", "OPDS: Enter opens section · a adds a book", "OPDS: Enter бөлімді ашады · a кітапты қосады"), false)
	})
}
func (m *model) feedBack() {
	if len(m.feedHistory) > 0 {
		last := len(m.feedHistory) - 1
		address := m.feedHistory[last]
		m.feedHistory = m.feedHistory[:last]
		m.browse(m.feedSource, address, false)
	} else {
		m.feed = nil
		m.selection[sourcesView] = 0
		m.dirty = true
	}
}
func (m *model) activateFeed(index int) {
	if m.feed == nil {
		return
	}
	if index < len(m.feed.Entries) {
		m.acquireSelected()
		return
	}
	index -= len(m.feed.Entries)
	if index >= 0 && index < len(m.feed.Links) {
		link := m.feed.Links[index]
		if link.Rel == "search" {
			m.searchOPDS()
		} else {
			m.browse(m.feedSource, link.URL, true)
		}
	}
}
func (m *model) acquireSelected() {
	if m.feed == nil {
		return
	}
	index := m.selection[sourcesView]
	if index >= len(m.feed.Entries) {
		return
	}
	entry := m.feed.Entries[index]
	sourceID := m.feedSource
	if entry.Location.URL == "" {
		m.toast(m.tr("В записи нет поддерживаемого файла книги", "This entry has no supported book file", "Бұл жазбада қолдау көрсетілетін кітап файлы жоқ"), true)
		return
	}
	m.mutate(func(ctx context.Context) (any, error) { return m.app.Acquire(ctx, sourceID, entry) }, func(m *model, value any, e error) {
		if e != nil {
			m.failure(e)
			return
		}
		m.previewImportedBook(value.(service.ImportedBook))
	})
}
func (m *model) searchOPDS() {
	if m.feed == nil {
		return
	}
	sourceID := m.feedSource
	m.openForm(m.tr("Поиск в OPDS", "Search OPDS", "OPDS бойынша іздеу"), []field{textField("q", m.tr("Запрос", "Query", "Сұрау"), "", m.tr("Поиск используется только по явному запросу", "Search is performed only on explicit request", "Іздеу тек нақты сұрау бойынша орындалады"))}, func(v map[string]string) error {
		query := strings.TrimSpace(v["q"])
		if query == "" {
			return errors.New(m.tr("введите запрос", "enter a search query", "іздеу сұрауын енгізіңіз"))
		}
		dlg := m.dialog
		m.enqueue("opds", func(ctx context.Context) (any, error) {
			return m.app.SearchSource(ctx, sourceID, query, "")
		}, func(m *model, v any, e error) {
			if e != nil {
				m.failure(e)
				return
			}
			feed := v.(source.Feed)
			if m.feed != nil {
				m.feedHistory = append(m.feedHistory, m.feed.URL)
			}
			m.feed = &feed
			m.selection[sourcesView] = 0
			if m.dialog == dlg {
				m.dialog = nil
			}
			m.toast(m.tr("Результаты OPDS загружены", "OPDS results loaded", "OPDS нәтижелері жүктелді"), false)
		})
		return nil
	})
}
func (m *model) exportNotesForm() {
	defaultPath := filepath.Join(m.app.DataDir, "exports", "notes-"+time.Now().Format("20060102-150405")+".md")
	fields := []field{
		textField("path", m.tr("Файл", "File", "Файл"), defaultPath, m.tr(".md — Markdown; .json — данные с позициями", ".md — Markdown; .json — data with positions", ".md — Markdown; .json — оқу орны бар деректер")),
		m.choiceField("scope", m.tr("Область", "Scope", "Ауқым"), "all", "all", "current"),
	}
	m.openForm(m.tr("Экспорт заметок и закладок", "Export notes and bookmarks", "Жазбалар мен бетбелгілерді экспорттау"), fields, func(v map[string]string) error {
		filename := strings.TrimSpace(v["path"])
		if filename == "" {
			return errors.New(m.tr("укажите имя файла", "enter a filename", "файл атауын көрсетіңіз"))
		}
		bookID := ""
		if v["scope"] == "current" {
			bookID = m.session.BookID
			if bookID == "" {
				return errors.New(m.tr("сначала откройте книгу", "open a book first", "алдымен кітапты ашыңыз"))
			}
		}
		dlg := m.dialog
		heading := m.tr("# LibreShelf — заметки\n\n", "# LibreShelf — notes\n\n", "# LibreShelf — жазбалар\n\n")
		position := m.tr("Глава %d, блок %d, позиция %.1f%%.\n\n", "Chapter %d, block %d, position %.1f%%.\n\n", "%d-тарау, %d-блок, оқу орны %.1f%%.\n\n")
		tags := m.tr("Теги: %s\n\n", "Tags: %s\n\n", "Тегтер: %s\n\n")
		m.mutate(func(ctx context.Context) (any, error) {
			annotations, e := m.app.Catalog.Annotations(ctx, bookID, "", "")
			if e != nil {
				return nil, e
			}
			var data []byte
			if strings.EqualFold(filepath.Ext(filename), ".json") {
				data, e = json.MarshalIndent(annotations, "", "  ")
			} else {
				var b strings.Builder
				b.WriteString(heading)
				for _, a := range annotations {
					fmt.Fprintf(&b, "## %s — %s\n\n%s\n\n%s\n\n", a.BookTitle, a.Title, a.Position.Quote, a.Text)
					fmt.Fprintf(&b, position, a.Position.Chapter+1, a.Position.Block+1, a.Position.Fraction*100)
					if len(a.Tags) > 0 {
						fmt.Fprintf(&b, tags, strings.Join(a.Tags, ", "))
					}
				}
				data = []byte(b.String())
			}
			if e != nil {
				return nil, e
			}
			if e = ctx.Err(); e != nil {
				return nil, e
			}
			if e = os.MkdirAll(filepath.Dir(filename), 0700); e != nil {
				return nil, e
			}
			file, e := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if e != nil {
				return nil, e
			}
			_, e = file.Write(data)
			if e == nil {
				e = file.Sync()
			}
			closeErr := file.Close()
			if e != nil {
				os.Remove(filename)
				return nil, e
			}
			if closeErr != nil {
				return nil, closeErr
			}
			return len(annotations), nil
		}, func(m *model, v any, e error) {
			if e != nil {
				m.failure(e)
				return
			}
			if m.dialog == dlg {
				m.dialog = nil
			}
			m.toast(m.formatNumbers(m.tr("Экспортировано %d записей: %s", "Exported %d entries: %s", "%d жазба экспортталды: %s"), v.(int), filename), false)
		})
		return nil
	})
}

func (m *model) remoteMetadata(record catalog.Record) {
	m.enqueue("metadata-candidates", func(ctx context.Context) (any, error) { return m.app.MetadataCandidates(ctx, record.ID) }, func(m *model, v any, e error) {
		if e != nil {
			m.failure(e)
			return
		}
		candidates := v.([]metadata.Candidate)
		var items []choice
		for _, c := range candidates {
			candidate := c
			items = append(items, choice{label: m.formatNumbers("%s · %s · %.2f", c.Metadata.Title, c.Provider, c.Confidence), detail: strings.Join(c.Metadata.Authors, ", ") + "\n" + c.SourceURL + "\n" + strings.Join(c.Reasons, "; ") + "\n" + c.Metadata.Description, action: func() {
				m.openForm(m.tr("Применить внешние сведения", "Apply external metadata", "Сыртқы метадеректерді қолдану"), []field{textField("fields", m.tr("Поля", "Fields", "Өрістер"), "description,cover", "title,authors,language,genres,series,description,cover")}, func(v map[string]string) error {
					fields := comma(v["fields"])
					dlg := m.dialog
					m.mutate(func(ctx context.Context) (any, error) {
						return m.app.ApplyMetadata(ctx, record.ID, candidate.ID, fields)
					}, func(m *model, _ any, e error) {
						if e != nil {
							m.failure(e)
							return
						}
						if m.dialog == dlg {
							m.dialog = nil
						}
						m.toast(m.tr("Выбранные сведения применены", "Selected metadata applied", "Таңдалған метадеректер қолданылды"), false)
						m.refreshLibrary()
					})
					return nil
				})
			}})
		}
		m.choices(m.tr("Предложения метаданных", "Metadata suggestions", "Метадеректер ұсыныстары"), m.tr("Источник и основания доступны перед применением; оценка не является вероятностью", "Source and reasons are available before applying; the score is not a probability", "Қолданар алдында дереккөзді және негіздерін көруге болады; баға ықтималдықты білдірмейді"), items)
	})
}
