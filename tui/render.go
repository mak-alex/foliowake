package tui

import (
	"fmt"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/format"
	"strings"
	"unicode"
)

type rect struct{ x, y, w, h int }
type palette struct {
	base, panel, muted, accent, selected, border, danger, heading tcell.Style
	monochrome                                                    bool
}

var tabNames = []string{"F2 Книги", "F3 Ридер", "F4 Заметки", "F5 Полки", "F6 Источн.", "F7 Задачи", "F8 Настр."}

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
		m.put(1, 1, w-2, "LibreShelf · увеличьте окно терминала", p.heading)
		m.put(1, 3, w-2, "Рекомендуется 80 × 24 · Ctrl+Q выход", p.muted)
		m.screen.Show()
		return
	}
	m.put(1, 0, w-2, "▣ LibreShelf", p.accent.Bold(true))
	m.put(16, 0, w-18, "Локальная библиотека · текстовый интерфейс", p.muted)
	x := 1
	for i, label := range tabNames {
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
	title := viewNames[m.view]
	switch m.view {
	case libraryView:
		title += fmt.Sprintf("  ·  %d %s", m.page.Total, plural(m.page.Total, "книга", "книги", "книг"))
		if m.query.Author != "" {
			title += "  ·  Автор: " + m.query.Author
		}
		if m.query.Series != "" {
			title += "  ·  Серия: " + m.query.Series
		}
		if len(m.marked) > 0 {
			title += fmt.Sprintf("  ·  Выбрано: %d", len(m.marked))
		}
		if m.query.Offset > 0 {
			title += fmt.Sprintf("  ·  с %d", m.query.Offset+1)
		}
	case readerView:
		if m.document != nil {
			title += "  ·  " + m.session.Metadata.Title
		}
	case notesView:
		title += fmt.Sprintf("  ·  %d", len(m.notes))
		if m.noteTag != "" {
			title += "  ·  Тег: " + m.noteTag
		}
	case settingsView:
		if m.settingsDirty {
			title += "  ·  есть несохранённые изменения"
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
		label = "/ Поиск книг: "
		value = m.query.Q
	case notesView:
		label = "/ Поиск заметок: "
		value = m.noteQuery
	case readerView:
		label = "/ Поиск в книге: "
		value = m.bookQuery
		if m.document != nil && m.document.Capabilities.FixedLayout && !m.document.Capabilities.Text {
			value = "Нет текстового слоя · графические страницы доступны в GUI"
		}
	case collectionsView:
		label = "n создать · e изменить · Enter открыть · d удалить"
		if len(m.addBooksToCollection) > 0 {
			label = fmt.Sprintf("Выберите полку · книг: %d · Enter добавить · c отменить", len(m.addBooksToCollection))
		}
	case sourcesView:
		label = "n источник · e изменить · s индексация · Enter открыть OPDS"
		if m.feed != nil {
			label = "OPDS: Enter раздел · a добавить · / поиск · ] следующая · Esc назад"
		}
	case jobsView:
		label = "p пауза · r продолжить · c отмена · исходники сохраняются"
	case settingsView:
		label = "Tab группы/поля · Enter изменить · j JSON группы · J полный JSON · Ctrl+S сохранить"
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
	m.box(nav, "Разделы", m.focus == 1)
	m.box(main, "Книги", m.focus == 0)
	labels := []string{"Все книги", "Читаю", "Планирую", "Прочитано", "Избранное", "Нет файла", "Удалённые INPX"}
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
		m.put(nav.x+1, y, nav.w-2, "ЯЗЫКИ", p.muted)
		for i, f := range m.facets.Languages {
			if i >= 4 || y+1+i >= nav.y+nav.h-1 {
				break
			}
			m.put(nav.x+1, y+1+i, nav.w-2, truncate(fmt.Sprintf("%s %d", f.Value, f.Count), nav.w-2), p.base)
		}
	}
	rows := (main.h - 3) / m.rowStride()
	start := listStart(m.selection[libraryView], rows)
	if len(m.page.Items) == 0 {
		message := "Книг пока нет. F6 → n подключает локальный источник."
		if m.pending["library"] {
			message = "Загрузка каталога…"
		} else if m.facets.Total > 0 || m.query.Q != "" || len(m.query.Genres) > 0 || len(m.query.Formats) > 0 || len(m.query.Languages) > 0 {
			message = "Совпадений нет. f открывает фильтры, / меняет запрос."
		} else if m.pending["facets"] {
			message = "Получаем сведения о каталоге…"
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
			secondary := strings.Join(record.Metadata.Authors, ", ") + " · " + statusName(record.State.Status)
			if record.State.Position.Fraction > 0 {
				secondary += fmt.Sprintf(" · %.0f%%", record.State.Position.Fraction*100)
			}
			if record.Availability == "missing" {
				secondary += " · нет файла"
			}
			m.put(main.x+3, y+1, main.w-5, truncate(secondary, main.w-5), style.Dim(true))
		}
	}
	if right.w > 0 {
		m.box(right, "Сведения", m.focus == 2)
		if record, ok := m.selectedBook(); ok {
			m.bookDetails(rect{right.x + 2, right.y + 2, right.w - 4, right.h - 3}, record, m.detailOffset)
		}
	}
	if m.inspector || (m.focus == 2 && right.w == 0) {
		r := rect{3, 5, main.w + nav.w - 3, main.h}
		w, _ := m.screen.Size()
		r.w = w - 6
		m.box(r, "Сведения · Esc назад", true)
		if record, ok := m.selectedBook(); ok {
			m.bookDetails(rect{r.x + 2, r.y + 2, r.w - 4, r.h - 3}, record, m.detailOffset)
		}
	}
}
func (m *model) bookDetails(r rect, record catalog.Record, offset int) {
	p := m.colors()
	genres := make([]string, len(record.Metadata.Genres))
	for i, value := range record.Metadata.Genres {
		genres[i] = m.cfg.Library.GenreLabel(value)
	}
	lines := []string{record.Metadata.Title, strings.Join(record.Metadata.Authors, ", "), "", strings.ToUpper(record.Format) + " · " + record.Metadata.Language, availabilityName(record.Availability), statusName(record.State.Status) + fmt.Sprintf(" · %.1f%%", record.State.Position.Fraction*100)}
	lines = append(lines, fmt.Sprintf("Личная оценка: %d / 5 · v изменить", record.State.Rating))
	if record.IndexDeleted {
		lines = append(lines, "Помечена удалённой в INPX")
	}
	if record.Metadata.Series != "" {
		lines = append(lines, record.Metadata.Series+fmt.Sprintf(" · %g", record.Metadata.SeriesIndex))
	}
	if len(genres) > 0 {
		lines = append(lines, strings.Join(genres, ", "))
	}
	lines = append(lines, "", "АННОТАЦИЯ")
	if record.Metadata.Description != "" {
		lines = append(lines, record.Metadata.Description)
	} else {
		lines = append(lines, "Описание отсутствует. E извлекает встроенные сведения; M ищет предложения при разрешённой сети.")
	}
	path := record.Location.Path
	if record.Location.Archive != "" {
		path = record.Location.Archive + " → " + record.Location.Member
	}
	if path == "" {
		path = record.Location.URL
	}
	lines = append(lines, "", "Источник: "+record.SourceID, path)
	m.paragraph(r, strings.Join(lines, "\n"), p.base, offset)
}
func (m *model) renderReader() {
	w, h := m.screen.Size()
	m.fitReaderFocus(w)
	p := m.colors()
	if m.document == nil {
		m.paragraph(rect{4, 7, w - 8, h - 11}, "Откройте книгу из библиотеки клавишей Enter.\nПозиция, заметки и закладки общие для GUI и TUI.", p.muted, 0)
		return
	}
	area := rect{2, 5, w - 4, h - 8}
	if w >= splitReaderWidth {
		area = rect{29, 5, w - 60, h - 8}
		left := rect{1, 5, 26, h - 8}
		right := rect{w - 29, 5, 28, h - 8}
		m.box(left, "Оглавление · t", m.focus == 1)
		m.box(right, "Заметки · B", m.focus == 2)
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
	title := fmt.Sprintf("Раздел %d / %d", m.chapter+1, len(m.document.Chapters))
	if m.chapter >= 0 && m.chapter < len(m.document.Chapters) {
		title = m.document.Chapters[m.chapter].Title
	}
	m.box(area, title, m.focus == 0)
	if m.document.Capabilities.FixedLayout && !m.document.Capabilities.Text {
		label := "PDF без доступного текстового слоя."
		if format.IsComic(m.document.Format) {
			label = "Комикс " + strings.ToUpper(m.document.Format) + " содержит графические страницы."
		}
		hint := "Для графического просмотра требуется Poppler."
		if m.document.Capabilities.PageRendering {
			hint = "G — открыть эту страницу в графическом клиенте."
		}
		m.paragraph(rect{area.x + 3, area.y + 3, area.w - 6, area.h - 5}, label+"\n\n"+hint+"\n\n, / . меняют физическую страницу. Закладки и заметки доступны.", p.muted, 0)
	} else if len(m.lines) == 0 && !m.pending["layout"] {
		m.put(area.x+3, area.y+3, area.w-6, "Раздел не содержит текстовых блоков", p.muted)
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
	m.put(2, h-3, w-4, fmt.Sprintf("Глава %d/%d · блок %d · %.1f%%  |  t оглавление · b закладка · n заметка · h выделить блок", m.chapter+1, len(m.document.Chapters), pos.Block+1, pos.Fraction*100), p.accent)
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
	m.box(left, "Заметки, цитаты, закладки", true)
	rows := (left.h - 3) / 2
	start := listStart(m.selection[notesView], rows)
	for i := start; i < len(m.notes) && i < start+rows; i++ {
		a := m.notes[i]
		style := p.base
		if i == m.selection[notesView] {
			style = p.selected
			m.fill(rect{left.x + 1, 7 + (i-start)*2, left.w - 2, 2}, style)
		}
		label := a.Title + " · " + a.Kind
		if len(a.Tags) > 0 {
			label += " · " + strings.Join(a.Tags, ", ")
		}
		m.put(left.x+2, 7+(i-start)*2, left.w-4, truncate(label, left.w-4), style)
		m.put(left.x+2, 8+(i-start)*2, left.w-4, truncate(a.BookTitle+" · "+a.Text, left.w-4), style.Dim(true))
	}
	if len(m.notes) == 0 {
		message := "Пока нет записей. В ридере b создаёт закладку, n — заметку."
		if m.pending["notes"] {
			message = "Загрузка заметок…"
		} else if m.noteTag != "" || m.noteQuery != "" || m.noteKind != "" {
			message = "Записей по выбранным условиям нет."
		}
		m.paragraph(rect{left.x + 3, 8, left.w - 6, left.h - 5}, message+"\n/ ищет записи · g — отбор по тегу · b — закладки.", p.muted, 0)
	}
	if right.w > 0 {
		m.box(right, "Текст и позиция", false)
		i := m.selection[notesView]
		if i < len(m.notes) {
			a := m.notes[i]
			details := a.BookTitle + "\n\n" + a.Position.Quote + "\n\n" + a.Text
			if len(a.Tags) > 0 {
				details += "\n\nТеги: " + strings.Join(a.Tags, ", ")
			}
			m.paragraph(rect{right.x + 2, 7, right.w - 4, right.h - 3}, details+fmt.Sprintf("\n\nГлава %d · блок %d · %.1f%%", a.Position.Chapter+1, a.Position.Block+1, a.Position.Fraction*100), p.base, 0)
		}
	}
}
func (m *model) renderCollections() {
	w, h := m.screen.Size()
	p := m.colors()
	r := rect{1, 5, w - 2, h - 8}
	m.box(r, "Полки и сохранённые запросы", true)
	rows := (r.h - 3) / 2
	start := listStart(m.selection[collectionsView], rows)
	for i := start; i < len(m.collections) && i < start+rows; i++ {
		c := m.collections[i]
		style := p.base
		if i == m.selection[collectionsView] {
			style = p.selected
			m.fill(rect{r.x + 1, 7 + (i-start)*2, r.w - 2, 2}, style)
		}
		kind := fmt.Sprintf("%d книг", c.Count)
		if c.Query != "" {
			kind = "умная подборка"
		}
		m.put(r.x+2, 7+(i-start)*2, r.w-4, truncate(c.Name+" · "+kind, r.w-4), style.Bold(true))
		m.put(r.x+2, 8+(i-start)*2, r.w-4, truncate(c.Description+" "+c.Query, r.w-4), style.Dim(true))
	}
	if len(m.collections) == 0 {
		m.paragraph(rect{4, 8, w - 8, h - 13}, "Создайте полку клавишей n.\nПустой запрос означает обычную коллекцию. Текстовый или JSON-запрос создаёт умную подборку.\nВ библиотеке клавиша a добавляет выбранную книгу на обычную полку.", p.muted, 0)
	}
}
func (m *model) renderSources() {
	w, h := m.screen.Size()
	p := m.colors()
	r := rect{1, 5, w - 2, h - 8}
	title := "Подключённые источники"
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
				detail = "Нет доступного формата"
				if entry.Format != "" {
					heading += " · " + strings.ToUpper(entry.Format)
					detail = strings.Join(entry.Metadata.Authors, ", ") + " · a добавить"
				}
			} else {
				link := m.feed.Links[i-len(m.feed.Entries)]
				label := link.Title
				if label == "" {
					label = map[string]string{"search": "Поиск", "start": "Начало каталога", "next": "Следующая страница", "previous": "Предыдущая страница", "prev": "Предыдущая страница", "up": "На уровень выше"}[link.Rel]
				}
				if label == "" {
					label = "Открыть раздел"
				}
				heading = "› " + label
				detail = link.Description
			}
		} else {
			s := m.sources[i]
			heading = s.Name + " · " + s.Kind
			if !s.Enabled {
				heading += " · выключен"
			}
			detail = s.Path
			if s.Kind == "opds" {
				detail = s.URL
			}
			detail += " · " + m.health[s.ID]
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
		m.paragraph(rect{4, 8, w - 8, h - 13}, "n — подключить папку, ZIP, INPX или OPDS.\nЛокальная библиотека работает без сети.\nДля INPX задаются путь индекса и папка ZIP; отметка удаления независима от наличия файла.", p.muted, 0)
	}
}
func (m *model) renderJobs() {
	w, h := m.screen.Size()
	p := m.colors()
	r := rect{1, 5, w - 2, h - 8}
	m.box(r, "Фоновая обработка", true)
	rows := (r.h - 3) / 3
	start := listStart(m.selection[jobsView], rows)
	for i := start; i < len(m.jobList) && i < start+rows; i++ {
		j := m.jobList[i]
		style := p.base
		if i == m.selection[jobsView] {
			style = p.selected
			m.fill(rect{r.x + 1, 7 + (i-start)*3, r.w - 2, 3}, style)
		}
		progress := fmt.Sprintf("%d обработано", j.Processed)
		if j.Total > 0 {
			progress = fmt.Sprintf("%d / %d · %.1f%%", j.Processed, j.Total, float64(j.Processed)*100/float64(j.Total))
		}
		m.put(r.x+2, 7+(i-start)*3, r.w-4, truncate(j.Title+" · "+jobState(j.State), r.w-4), style.Bold(true))
		m.put(r.x+2, 8+(i-start)*3, r.w-4, truncate(j.Phase+" · "+progress, r.w-4), style)
		message := j.Message
		if j.Error != "" {
			message = j.Error
		}
		m.put(r.x+2, 9+(i-start)*3, r.w-4, truncate(message, r.w-4), style.Dim(true))
	}
	if len(m.jobList) == 0 {
		m.put(4, 8, w-8, "Задач пока нет. F6 → s запускает проверку источника.", p.muted)
	}
}
func jobState(state string) string {
	switch state {
	case "queued":
		return "В очереди"
	case "running":
		return "Выполняется"
	case "paused":
		return "Приостановлено"
	case "cancelled":
		return "Отменено"
	case "completed":
		return "Завершено"
	case "failed":
		return "Ошибка"
	}
	return state
}
func (m *model) renderSettings() {
	w, h := m.screen.Size()
	p := m.colors()
	groups := config.Schema()
	if m.group >= len(groups) {
		m.group = 0
	}
	leftWidth := 24
	if w < 90 {
		leftWidth = 20
	}
	left := rect{1, 5, leftWidth, h - 8}
	right := rect{leftWidth + 2, 5, w - leftWidth - 3, h - 8}
	m.box(left, "Группы", !m.settingsFocus)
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
	help := "F1 справка · Ctrl+K команды · Ctrl+Q выход"
	switch m.view {
	case libraryView:
		help = "Enter читать · f фильтры · Ctrl+F по текстам · B действия · X экспорт · F1"
	case readerView:
		help = "↑↓ текст · / поиск · b/n запись · h выделение · X экспорт · Esc библиотека"
		if m.session.Metadata.Series != "" {
			help = "↑↓ текст · / поиск · N следующая книга серии · b/n запись · Esc библиотека"
		}
		if m.annotationReview != "" {
			help = "Нужно проверить место · R — привязать заметку к текущему месту"
		}
	case notesView:
		help = "Enter к книге · e правка · t теги · g отбор · b закладки · d удалить · x экспорт"
	case collectionsView:
		help = "n создать · e изменить · d удалить · Enter открыть · F1"
	case sourcesView:
		help = "n добавить · e правка · P перепривязать · s каталог · T индекс текста"
		if m.feed != nil {
			help = "a добавить книгу · / поиск OPDS · ] следующая страница · Esc назад"
		}
	case jobsView:
		help = "p пауза · r продолжить · c отмена · Ctrl+Q выход"
	case settingsView:
		help = "Tab область · Enter изменить · j/J JSON · Ctrl+S сохранить · F1"
	}
	m.put(1, h-2, w-2, truncate(help, w-2), p.muted)
	status := m.status
	style := p.accent
	if m.statusError {
		style = p.danger
	}
	if status == "" {
		if len(m.pending) > 0 {
			status = "● Фоновая обработка…"
		} else {
			status = "Готово · оригиналы книг не изменяются"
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
				label += " · Enter разворачивает"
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
			m.put(body.x, body.y, body.w, "Список пуст", p.muted)
		}
		m.put(body.x, r.y+r.h-3, body.w, truncate(d.help+m.updateText(" · i сведения", " · i details", " · i мәліметтер"), body.w), p.muted)
	case "confirm":
		m.paragraph(body, d.help, p.base, 0)
		no, yes := p.selected, p.base
		if d.accepted {
			no, yes = p.base, p.selected
		}
		m.put(body.x, r.y+r.h-4, 14, m.updateText("  Отмена  ", "  Cancel  ", "  Бас тарту  "), no)
		m.put(body.x+16, r.y+r.h-4, 22, m.updateText("  Подтвердить  ", "  Confirm  ", "  Растау  "), yes)
	case "help":
		m.paragraph(body, d.help, p.base, d.index)
	}
	bottom := "Ctrl+S сохранить · Tab поле · Esc отменить"
	if d.onPreview != nil {
		bottom = "Ctrl+P предпросмотр · " + bottom
	}
	if d.kind == "choices" {
		bottom = m.updateText("↑↓ выбрать · Enter открыть · i сведения · Esc назад", "↑↓ select · Enter open · i details · Esc back", "↑↓ таңдау · Enter ашу · i мәліметтер · Esc артқа")
	}
	if d.kind == "confirm" {
		bottom = m.updateText("←/→ выбор · Enter · Esc отмена", "←/→ select · Enter · Esc cancel", "←/→ таңдау · Enter · Esc бас тарту")
	}
	if d.kind == "help" {
		bottom = m.updateText("↑↓ / PgUp/PgDn прокрутка · Enter/Esc назад", "↑↓ / PgUp/PgDn scroll · Enter/Esc back", "↑↓ / PgUp/PgDn айналдыру · Enter/Esc артқа")
	}
	if d.err != "" {
		bottom = d.err
		m.put(body.x, r.y+r.h-2, body.w, truncate(bottom, body.w), p.danger)
	} else {
		m.put(body.x, r.y+r.h-2, body.w, truncate(bottom, body.w), p.accent)
	}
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
