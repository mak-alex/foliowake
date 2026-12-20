package tui

import (
	"fmt"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"libreshelf/catalog"
	"libreshelf/format"
	"strings"
	"unicode"
)

type rect struct{ x, y, w, h int }
type palette struct {
	base, panel, muted, accent, selected, border, danger, heading tcell.Style
	monochrome                                                    bool
}

var tabNames = [][3]string{
	{"F2 Книги", "F2 Books", "F2 Кітап"},
	{"F3 Ридер", "F3 Read", "F3 Оқу"},
	{"F4 Заметки", "F4 Notes", "F4 Жазба"},
	{"F5 Полки", "F5 Shelves", "F5 Сөре"},
	{"F6 Источн.", "F6 Sources", "F6 Дереккөз"},
	{"F7 Задачи", "F7 Tasks", "F7 Тапсырма"},
	{"F8 Настр.", "F8 Settings", "F8 Баптау"},
}

func (m *model) tabName(i int) string {
	label := tabNames[i]
	return m.tr(label[0], label[1], label[2])
}

func (m *model) colors() palette {
	if m.cfg.Appearance.Theme == "monochrome" || m.cfg.Appearance.Theme == "eink" || m.screen.Colors() <= 2 {
		base := tcell.StyleDefault
		return palette{base: base, panel: base, muted: base, accent: base.Underline(true), selected: base.Reverse(true), border: base, danger: base.Bold(true).Reverse(true), heading: base.Bold(true), monochrome: true}
	}
	bg, fg, panel, muted, border, accent, selected := int32(0x10151c), int32(0xe7edf5), int32(0x171e28), int32(0xa6b3c5), int32(0x324052), int32(0x2f8cff), int32(0x203f66)
	switch m.cfg.Appearance.Theme {
	case "light":
		bg = 0xf1f4f8
		fg = 0x1c2633
		panel = 0xffffff
		muted = 0x566779
		border = 0xc5ced9
		selected = 0xdcecff
	case "gruvbox":
		bg = 0x282828
		fg = 0xebdbb2
		panel = 0x32302f
		muted = 0xbdae93
		border = 0x665c54
		selected = 0x3c4b4a
	case "sepia":
		bg = 0xe7ddc7
		fg = 0x3f3529
		panel = 0xf3ead7
		muted = 0x776753
		border = 0xc3b392
		selected = 0xd3dfda
	}
	if m.cfg.Appearance.Accent == "amber" {
		accent = 0xdca44d
	} else if m.cfg.Appearance.Accent == "green" {
		accent = 0x4bb994
	}
	makeStyle := func(f, b int32) tcell.Style {
		return tcell.StyleDefault.Foreground(tcell.NewHexColor(f)).Background(tcell.NewHexColor(b))
	}
	return palette{base: makeStyle(fg, bg), panel: makeStyle(fg, panel), muted: makeStyle(muted, bg), accent: makeStyle(accent, bg), selected: makeStyle(fg, selected), border: makeStyle(border, bg), danger: makeStyle(0xf07878, bg), heading: makeStyle(fg, bg).Bold(true)}
}
func displayWidth(s string) int { return runewidth.StringWidth(s) }
func cleanLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return '�'
		}
		return r
	}, s)
}
func (m *model) put(x, y, width int, s string, style tcell.Style) {
	sw, sh := m.screen.Size()
	if y < 0 || y >= sh || width <= 0 {
		return
	}
	if x+width > sw {
		width = sw - x
	}
	if x < 0 || width <= 0 {
		return
	}
	s = cleanLine(s)
	lastX := -1
	for _, r := range s {
		cw := runewidth.RuneWidth(r)
		if cw == 0 {
			if lastX >= 0 {
				main, comb, old, _ := m.screen.GetContent(lastX, y)
				comb = append(comb, r)
				m.screen.SetContent(lastX, y, main, comb, old)
			}
			continue
		}
		if cw > width {
			break
		}
		m.screen.SetContent(x, y, r, nil, style)
		lastX = x
		x += cw
		width -= cw
	}
}
func (m *model) fill(r rect, style tcell.Style) {
	w, h := m.screen.Size()
	for y := r.y; y < r.y+r.h && y < h; y++ {
		if y < 0 {
			continue
		}
		for x := r.x; x < r.x+r.w && x < w; x++ {
			if x >= 0 {
				m.screen.SetContent(x, y, ' ', nil, style)
			}
		}
	}
}
func (m *model) rule(x, y, width int, style tcell.Style) {
	if width < 0 {
		return
	}
	m.put(x, y, width, strings.Repeat("─", width), style)
}
func (m *model) box(r rect, title string, active bool) {
	if r.w < 3 || r.h < 3 {
		return
	}
	p := m.colors()
	border := p.border
	if active {
		border = p.accent
	}
	m.fill(r, p.panel)
	m.put(r.x, r.y, 1, "╭", border)
	m.rule(r.x+1, r.y, r.w-2, border)
	m.put(r.x+r.w-1, r.y, 1, "╮", border)
	for y := r.y + 1; y < r.y+r.h-1; y++ {
		m.put(r.x, y, 1, "│", border)
		m.put(r.x+r.w-1, y, 1, "│", border)
	}
	m.put(r.x, r.y+r.h-1, 1, "╰", border)
	m.rule(r.x+1, r.y+r.h-1, r.w-2, border)
	m.put(r.x+r.w-1, r.y+r.h-1, 1, "╯", border)
	if title != "" {
		m.put(r.x+2, r.y, r.w-4, " "+title+" ", border.Bold(true))
	}
}
func truncate(s string, width int) string {
	if width < 1 {
		return ""
	}
	return runewidth.Truncate(cleanLine(s), width, "…")
}
func listStart(selected, rows int) int {
	if rows < 1 {
		rows = 1
	}
	if selected >= rows {
		return selected - rows + 1
	}
	return 0
}
func linesFor(s string, width int) []string {
	if width < 1 {
		return nil
	}
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if line == "" {
			out = append(out, "")
			continue
		}
		runes := []rune(cleanLine(line))
		for len(runes) > 0 {
			count, columns, lastSpace := 0, 0, -1
			for count < len(runes) {
				w := runewidth.RuneWidth(runes[count])
				if columns+w > width && count > 0 {
					break
				}
				columns += w
				if runes[count] == ' ' {
					lastSpace = count
				}
				count++
				if columns >= width {
					break
				}
			}
			if count == 0 {
				count = 1
			}
			if count < len(runes) && lastSpace > 0 {
				count = lastSpace
			}
			out = append(out, string(runes[:count]))
			runes = runes[count:]
			for len(runes) > 0 && runes[0] == ' ' {
				runes = runes[1:]
			}
		}
	}
	return out
}
func (m *model) paragraph(r rect, text string, style tcell.Style, offset int) {
	lines := linesFor(text, r.w)
	for i := 0; i < r.h && i+offset < len(lines); i++ {
		m.put(r.x, r.y+i, r.w, lines[i+offset], style)
	}
}
func (m *model) libraryRects() (rect, rect, rect) {
	w, h := m.screen.Size()
	navWidth := 19
	if w < 90 {
		navWidth = 16
	}
	right := 0
	if w >= 124 {
		right = 33
	}
	main := rect{navWidth + 1, 5, w - navWidth - right - 2, h - 8}
	return rect{1, 5, navWidth - 1, h - 8}, main, rect{w - right, 5, right - 1, h - 8}
}
func (m *model) rowStride() int {
	if m.cfg.Appearance.Density == "compact" {
		return 1
	}
	return 2
}
func (m *model) render() {
	w, h := m.screen.Size()
	p := m.colors()
	m.screen.SetStyle(p.base)
	m.screen.Fill(' ', p.base)
	m.screen.HideCursor()
	if w < 40 || h < 12 {
		m.put(1, 1, w-2, m.tr("LibreShelf · увеличьте окно терминала", "LibreShelf · enlarge the terminal", "LibreShelf · терминал терезесін үлкейтіңіз"), p.heading)
		m.put(1, 3, w-2, m.tr("Рекомендуется 80 × 24 · Ctrl+Q выход", "80 × 24 recommended · Ctrl+Q quit", "80 × 24 ұсынылады · Ctrl+Q шығу"), p.muted)
		m.screen.Show()
		return
	}
	m.put(1, 0, w-2, "▣ LibreShelf", p.accent.Bold(true))
	m.put(16, 0, w-18, m.tr("Локальная библиотека · текстовый интерфейс", "Local library · terminal interface", "Жергілікті кітапхана · терминал интерфейсі"), p.muted)
	x := 1
	for i := range tabNames {
		label := m.tabName(i)
		style := p.muted
		if m.view == view(i) {
			style = p.selected.Bold(true)
		}
		m.put(x, 1, w-x, " "+label+" ", style)
		x += displayWidth(label) + 2
		if x >= w {
			break
		}
	}
	names := viewNames[m.view]
	title := m.tr(names[0], names[1], names[2])
	switch m.view {
	case libraryView:
		count := m.page.Total
		title += m.formatNumbers("  ·  %d %s", count, m.bookCountUnit(count))
		if m.query.Author != "" {
			title += m.tr("  ·  Автор: ", "  ·  Author: ", "  ·  Автор: ") + m.query.Author
		}
		if m.query.Series != "" {
			title += m.tr("  ·  Серия: ", "  ·  Series: ", "  ·  Серия: ") + m.query.Series
		}
		if len(m.marked) > 0 {
			title += m.formatNumbers(m.tr("  ·  Выбрано: %d", "  ·  Selected: %d", "  ·  Таңдалды: %d"), len(m.marked))
		}
		if m.query.Offset > 0 {
			title += m.formatNumbers(m.tr("  ·  с %d", "  ·  from %d", "  ·  %d-ден бастап"), m.query.Offset+1)
		}
	case readerView:
		if m.document != nil {
			title += "  ·  " + m.session.Metadata.Title
		}
	case notesView:
		title += m.formatNumbers("  ·  %d", len(m.notes))
		if m.noteTag != "" {
			title += m.tr("  ·  Тег: ", "  ·  Tag: ", "  ·  Тег: ") + m.noteTag
		}
	case settingsView:
		if m.settingsDirty {
			title += m.tr("  ·  есть несохранённые изменения", "  ·  unsaved changes", "  ·  сақталмаған өзгерістер")
		}
	case sourcesView:
		if m.feed != nil {
			title += "  ·  " + m.feed.Title
		}
	}
	m.put(1, 2, w-2, truncate(title, w-2), p.heading)
	m.renderSearch()
	m.rule(1, 4, w-2, p.border)
	switch m.view {
	case libraryView:
		m.renderLibrary()
	case readerView:
		m.renderReader()
	case notesView:
		m.renderNotes()
	case collectionsView:
		m.renderCollections()
	case sourcesView:
		m.renderSources()
	case jobsView:
		m.renderJobs()
	case settingsView:
		m.renderSettings()
	}
	m.renderFooter()
	if m.dialog != nil {
		m.renderDialog()
	}
	m.screen.Show()
}
func (m *model) renderSearch() {
	w, _ := m.screen.Size()
	p := m.colors()
	label, value := "", ""
	switch m.view {
	case libraryView:
		label = m.tr("/ Поиск книг: ", "/ Search books: ", "/ Кітап іздеу: ")
		value = m.query.Q
	case notesView:
		label = m.tr("/ Поиск заметок: ", "/ Search notes: ", "/ Жазба іздеу: ")
		value = m.noteQuery
	case readerView:
		label = m.tr("/ Поиск в книге: ", "/ Search this book: ", "/ Кітаптан іздеу: ")
		value = m.bookQuery
		if m.document != nil && m.document.Capabilities.FixedLayout && !m.document.Capabilities.Text {
			value = m.tr("Нет текстового слоя · графические страницы доступны в GUI", "No text layer · open page images in the graphical app", "Мәтін қабаты жоқ · беттер графикалық қолданбада қолжетімді")
		}
	case collectionsView:
		label = m.tr("n создать · e изменить · Enter открыть · d удалить", "n create · e edit · Enter open · d delete", "n жасау · e өңдеу · Enter ашу · d жою")
		if len(m.addBooksToCollection) > 0 {
			label = m.formatNumbers(m.tr("Выберите полку · книг: %d · Enter добавить · c отменить", "Choose a shelf · %d books · Enter add · c cancel", "Сөрені таңдаңыз · кітап: %d · Enter қосу · c бас тарту"), len(m.addBooksToCollection))
		}
	case sourcesView:
		label = m.tr("n источник · e изменить · s индексация · Enter открыть OPDS", "n source · e edit · s index · Enter open OPDS", "n дереккөз · e өңдеу · s индекстеу · Enter OPDS ашу")
		if m.feed != nil {
			label = m.tr("OPDS: Enter раздел · a добавить · / поиск · ] следующая · Esc назад", "OPDS: Enter open · a add · / search · ] next · Esc back", "OPDS: Enter ашу · a қосу · / іздеу · ] келесі · Esc артқа")
		}
	case jobsView:
		label = m.tr("p пауза · r продолжить · c отмена · исходники сохраняются", "p pause · r resume · c cancel · originals are kept", "p кідірту · r жалғастыру · c бас тарту · түпнұсқалар сақталады")
	case settingsView:
		label = m.tr("Tab группы/поля · Enter изменить · j JSON группы · J полный JSON · Ctrl+S сохранить", "Tab groups/fields · Enter edit · j group JSON · J full JSON · Ctrl+S save", "Tab топтар/өрістер · Enter өңдеу · j топтың JSON-ы · J толық JSON · Ctrl+S сақтау")
	}
	m.put(1, 3, w-2, label, p.muted)
	if m.searchEditing {
		left := 1 + displayWidth(label)
		m.drawInput(&m.search, rect{left, 3, w - left - 1, 1}, false, true)
	} else if value != "" {
		left := 1 + displayWidth(label)
		m.put(left, 3, w-left-1, truncate(value, w-left-1), p.base)
	}
}
func (m *model) renderLibrary() {
	nav, main, right := m.libraryRects()
	p := m.colors()
	m.box(nav, m.tr("Разделы", "Sections", "Бөлімдер"), m.focus == 1)
	m.box(main, m.tr("Книги", "Books", "Кітаптар"), m.focus == 0)
	labels := []string{m.tr("Все книги", "All books", "Барлық кітап"), m.tr("Читаю", "Reading", "Оқып жүрмін"), m.tr("Планирую", "Planned", "Оқуды жоспарладым"), m.tr("Прочитано", "Finished", "Оқылды"), m.tr("Избранное", "Favorites", "Таңдаулылар"), m.tr("Нет файла", "Missing file", "Файл жоқ"), m.tr("Удалённые INPX", "Deleted INPX", "Жойылған INPX")}
	for i, label := range labels {
		style := p.muted
		if i == m.sidebar && m.focus == 1 {
			style = p.selected.Bold(true)
		}
		if i == 6 && m.query.IncludeDeleted {
			label = "✓ " + label
		}
		m.put(nav.x+1, 7+i, nav.w-2, truncate(label, nav.w-2), style)
	}
	y := 15
	if y < nav.y+nav.h-2 {
		m.put(nav.x+1, y, nav.w-2, m.tr("ЯЗЫКИ", "LANGUAGES", "ТІЛДЕР"), p.muted)
		for i, f := range m.facets.Languages {
			if i >= 4 || y+1+i >= nav.y+nav.h-1 {
				break
			}
			m.put(nav.x+1, y+1+i, nav.w-2, truncate(m.formatNumbers("%s %d", f.Value, f.Count), nav.w-2), p.base)
		}
	}
	rows := (main.h - 3) / m.rowStride()
	start := listStart(m.selection[libraryView], rows)
	if len(m.page.Items) == 0 {
		message := m.tr("Книг пока нет. F6 → n подключает локальный источник.", "No books yet. Press F6, then n to add a local source.", "Кітаптар әзірге жоқ. Жергілікті дереккөзді қосу үшін F6, содан кейін n басыңыз.")
		if m.pending["library"] {
			message = m.tr("Загрузка каталога…", "Loading catalog…", "Каталог жүктеліп жатыр…")
		} else if m.facets.Total > 0 || m.query.Q != "" || len(m.query.Genres) > 0 || len(m.query.Formats) > 0 || len(m.query.Languages) > 0 {
			message = m.tr("Совпадений нет. f открывает фильтры, / меняет запрос.", "No matches. Press f for filters or / to edit your search.", "Сәйкестік жоқ. Сүзгілер үшін f, сұрауды өзгерту үшін / басыңыз.")
		} else if m.pending["facets"] {
			message = m.tr("Получаем сведения о каталоге…", "Loading catalog details…", "Каталог деректері жүктеліп жатыр…")
		}
		m.paragraph(rect{main.x + 2, main.y + 3, main.w - 4, main.h - 5}, message, p.muted, 0)
	}
	for i := start; i < len(m.page.Items) && i < start+rows; i++ {
		record := m.page.Items[i]
		y := 7 + (i-start)*m.rowStride()
		style := p.base
		if i == m.selection[libraryView] {
			style = p.selected
			m.fill(rect{main.x + 1, y, main.w - 2, m.rowStride()}, style)
			m.put(main.x+1, y, 1, "▌", p.accent)
		}
		prefix := "  "
		if record.State.Favorite {
			prefix = "★ "
		}
		if m.marked[record.ID] {
			prefix = "[✓] " + prefix
		} else if len(m.marked) > 0 {
			prefix = "[ ] " + prefix
		}
		suffix := fmt.Sprintf(" %s %s", strings.ToUpper(record.Format), record.Metadata.Language)
		available := main.w - 4 - displayWidth(suffix)
		m.put(main.x+2, y, available, truncate(prefix+record.Metadata.Title, available), style.Bold(i == m.selection[libraryView]))
		m.put(main.x+main.w-2-displayWidth(suffix), y, displayWidth(suffix), suffix, style)
		if m.rowStride() == 2 {
			secondary := strings.Join(record.Metadata.Authors, ", ") + " · " + m.statusName(record.State.Status)
			if record.State.Position.Fraction > 0 {
				secondary += m.formatNumbers(" · %.0f%%", record.State.Position.Fraction*100)
			}
			if record.Availability == "missing" {
				secondary += m.tr(" · нет файла", " · missing file", " · файл жоқ")
			}
			m.put(main.x+3, y+1, main.w-5, truncate(secondary, main.w-5), style.Dim(true))
		}
	}
	if right.w > 0 {
		m.box(right, m.tr("Сведения", "Details", "Мәліметтер"), m.focus == 2)
		if record, ok := m.selectedBook(); ok {
			m.bookDetails(rect{right.x + 2, right.y + 2, right.w - 4, right.h - 3}, record, m.detailOffset)
		}
	}
	if m.inspector || (m.focus == 2 && right.w == 0) {
		r := rect{3, 5, main.w + nav.w - 3, main.h}
		w, _ := m.screen.Size()
		r.w = w - 6
		m.box(r, m.tr("Сведения · Esc назад", "Details · Esc back", "Мәліметтер · Esc артқа"), true)
		if record, ok := m.selectedBook(); ok {
			m.bookDetails(rect{r.x + 2, r.y + 2, r.w - 4, r.h - 3}, record, m.detailOffset)
		}
	}
}
func (m *model) bookDetails(r rect, record catalog.Record, offset int) {
	p := m.colors()
	genres := make([]string, len(record.Metadata.Genres))
	for i, value := range record.Metadata.Genres {
		genres[i] = m.genreLabel(value, "")
	}
	lines := []string{record.Metadata.Title, strings.Join(record.Metadata.Authors, ", "), "", strings.ToUpper(record.Format) + " · " + record.Metadata.Language, m.availabilityName(record.Availability), m.statusName(record.State.Status) + m.formatNumbers(" · %.1f%%", record.State.Position.Fraction*100)}
	lines = append(lines, m.formatNumbers(m.tr("Личная оценка: %d / 5 · v изменить", "Personal rating: %d / 5 · v edit", "Жеке баға: %d / 5 · v өңдеу"), record.State.Rating))
	if record.IndexDeleted {
		lines = append(lines, m.tr("Помечена удалённой в INPX", "Marked deleted in INPX", "INPX ішінде жойылған деп белгіленді"))
	}
	if record.Metadata.Series != "" {
		lines = append(lines, record.Metadata.Series+fmt.Sprintf(" · %g", record.Metadata.SeriesIndex))
	}
	if len(genres) > 0 {
		lines = append(lines, strings.Join(genres, ", "))
	}
	lines = append(lines, "", m.tr("АННОТАЦИЯ", "DESCRIPTION", "СИПАТТАМА"))
	if record.Metadata.Description != "" {
		lines = append(lines, record.Metadata.Description)
	} else {
		lines = append(lines, m.tr("Описание отсутствует. E извлекает встроенные сведения; M ищет предложения при разрешённой сети.", "No description available. E extracts embedded metadata; M looks for suggestions if network access is allowed.", "Сипаттама жоқ. E кірістірілген метадеректерді шығарады; желіге рұқсат берілсе, M ұсыныстарды іздейді."))
	}
	path := record.Location.Path
	if record.Location.Archive != "" {
		path = record.Location.Archive + " → " + record.Location.Member
	}
	if path == "" {
		path = record.Location.URL
	}
	lines = append(lines, "", m.tr("Источник: ", "Source: ", "Дереккөз: ")+record.SourceID, path)
	m.paragraph(r, strings.Join(lines, "\n"), p.base, offset)
}
func (m *model) renderReader() {
	w, h := m.screen.Size()
	m.fitReaderFocus(w)
	p := m.colors()
	if m.document == nil {
		m.paragraph(rect{4, 7, w - 8, h - 11}, m.tr("Откройте книгу из библиотеки клавишей Enter.\nПозиция, заметки и закладки общие для GUI и TUI.", "Press Enter in the library to open a book.\nPosition, notes and bookmarks are shared with the graphical app.", "Кітапханада Enter басып, кітапты ашыңыз.\nОқу орны, жазбалар мен бетбелгілер графикалық қолданбада да қолжетімді."), p.muted, 0)
		return
	}
	area := rect{2, 5, w - 4, h - 8}
	if w >= splitReaderWidth {
		area = rect{29, 5, w - 60, h - 8}
		left := rect{1, 5, 26, h - 8}
		right := rect{w - 29, 5, 28, h - 8}
		m.box(left, m.tr("Оглавление · t", "Contents · t", "Мазмұны · t"), m.focus == 1)
		m.box(right, m.tr("Заметки · B", "Notes · B", "Жазбалар · B"), m.focus == 2)
		start := listStart(m.sidebar, left.h-3)
		for i := start; i < len(m.session.TOC) && i < start+left.h-3; i++ {
			entry := m.session.TOC[i]
			style := p.muted
			if entry.Chapter == m.chapter {
				style = p.accent
			}
			if m.focus == 1 && i == m.sidebar {
				style = p.selected
			}
			m.put(left.x+2, left.y+2+i-start, left.w-4, truncate(strings.Repeat(" ", entry.Level)+entry.Title, left.w-4), style)
		}
		start = listStart(m.selection[readerView], right.h-3)
		for i := start; i < len(m.bookmarks) && i < start+right.h-3; i++ {
			a := m.bookmarks[i]
			style := p.muted
			if m.focus == 2 && i == m.selection[readerView] {
				style = p.selected
			}
			icon := "• "
			if a.Kind == "bookmark" {
				icon = "▸ "
			}
			m.put(right.x+2, right.y+2+i-start, right.w-4, truncate(icon+a.Title, right.w-4), style)
		}
	}
	title := m.formatNumbers(m.tr("Раздел %d / %d", "Section %d / %d", "Бөлім %d / %d"), m.chapter+1, len(m.document.Chapters))
	if m.chapter >= 0 && m.chapter < len(m.document.Chapters) {
		title = m.document.Chapters[m.chapter].Title
	}
	m.box(area, title, m.focus == 0)
	if m.document.Capabilities.FixedLayout && !m.document.Capabilities.Text {
		label := m.tr("PDF без доступного текстового слоя.", "This PDF has no accessible text layer.", "Бұл PDF файлында қолжетімді мәтін қабаты жоқ.")
		if format.IsComic(m.document.Format) {
			label = fmt.Sprintf(m.tr("Комикс %s содержит графические страницы.", "This %s comic contains image pages.", "%s комиксінің беттері сурет түрінде."), strings.ToUpper(m.document.Format))
		}
		hint := m.tr("Для графического просмотра требуется Poppler.", "Viewing page images requires Poppler.", "Бет суреттерін көру үшін Poppler қажет.")
		if m.document.Capabilities.PageRendering {
			hint = m.tr("G — открыть эту страницу в графическом клиенте.", "G — open this page in the graphical app.", "G — бетті графикалық қолданбада ашу.")
		}
		keys := m.tr(", / . меняют физическую страницу. Закладки и заметки доступны.", ", / . turn physical pages. Bookmarks and notes are available.", ", / . файл беттерін ауыстырады. Бетбелгілер мен жазбалар қолжетімді.")
		m.paragraph(rect{area.x + 3, area.y + 3, area.w - 6, area.h - 5}, label+"\n\n"+hint+"\n\n"+keys, p.muted, 0)
	} else if len(m.lines) == 0 && !m.pending["layout"] {
		m.put(area.x+3, area.y+3, area.w-6, m.tr("Раздел не содержит текстовых блоков", "This section has no text blocks", "Бұл бөлімде мәтін блоктары жоқ"), p.muted)
	} else {
		for row := 0; row < area.h-3 && row+m.line < len(m.lines); row++ {
			line := m.lines[row+m.line]
			style := p.base
			for _, annotation := range m.bookmarks {
				if annotation.Kind == "highlight" && annotation.Position.ContentID == m.session.ContentID && annotation.Position.Chapter == m.chapter && annotation.Position.Block == line.block {
					marker := p.accent
					if !p.monochrome {
						color := int32(0x2f8cff)
						switch annotation.Color {
						case "yellow":
							color = 0xe6b563
						case "green":
							color = 0x76c9a3
						case "pink":
							color = 0xdb81b8
						}
						marker = p.base.Foreground(tcell.NewHexColor(color))
					}
					m.put(area.x+1, area.y+2+row, 1, "▎", marker)
					break
				}
			}
			if line.kind == "heading" {
				style = p.heading
			}
			if line.kind == "quote" {
				style = p.muted.Italic(true)
			}
			if m.bookQuery != "" && strings.Contains(strings.ToLower(line.text), strings.ToLower(m.bookQuery)) {
				style = p.selected
			}
			m.put(area.x+2, area.y+2+row, area.w-4, line.text, style)
		}
	}
	pos := m.position()
	position := m.formatNumbers(m.tr("Глава %d/%d · блок %d · %.1f%%", "Chapter %d/%d · block %d · %.1f%%", "Тарау %d/%d · блок %d · %.1f%%"), m.chapter+1, len(m.document.Chapters), pos.Block+1, pos.Fraction*100)
	keys := m.tr("t оглавление · b закладка · n заметка · h выделить блок", "t contents · b bookmark · n note · h highlight block", "t мазмұны · b бетбелгі · n жазба · h блокты белгілеу")
	m.put(2, h-3, w-4, position+"  |  "+keys, p.accent)
}
func (m *model) renderNotes() {
	w, h := m.screen.Size()
	p := m.colors()
	left := rect{1, 5, w - 2, h - 8}
	right := rect{}
	if w >= 110 {
		left.w = w*3/5 - 2
		right = rect{left.w + 2, 5, w - left.w - 3, h - 8}
	}
	m.box(left, m.tr("Заметки, цитаты, закладки", "Notes, quotes and bookmarks", "Жазбалар, дәйексөздер және бетбелгілер"), true)
	rows := (left.h - 3) / 2
	start := listStart(m.selection[notesView], rows)
	for i := start; i < len(m.notes) && i < start+rows; i++ {
		a := m.notes[i]
		style := p.base
		if i == m.selection[notesView] {
			style = p.selected
			m.fill(rect{left.x + 1, 7 + (i-start)*2, left.w - 2, 2}, style)
		}
		label := a.Title + " · " + m.annotationKindLabel(a.Kind)
		if len(a.Tags) > 0 {
			label += " · " + strings.Join(a.Tags, ", ")
		}
		m.put(left.x+2, 7+(i-start)*2, left.w-4, truncate(label, left.w-4), style)
		m.put(left.x+2, 8+(i-start)*2, left.w-4, truncate(a.BookTitle+" · "+a.Text, left.w-4), style.Dim(true))
	}
	if len(m.notes) == 0 {
		message := m.tr("Пока нет записей. В ридере b создаёт закладку, n — заметку.", "No entries yet. In the reader, press b for a bookmark or n for a note.", "Жазбалар әзірге жоқ. Оқу кезінде b бетбелгі, ал n жазба қосады.")
		if m.pending["notes"] {
			message = m.tr("Загрузка заметок…", "Loading notes…", "Жазбалар жүктеліп жатыр…")
		} else if m.noteTag != "" || m.noteQuery != "" || m.noteKind != "" {
			message = m.tr("Записей по выбранным условиям нет.", "No entries match your filters.", "Сүзгілерге сәйкес жазбалар жоқ.")
		}
		keys := m.tr("/ ищет записи · g — отбор по тегу · b — закладки.", "/ searches notes · g filters by tag · b shows bookmarks.", "/ жазбаларды іздеу · g тег бойынша сүзу · b бетбелгілерді көрсету.")
		m.paragraph(rect{left.x + 3, 8, left.w - 6, left.h - 5}, message+"\n"+keys, p.muted, 0)
	}
	if right.w > 0 {
		m.box(right, m.tr("Текст и позиция", "Text and position", "Мәтін және оқу орны"), false)
		i := m.selection[notesView]
		if i < len(m.notes) {
			a := m.notes[i]
			details := a.BookTitle + "\n\n" + a.Position.Quote + "\n\n" + a.Text
			if len(a.Tags) > 0 {
				details += "\n\n" + m.tr("Теги: ", "Tags: ", "Тегтер: ") + strings.Join(a.Tags, ", ")
			}
			position := m.formatNumbers(m.tr("Глава %d · блок %d · %.1f%%", "Chapter %d · block %d · %.1f%%", "Тарау %d · блок %d · %.1f%%"), a.Position.Chapter+1, a.Position.Block+1, a.Position.Fraction*100)
			m.paragraph(rect{right.x + 2, 7, right.w - 4, right.h - 3}, details+"\n\n"+position, p.base, 0)
		}
	}
}
func (m *model) renderCollections() {
	w, h := m.screen.Size()
	p := m.colors()
	r := rect{1, 5, w - 2, h - 8}
	m.box(r, m.tr("Полки и сохранённые запросы", "Shelves and saved searches", "Сөрелер мен сақталған сұраулар"), true)
	rows := (r.h - 3) / 2
	start := listStart(m.selection[collectionsView], rows)
	for i := start; i < len(m.collections) && i < start+rows; i++ {
		c := m.collections[i]
		style := p.base
		if i == m.selection[collectionsView] {
			style = p.selected
			m.fill(rect{r.x + 1, 7 + (i-start)*2, r.w - 2, 2}, style)
		}
		kind := m.formatNumbers("%d %s", c.Count, m.bookCountUnit(c.Count))
		if c.Query != "" {
			kind = m.tr("умная подборка", "smart selection", "ақылды топтама")
		}
		m.put(r.x+2, 7+(i-start)*2, r.w-4, truncate(c.Name+" · "+kind, r.w-4), style.Bold(true))
		m.put(r.x+2, 8+(i-start)*2, r.w-4, truncate(c.Description+" "+c.Query, r.w-4), style.Dim(true))
	}
	if len(m.collections) == 0 {
		m.paragraph(rect{4, 8, w - 8, h - 13}, m.tr("Создайте полку клавишей n.\nПустой запрос означает обычную коллекцию. Текстовый или JSON-запрос создаёт умную подборку.\nВ библиотеке клавиша a добавляет выбранную книгу на обычную полку.", "Press n to create a shelf.\nAn empty query creates a regular collection. A text or JSON query creates a smart selection.\nIn the library, a adds the selected book to a regular shelf.", "Сөре жасау үшін n пернесін басыңыз.\nБос сұрау кәдімгі жинақ жасайды. Мәтіндік немесе JSON сұрауы ақылды топтама жасайды.\nКітапханада a пернесі таңдалған кітапты кәдімгі сөреге қосады."), p.muted, 0)
	}
}
func (m *model) renderSources() {
	w, h := m.screen.Size()
	p := m.colors()
	r := rect{1, 5, w - 2, h - 8}
	title := m.tr("Подключённые источники", "Connected sources", "Қосылған дереккөздер")
	if m.feed != nil {
		title = "OPDS · " + m.feed.Title
	}
	m.box(r, title, true)
	rows := (r.h - 3) / 2
	start := listStart(m.selection[sourcesView], rows)
	count := m.rowCount()
	for i := start; i < count && i < start+rows; i++ {
		heading, detail := "", ""
		if m.feed != nil {
			if i < len(m.feed.Entries) {
				entry := m.feed.Entries[i]
				heading = entry.Metadata.Title
				detail = m.tr("Нет доступного формата", "No available format", "Қолжетімді пішім жоқ")
				if entry.Format != "" {
					heading += " · " + strings.ToUpper(entry.Format)
					detail = strings.Join(entry.Metadata.Authors, ", ") + m.tr(" · a добавить", " · a add", " · a қосу")
				}
			} else {
				link := m.feed.Links[i-len(m.feed.Entries)]
				label := link.Title
				if label == "" {
					label = map[string]string{"search": m.tr("Поиск", "Search", "Іздеу"), "start": m.tr("Начало каталога", "Catalog home", "Каталогтың басы"), "next": m.tr("Следующая страница", "Next page", "Келесі бет"), "previous": m.tr("Предыдущая страница", "Previous page", "Алдыңғы бет"), "prev": m.tr("Предыдущая страница", "Previous page", "Алдыңғы бет"), "up": m.tr("На уровень выше", "Up one level", "Бір деңгей жоғары")}[link.Rel]
				}
				if label == "" {
					label = m.tr("Открыть раздел", "Open section", "Бөлімді ашу")
				}
				heading = "› " + label
				detail = link.Description
			}
		} else {
			s := m.sources[i]
			heading = s.Name + " · " + s.Kind
			if !s.Enabled {
				heading += m.tr(" · выключен", " · disabled", " · өшірілген")
			}
			detail = s.Path
			if s.Kind == "opds" {
				detail = s.URL
			}
			health := map[string]string{
				"online":   m.tr("доступен", "online", "қолжетімді"),
				"offline":  m.tr("недоступен", "offline", "қолжетімсіз"),
				"scanning": m.tr("индексация", "scanning", "индекстеу"),
				"unknown":  m.tr("не проверен", "not checked", "тексерілмеген"),
			}[m.health[s.ID]]
			if health == "" {
				health = m.health[s.ID]
			}
			detail += " · " + health
		}
		style := p.base
		if i == m.selection[sourcesView] {
			style = p.selected
			m.fill(rect{r.x + 1, 7 + (i-start)*2, r.w - 2, 2}, style)
		}
		m.put(r.x+2, 7+(i-start)*2, r.w-4, truncate(heading, r.w-4), style.Bold(true))
		m.put(r.x+2, 8+(i-start)*2, r.w-4, truncate(detail, r.w-4), style.Dim(true))
	}
	if count == 0 {
		m.paragraph(rect{4, 8, w - 8, h - 13}, m.tr("n — подключить папку, ZIP, INPX или OPDS.\nЛокальная библиотека работает без сети.\nДля INPX задаются путь индекса и папка ZIP; отметка удаления независима от наличия файла.", "n — connect a folder, ZIP, INPX or OPDS.\nThe local library works without a connection.\nFor INPX, specify the index path and ZIP folder; the deletion flag is independent of file availability.", "n — қалта, ZIP, INPX немесе OPDS қосу.\nЖергілікті кітапхана желісіз жұмыс істейді.\nINPX үшін индекс жолы мен ZIP қалтасы көрсетіледі; жою белгісі файлдың қолжетімділігіне тәуелді емес."), p.muted, 0)
	}
}
func (m *model) renderJobs() {
	w, h := m.screen.Size()
	p := m.colors()
	r := rect{1, 5, w - 2, h - 8}
	m.box(r, m.tr("Фоновая обработка", "Background tasks", "Фондық тапсырмалар"), true)
	rows := (r.h - 3) / 3
	start := listStart(m.selection[jobsView], rows)
	for i := start; i < len(m.jobList) && i < start+rows; i++ {
		j := m.jobList[i]
		style := p.base
		if i == m.selection[jobsView] {
			style = p.selected
			m.fill(rect{r.x + 1, 7 + (i-start)*3, r.w - 2, 3}, style)
		}
		progress := m.formatNumbers(m.tr("%d обработано", "%d processed", "%d өңделді"), j.Processed)
		if j.Total > 0 {
			progress = m.formatNumbers("%d / %d · %.1f%%", j.Processed, j.Total, float64(j.Processed)*100/float64(j.Total))
		}
		m.put(r.x+2, 7+(i-start)*3, r.w-4, truncate(m.jobTitle(j)+" · "+m.jobState(j.State), r.w-4), style.Bold(true))
		m.put(r.x+2, 8+(i-start)*3, r.w-4, truncate(m.jobPhase(j.Phase)+" · "+progress, r.w-4), style)
		message := m.jobMessage(j)
		if j.Error != "" {
			message = j.Error
		}
		m.put(r.x+2, 9+(i-start)*3, r.w-4, truncate(message, r.w-4), style.Dim(true))
	}
	if len(m.jobList) == 0 {
		m.put(4, 8, w-8, m.tr("Задач пока нет. F6 → s запускает проверку источника.", "No tasks yet. F6 → s starts a source scan.", "Тапсырмалар әлі жоқ. F6 → s дереккөзді тексеруді бастайды."), p.muted)
	}
}
func (m *model) jobState(state string) string {
	switch state {
	case "queued":
		return m.tr("В очереди", "Queued", "Кезекте")
	case "running":
		return m.tr("Выполняется", "Running", "Орындалуда")
	case "paused":
		return m.tr("Приостановлено", "Paused", "Кідіртілген")
	case "cancelled":
		return m.tr("Отменено", "Cancelled", "Тоқтатылған")
	case "completed":
		return m.tr("Завершено", "Completed", "Аяқталған")
	case "failed":
		return m.tr("Ошибка", "Failed", "Қате")
	}
	return state
}
func (m *model) renderSettings() {
	w, h := m.screen.Size()
	p := m.colors()
	groups := m.settingsSchema()
	if m.group >= len(groups) {
		m.group = 0
	}
	leftWidth := 24
	if w < 90 {
		leftWidth = 20
	}
	left := rect{1, 5, leftWidth, h - 8}
	right := rect{leftWidth + 2, 5, w - leftWidth - 3, h - 8}
	m.box(left, m.tr("Группы", "Groups", "Топтар"), !m.settingsFocus)
	m.box(right, groups[m.group].Title, m.settingsFocus)
	for i, g := range groups {
		if 7+i >= h-4 {
			break
		}
		style := p.muted
		if i == m.group {
			style = p.selected.Bold(true)
		}
		m.put(left.x+2, 7+i, left.w-4, truncate(g.Title, left.w-4), style)
	}
	fields := groups[m.group].Fields
	rows := (right.h - 5) / 2
	if rows < 1 {
		rows = 1
	}
	start := listStart(m.setting, rows)
	for i := start; i < len(fields) && i < start+rows; i++ {
		f := fields[i]
		value := settingString(m.settings, f)
		if f.Type == "select" {
			value = m.settingOption(value)
		}
		if f.Type == "password" && value != "" {
			value = "••••••••"
		}
		style := p.base
		if i == m.setting && m.settingsFocus {
			style = p.selected
			m.fill(rect{right.x + 1, 7 + (i-start)*2, right.w - 2, 2}, style)
		}
		label := f.Label
		if f.Restart {
			label += " ↻"
		}
		m.put(right.x+2, 7+(i-start)*2, right.w-4, truncate(label, right.w-4), style.Bold(true))
		m.put(right.x+3, 8+(i-start)*2, right.w-5, truncate(value, right.w-5), style.Dim(true))
	}
	if m.setting < len(fields) {
		f := fields[m.setting]
		m.put(right.x+2, h-5, right.w-4, truncate(f.Path+" · "+f.Description, right.w-4), p.muted)
	}
}
func (m *model) renderFooter() {
	w, h := m.screen.Size()
	p := m.colors()
	help := m.tr("F1 справка · Ctrl+K команды · Ctrl+Q выход", "F1 help · Ctrl+K commands · Ctrl+Q quit", "F1 анықтама · Ctrl+K пәрмендер · Ctrl+Q шығу")
	switch m.view {
	case libraryView:
		help = m.tr("Enter читать · f фильтры · Ctrl+F по текстам · B действия · X экспорт · F1", "Enter read · f filters · Ctrl+F full-text · B actions · X export · F1", "Enter оқу · f сүзгілер · Ctrl+F мәтіннен іздеу · B әрекет · X экспорт · F1")
	case readerView:
		help = m.tr("↑↓ текст · / поиск · b/n запись · h выделение · X экспорт · Esc библиотека", "↑↓ scroll · / search · b/n bookmark/note · h highlight · X export · Esc library", "↑↓ айналдыру · / іздеу · b/n бетбелгі/жазба · h белгілеу · X экспорт · Esc кітапхана")
		if m.session.Metadata.Series != "" {
			help = m.tr("↑↓ текст · / поиск · N следующая книга серии · b/n запись · Esc библиотека", "↑↓ scroll · / search · N next in series · b/n bookmark/note · Esc library", "↑↓ айналдыру · / іздеу · N сериядағы келесі кітап · b/n жазба · Esc кітапхана")
		}
		if m.annotationReview != "" {
			help = m.tr("Нужно проверить место · R — привязать заметку к текущему месту", "Check the location · R attaches the note here", "Оқу орнын тексеріңіз · R жазбаны осы орынға байланыстырады")
		}
	case notesView:
		help = m.tr("Enter к книге · e правка · t теги · g отбор · b закладки · d удалить · x экспорт", "Enter open book · e edit · t tags · g filter · b bookmarks · d delete · x export", "Enter кітапты ашу · e өңдеу · t тегтер · g сүзу · b бетбелгі · d жою · x экспорт")
	case collectionsView:
		help = m.tr("n создать · e изменить · d удалить · Enter открыть · F1", "n create · e edit · d delete · Enter open · F1", "n жасау · e өңдеу · d жою · Enter ашу · F1")
	case sourcesView:
		help = m.tr("n добавить · e правка · P перепривязать · s каталог · T индекс текста", "n add · e edit · P relink · s catalog · T text index", "n қосу · e өңдеу · P қайта байланыстыру · s каталог · T мәтін индексі")
		if m.feed != nil {
			help = m.tr("a добавить книгу · / поиск OPDS · ] следующая страница · Esc назад", "a add book · / search OPDS · ] next page · Esc back", "a кітап қосу · / OPDS іздеу · ] келесі бет · Esc артқа")
		}
	case jobsView:
		help = m.tr("p пауза · r продолжить · c отмена · Ctrl+Q выход", "p pause · r resume · c cancel · Ctrl+Q quit", "p кідірту · r жалғастыру · c бас тарту · Ctrl+Q шығу")
	case settingsView:
		help = m.tr("Tab область · Enter изменить · j/J JSON · Ctrl+S сохранить · F1", "Tab focus · Enter edit · j/J JSON · Ctrl+S save · F1", "Tab аймақ · Enter өңдеу · j/J JSON · Ctrl+S сақтау · F1")
	}
	m.put(1, h-2, w-2, truncate(help, w-2), p.muted)
	status := m.status
	style := p.accent
	if m.statusError {
		style = p.danger
	}
	if status == "" {
		if len(m.pending) > 0 {
			status = m.tr("● Фоновая обработка…", "● Working in the background…", "● Өңдеу фондық режимде жүріп жатыр…")
		} else {
			status = m.tr("Готово · оригиналы книг не изменяются", "Ready · original books are kept intact", "Дайын · кітаптардың түпнұсқалары сақталады")
		}
	}
	m.put(1, h-1, w-2, truncate(status, w-2), style)
}
func (m *model) drawInput(value *input, r rect, secret, focused bool) {
	p := m.colors()
	style := p.panel
	if focused {
		style = p.selected
	}
	if value.all {
		style = style.Reverse(true)
	}
	m.fill(r, style)
	text := string(value.runes)
	cursor := displayWidth(string(value.runes[:value.cursor]))
	if secret {
		text = strings.Repeat("•", len(value.runes))
		cursor = value.cursor
	}
	if cursor < value.left {
		value.left = cursor
	}
	if cursor >= value.left+r.w {
		value.left = cursor - r.w + 1
	}
	if value.left < 0 {
		value.left = 0
	}
	visible := dropColumns(text, value.left)
	m.put(r.x, r.y, r.w, visible, style)
	if focused && r.w > 0 {
		m.screen.ShowCursor(r.x+cursor-value.left, r.y)
	}
}
func dropColumns(s string, columns int) string {
	r := []rune(s)
	index, width := 0, 0
	for index < len(r) && width < columns {
		width += runewidth.RuneWidth(r[index])
		index++
	}
	return string(r[index:])
}
func (m *model) renderDialog() {
	w, h := m.screen.Size()
	p := m.colors()
	d := m.dialog
	width := w - 8
	if width > 110 {
		width = 110
	}
	height := h - 6
	if height < 8 {
		height = 8
	}
	r := rect{(w - width) / 2, (h - height) / 2, width, height}
	m.box(r, d.title, true)
	body := rect{r.x + 2, r.y + 2, r.w - 4, r.h - 5}
	switch d.kind {
	case "form":
		rows := body.h / 2
		if rows < 1 {
			rows = 1
		}
		start := listStart(d.index, rows)
		for i := start; i < len(d.fields) && i < start+rows; i++ {
			f := &d.fields[i]
			y := body.y + (i-start)*2
			style := p.muted
			if i == d.index {
				style = p.accent
			}
			label := f.label
			if f.multiline {
				label += m.tr(" · Enter разворачивает", " · Enter expands", " · Enter кеңейтеді")
			}
			m.put(body.x, y, body.w, label, style)
			m.drawInput(&f.value, rect{body.x, y + 1, body.w, 1}, f.secret, i == d.index)
		}
		if d.index < len(d.fields) {
			m.put(body.x, r.y+r.h-3, body.w, truncate(d.fields[d.index].help, body.w), p.muted)
		}
	case "editor":
		lines := strings.Split(string(d.editor.runes), "\n")
		cursorRow, cursorCol := 0, 0
		for i, rune := range d.editor.runes {
			if i == d.editor.cursor {
				break
			}
			if rune == '\n' {
				cursorRow++
				cursorCol = 0
			} else {
				cursorCol += runewidth.RuneWidth(rune)
			}
		}
		if cursorRow < d.editor.top {
			d.editor.top = cursorRow
		}
		if cursorRow >= d.editor.top+body.h {
			d.editor.top = cursorRow - body.h + 1
		}
		if cursorCol < d.editor.left {
			d.editor.left = cursorCol
		}
		if cursorCol >= d.editor.left+body.w-5 {
			d.editor.left = cursorCol - (body.w - 5) + 1
		}
		if d.editor.left < 0 {
			d.editor.left = 0
		}
		for i := 0; i < body.h && i+d.editor.top < len(lines); i++ {
			row := i + d.editor.top
			m.put(body.x, body.y+i, 4, fmt.Sprintf("%3d", row+1), p.muted)
			style := p.base
			if d.editor.all {
				style = p.selected
			}
			m.put(body.x+5, body.y+i, body.w-5, dropColumns(lines[row], d.editor.left), style)
		}
		m.screen.ShowCursor(body.x+5+cursorCol-d.editor.left, body.y+cursorRow-d.editor.top)
		m.put(body.x, r.y+r.h-3, body.w, truncate(d.help, body.w), p.muted)
	case "choices":
		rows := body.h - 4
		if rows < 1 {
			rows = 1
		}
		start := listStart(d.index, rows)
		for i := start; i < len(d.choices) && i < start+rows; i++ {
			style := p.base
			if i == d.index {
				style = p.selected
				m.fill(rect{body.x, body.y + i - start, body.w, 1}, style)
			}
			m.put(body.x, body.y+i-start, body.w, truncate(d.choices[i].label, body.w), style)
		}
		if d.index < len(d.choices) {
			m.paragraph(rect{body.x, body.y + rows + 1, body.w, 3}, d.choices[d.index].detail, p.muted, 0)
		}
		if len(d.choices) == 0 {
			m.put(body.x, body.y, body.w, m.tr("Список пуст", "No entries", "Тізім бос"), p.muted)
		}
		m.put(body.x, r.y+r.h-3, body.w, truncate(d.help+m.tr(" · i сведения", " · i details", " · i мәліметтер"), body.w), p.muted)
	case "confirm":
		m.paragraph(body, d.help, p.base, 0)
		no, yes := p.selected, p.base
		if d.accepted {
			no, yes = p.base, p.selected
		}
		m.put(body.x, r.y+r.h-4, 14, m.tr("  Отмена  ", "  Cancel  ", "  Бас тарту  "), no)
		m.put(body.x+16, r.y+r.h-4, 22, m.tr("  Подтвердить  ", "  Confirm  ", "  Растау  "), yes)
	case "help":
		m.paragraph(body, d.help, p.base, d.index)
	}
	bottom := m.tr("Ctrl+S сохранить · Tab поле · Esc отменить", "Ctrl+S save · Tab field · Esc cancel", "Ctrl+S сақтау · Tab өріс · Esc бас тарту")
	if d.onPreview != nil {
		bottom = m.tr("Ctrl+P предпросмотр · ", "Ctrl+P preview · ", "Ctrl+P алдын ала қарау · ") + bottom
	}
	if d.kind == "choices" {
		bottom = m.tr("↑↓ выбрать · Enter открыть · i сведения · Esc назад", "↑↓ select · Enter open · i details · Esc back", "↑↓ таңдау · Enter ашу · i мәліметтер · Esc артқа")
	}
	if d.kind == "confirm" {
		bottom = m.tr("←/→ выбор · Enter · Esc отмена", "←/→ select · Enter · Esc cancel", "←/→ таңдау · Enter · Esc бас тарту")
	}
	if d.kind == "help" {
		bottom = m.tr("↑↓ / PgUp/PgDn прокрутка · Enter/Esc назад", "↑↓ / PgUp/PgDn scroll · Enter/Esc back", "↑↓ / PgUp/PgDn айналдыру · Enter/Esc артқа")
	}
	if d.err != "" {
		bottom = d.err
		m.put(body.x, r.y+r.h-2, body.w, truncate(bottom, body.w), p.danger)
	} else {
		m.put(body.x, r.y+r.h-2, body.w, truncate(bottom, body.w), p.accent)
	}
}

func (m *model) bookCountUnit(count int64) string {
	english := "books"
	if count == 1 {
		english = "book"
	}
	return m.tr(plural(count, "книга", "книги", "книг"), english, "кітап")
}

func plural(n int64, one, few, many string) string {
	if n < 0 {
		n = -n
	}
	if n%100 >= 11 && n%100 <= 14 {
		return many
	}
	switch n % 10 {
	case 1:
		return one
	case 2, 3, 4:
		return few
	default:
		return many
	}
}
