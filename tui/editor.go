package tui

import (
	"fmt"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"slices"
	"strings"
)

const maxInputRunes = 1 << 20

type input struct {
	runes  []rune
	cursor int
	all    bool
	top    int
	left   int
}

func newInput(s string) input { r := []rune(s); return input{runes: r, cursor: len(r)} }
func (i *input) replaceSelection() {
	if i.all {
		i.runes = nil
		i.cursor = 0
		i.all = false
	}
}
func (i *input) insert(r rune) { i.insertText([]rune{r}) }
func (i *input) insertText(text []rune) {
	i.replaceSelection()
	available := max(0, maxInputRunes-len(i.runes))
	text = text[:min(len(text), available)]
	i.runes = slices.Insert(i.runes, i.cursor, text...)
	i.cursor += len(text)
}
func (i *input) lineBounds() (int, int) {
	start, end := i.cursor, i.cursor
	for start > 0 && i.runes[start-1] != '\n' {
		start--
	}
	for end < len(i.runes) && i.runes[end] != '\n' {
		end++
	}
	return start, end
}
func (i *input) vertical(delta int) {
	start, end := i.lineBounds()
	column := runewidth.StringWidth(string(i.runes[start:i.cursor]))
	targetStart, targetEnd := 0, 0
	if delta < 0 {
		if start == 0 {
			i.cursor = 0
			return
		}
		targetEnd = start - 1
		targetStart = targetEnd
		for targetStart > 0 && i.runes[targetStart-1] != '\n' {
			targetStart--
		}
	} else {
		if end == len(i.runes) {
			i.cursor = end
			return
		}
		targetStart = end + 1
		targetEnd = targetStart
		for targetEnd < len(i.runes) && i.runes[targetEnd] != '\n' {
			targetEnd++
		}
	}
	position := targetStart
	width := 0
	for position < targetEnd {
		w := runewidth.RuneWidth(i.runes[position])
		if width+w > column {
			break
		}
		width += w
		position++
	}
	i.cursor = position
	i.all = false
}
func (i *input) key(event *tcell.EventKey, multiline bool) bool {
	changed := false
	switch event.Key() {
	case tcell.KeyRune:
		if event.Modifiers()&(tcell.ModCtrl|tcell.ModAlt) == 0 {
			i.insert(event.Rune())
			changed = true
		}
	case tcell.KeyEnter:
		if multiline {
			i.insert('\n')
			changed = true
		}
	case tcell.KeyTab:
		if multiline {
			i.insert(' ')
			i.insert(' ')
			changed = true
		}
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		if i.all {
			i.replaceSelection()
			changed = true
		} else if i.cursor > 0 {
			i.runes = append(i.runes[:i.cursor-1], i.runes[i.cursor:]...)
			i.cursor--
			changed = true
		}
	case tcell.KeyDelete:
		if i.all {
			i.replaceSelection()
			changed = true
		} else if i.cursor < len(i.runes) {
			i.runes = append(i.runes[:i.cursor], i.runes[i.cursor+1:]...)
			changed = true
		}
	case tcell.KeyLeft:
		if i.all {
			i.cursor = 0
			i.all = false
		} else if i.cursor > 0 {
			i.cursor--
		}
	case tcell.KeyRight:
		if i.all {
			i.cursor = len(i.runes)
			i.all = false
		} else if i.cursor < len(i.runes) {
			i.cursor++
		}
	case tcell.KeyHome:
		start, _ := i.lineBounds()
		i.cursor = start
		i.all = false
	case tcell.KeyEnd:
		_, end := i.lineBounds()
		i.cursor = end
		i.all = false
	case tcell.KeyUp:
		if multiline {
			i.vertical(-1)
		}
	case tcell.KeyDown:
		if multiline {
			i.vertical(1)
		}
	case tcell.KeyPgUp:
		if multiline {
			for range 10 {
				i.vertical(-1)
			}
		}
	case tcell.KeyPgDn:
		if multiline {
			for range 10 {
				i.vertical(1)
			}
		}
	case tcell.KeyCtrlA:
		i.all = true
	case tcell.KeyCtrlE:
		i.cursor = len(i.runes)
		i.all = false
	case tcell.KeyCtrlU:
		start, _ := i.lineBounds()
		i.runes = append(i.runes[:start], i.runes[i.cursor:]...)
		i.cursor = start
		i.all = false
		changed = true
	case tcell.KeyCtrlK:
		_, end := i.lineBounds()
		i.runes = append(i.runes[:i.cursor], i.runes[end:]...)
		i.all = false
		changed = true
	}
	return changed
}

type field struct {
	key       string
	label     string
	value     input
	help      string
	options   []string
	multiline bool
	secret    bool
	readonly  bool
}

func textField(key, label, value, help string) field {
	return field{key: key, label: label, value: newInput(value), help: help}
}
func choiceField(key, label, value string, options ...string) field {
	f := textField(key, label, value, "←/→ или пробел меняют значение")
	f.options = options
	return f
}

type choice struct {
	label  string
	detail string
	action func()
}
type dialog struct {
	kind      string
	title     string
	help      string
	err       string
	fields    []field
	index     int
	editor    input
	original  string
	choices   []choice
	parent    *dialog
	onText    func(string) error
	onForm    func(map[string]string) error
	onPreview func() error
	onConfirm func()
	accepted  bool
}

func (m *model) capturePaste(event *tcell.EventKey) {
	if len(m.paste) >= maxInputRunes {
		return
	}
	var r rune
	switch event.Key() {
	case tcell.KeyRune:
		if event.Modifiers()&(tcell.ModCtrl|tcell.ModAlt) != 0 {
			return
		}
		r = event.Rune()
	case tcell.KeyEnter:
		r = '\r'
	case tcell.KeyLF:
		if last := len(m.paste) - 1; last >= 0 && m.paste[last] == '\r' {
			m.paste[last] = '\n'
			return
		}
		r = '\n'
	case tcell.KeyTab:
		r = ' '
		if len(m.paste) < maxInputRunes-1 {
			m.paste = append(m.paste, ' ')
		}
	default:
		return
	}
	m.paste = append(m.paste, r)
}

func (m *model) applyPaste() {
	if m.quitting || len(m.paste) == 0 {
		return
	}
	var target *input
	multiline := false
	if d := m.dialog; d != nil {
		switch d.kind {
		case "editor":
			target = &d.editor
			multiline = true
		case "form":
			if len(d.fields) > 0 {
				f := &d.fields[d.index]
				if !f.readonly && len(f.options) == 0 {
					target = &f.value
				}
			}
		}
	} else if m.searchEditing {
		target = &m.search
	}
	if target == nil {
		return
	}
	for i, r := range m.paste {
		if r == '\r' || r == '\n' {
			if multiline {
				m.paste[i] = '\n'
			} else {
				m.paste[i] = ' '
			}
		}
	}
	target.insertText(m.paste)
	if target == &m.search {
		m.searchChanged()
	}
	m.dirty = true
}

func (m *model) openForm(title string, fields []field, save func(map[string]string) error) {
	m.dialog = &dialog{kind: "form", title: title, fields: fields, onForm: save}
	m.dirty = true
}
func (m *model) openEditor(title, help, value string, save func(string) error) {
	m.dialog = &dialog{kind: "editor", title: title, help: help, editor: newInput(value), original: value, onText: save}
	m.dirty = true
}
func (m *model) choices(title, help string, items []choice) {
	m.dialog = &dialog{kind: "choices", title: title, help: help, choices: items}
	m.dirty = true
}
func (m *model) confirm(title, help string, run func()) {
	previous := m.dialog
	m.dialog = &dialog{kind: "confirm", title: title, help: help, parent: previous, onConfirm: run}
	m.dirty = true
}
func (m *model) dialogKey(event *tcell.EventKey) {
	d := m.dialog
	if d == nil {
		return
	}
	m.dirty = true
	if event.Key() == tcell.KeyEsc {
		if d.kind == "editor" && string(d.editor.runes) != d.original {
			m.confirm("Отбросить изменения?", "Изменения этого редактора ещё не сохранены.", func() { m.dialog = d.parent })
			return
		}
		m.dialog = d.parent
		return
	}
	switch d.kind {
	case "confirm":
		switch event.Key() {
		case tcell.KeyLeft, tcell.KeyRight, tcell.KeyTab:
			d.accepted = !d.accepted
		case tcell.KeyEnter:
			if d.accepted {
				m.dialog = nil
				d.onConfirm()
			} else {
				m.dialog = d.parent
			}
		case tcell.KeyRune:
			switch event.Rune() {
			case 'y', 'Y', 'д', 'Д':
				m.dialog = nil
				d.onConfirm()
			case 'n', 'N', 'н', 'Н':
				m.dialog = d.parent
			}
		}
	case "help":
		switch event.Key() {
		case tcell.KeyEnter:
			m.dialog = d.parent
		case tcell.KeyDown:
			d.index++
		case tcell.KeyUp:
			if d.index > 0 {
				d.index--
			}
		case tcell.KeyPgDn:
			d.index += 8
		case tcell.KeyPgUp:
			d.index -= 8
			if d.index < 0 {
				d.index = 0
			}
		}
	case "choices":
		if event.Key() == tcell.KeyRune && event.Rune() == 'i' && d.index < len(d.choices) {
			m.dialog = &dialog{kind: "help", title: d.choices[d.index].label, help: d.choices[d.index].detail, parent: d}
			return
		}
		switch event.Key() {
		case tcell.KeyUp:
			if d.index > 0 {
				d.index--
			}
		case tcell.KeyDown:
			if d.index+1 < len(d.choices) {
				d.index++
			}
		case tcell.KeyHome:
			d.index = 0
		case tcell.KeyEnd:
			if len(d.choices) > 0 {
				d.index = len(d.choices) - 1
			}
		case tcell.KeyEnter:
			if d.index < len(d.choices) {
				action := d.choices[d.index].action
				m.dialog = nil
				if action != nil {
					action()
				}
			}
		}
	case "editor":
		if event.Key() == tcell.KeyCtrlS || event.Key() == tcell.KeyF10 {
			if d.onText != nil {
				if e := d.onText(string(d.editor.runes)); e != nil {
					d.err = e.Error()
				}
			}
			return
		}
		d.editor.key(event, true)
	case "form":
		if event.Key() == tcell.KeyCtrlP && d.onPreview != nil {
			d.err = ""
			if e := d.onPreview(); e != nil {
				d.err = e.Error()
			}
			return
		}
		if event.Key() == tcell.KeyCtrlS || event.Key() == tcell.KeyF10 {
			values := make(map[string]string)
			for _, f := range d.fields {
				values[f.key] = string(f.value.runes)
			}
			if e := d.onForm(values); e != nil {
				d.err = e.Error()
			}
			return
		}
		if len(d.fields) == 0 {
			return
		}
		f := &d.fields[d.index]
		switch event.Key() {
		case tcell.KeyTab, tcell.KeyDown:
			d.index = (d.index + 1) % len(d.fields)
		case tcell.KeyBacktab, tcell.KeyUp:
			d.index = (d.index + len(d.fields) - 1) % len(d.fields)
		case tcell.KeyEnter:
			if f.multiline {
				index := d.index
				m.openEditor(f.label, f.help, string(f.value.runes), func(value string) error { d.fields[index].value = newInput(value); m.dialog = d; return nil })
				m.dialog.parent = d
			} else {
				d.index = (d.index + 1) % len(d.fields)
			}
		default:
			if f.readonly {
				return
			}
			if len(f.options) > 0 && (event.Key() == tcell.KeyLeft || event.Key() == tcell.KeyRight || (event.Key() == tcell.KeyRune && event.Rune() == ' ')) {
				current := string(f.value.runes)
				index := 0
				for i, value := range f.options {
					if value == current {
						index = i
						break
					}
				}
				if event.Key() == tcell.KeyLeft {
					index = (index + len(f.options) - 1) % len(f.options)
				} else {
					index = (index + 1) % len(f.options)
				}
				f.value = newInput(f.options[index])
			} else {
				f.value.key(event, false)
			}
		}
	}
}
func (m *model) help() {
	previous := m.dialog
	m.dialog = &dialog{kind: "help", title: "LibreShelf · клавиши", parent: previous, help: strings.Join([]string{
		"F2 Библиотека · F3 Чтение · F4 Заметки · F5 Коллекции",
		"F6 Источники · F7 Задачи · F8 Настройки · Ctrl+Q Выход",
		"Ctrl+K Команды · Tab Смена области · / Поиск · Esc Назад",
		"Библиотека: Enter читать · f фильтры · i сведения · e метаданные",
		"Space избранное · s статус · a в коллекцию · M внешние сведения",
		"v оценка 0–5 · X экспорт исходной книги с выбором файла",
		"H история метаданных выбранной книги",
		"K кодировка выбранной или открытой книги TXT · Ctrl+P предпросмотр",
		"m отметить книгу · A текущая страница · B пакетные действия · U снять выбор",
		"g жанры · l языки · o форматы · u источники · c умная полка · R убрать с полки",
		"[ / ] страницы выдачи · r обновить · E встроенные сведения",
		"Ридер: ↑/↓ строки · PgUp/PgDn экран · ,/. главы · t оглавление",
		"b закладка · n заметка · B список закладок · f/F совпадения",
		"h выделить весь текущий блок: цвет и заметка · X экспорт оригинала",
		"Заметки: Enter перейти · e изменить · d удалить · x экспорт",
		"t в заметках — изменить теги · g — отобрать записи по тегу",
		"Коллекции: n создать · e изменить · d удалить · Enter открыть",
		"Источники: n создать · e изменить · s сканировать · Enter OPDS",
		"P в источниках — проверить новое расположение и перепривязать источник",
		"Ctrl+F в библиотеке — поиск по текстам · T в источниках — индексировать текст",
		"Alt+A каталог авторов · Alt+S каталог серий · N следующая книга серии",
		"OPDS: Enter раздел · a добавить книгу · / поиск · ] следующая",
		"Задачи: p пауза · r продолжить · c отмена",
		"Настройки: Tab группы/поля · Enter изменить · j JSON группы",
		"J полный JSON · Ctrl+S сохранить с проверкой общей схемы",
		"F9 резервная копия и восстановление отдельного профиля",
		m.updateText("Ctrl+K → Проверить обновления Foliowake", "Ctrl+K → Check for Foliowake updates", "Ctrl+K → Foliowake жаңартуларын тексеру"),
		"Редактор: Ctrl+A выделить всё · Ctrl+S сохранить · Esc отменить",
		"Пользовательские данные и исходные книги хранятся общим ядром.",
	}, "\n")}
	m.dirty = true
}
func (m *model) commandPalette() {
	var items []choice
	for i, name := range viewNames {
		v := view(i)
		items = append(items, choice{label: fmt.Sprintf("F%d  %s", i+2, name), action: func() { m.show(v) }})
	}
	items = append(items, choice{label: m.updateText("Проверить обновления Foliowake", "Check for Foliowake updates", "Foliowake жаңартуларын тексеру"), action: m.checkUpdates})
	items = append(items, choice{label: "Фильтры библиотеки", action: m.filterForm},
		choice{label: "Действия с отмеченными книгами", action: m.bulkMenu},
		choice{label: "Оценить выбранную книгу", action: func() {
			if record, ok := m.selectedBook(); ok {
				m.ratingForm(record)
			}
		}},
		choice{label: "Экспортировать выбранную книгу", action: func() {
			if record, ok := m.selectedBook(); ok {
				m.exportBookForm(record.ID, record)
			}
		}},
		choice{label: "Выделить текущий блок книги", action: m.highlightForm},
		choice{label: "Резервная копия и восстановление", action: m.backupMenu},
		choice{label: "Поиск по текстам библиотеки", action: func() { m.openTextSearch("") }},
		choice{label: "Каталог авторов", action: func() { m.browseBibliography(false, "", 0) }},
		choice{label: "Каталог серий", action: func() { m.browseBibliography(true, "", 0) }},
		choice{label: "История метаданных выбранной книги", action: func() {
			if record, ok := m.selectedBook(); ok {
				m.showMetadataHistory(record.ID, 0)
			}
		}},
		choice{label: "Индексировать текст источника", action: m.selectTextIndexSource},
		choice{label: "Фильтр: жанры", action: func() { m.facetPicker("genres") }}, choice{label: "Фильтр: языки", action: func() { m.facetPicker("languages") }}, choice{label: "Фильтр: форматы", action: func() { m.facetPicker("formats") }}, choice{label: "Фильтр: источники", action: func() { m.facetPicker("sources") }}, choice{label: "Добавить источник", action: func() { m.sourceForm(nil) }}, choice{label: "Экспортировать заметки", action: m.exportNotesForm}, choice{label: "Справка по клавишам", action: m.help}, choice{label: "Завершить работу", action: m.quit})
	m.choices(m.updateText("Команды", "Commands", "Пәрмендер"), m.updateText("↑/↓ — выбрать · Enter — выполнить", "↑/↓ — select · Enter — run", "↑/↓ — таңдау · Enter — орындау"), items)
}
