package tui

import (
	"context"
	"errors"
	"libreshelf/catalog"
	"sort"
	"strings"
	"unicode/utf8"
)

const maxMarkedBooks = 2000

func (m *model) ratingForm(record catalog.Record) {
	items := make([]choice, 0, 6)
	for value := 0; value <= 5; value++ {
		rating := value
		label := m.formatNumbers("%d / 5", rating)
		if rating == 0 {
			label = m.tr("0 — без оценки", "0 — unrated", "0 — бағаланбаған")
		}
		items = append(items, choice{label: label, action: func() {
			m.mutate(func(ctx context.Context) (any, error) {
				return m.app.Catalog.PatchState(ctx, record.ID, catalog.StatePatch{Rating: &rating})
			}, func(m *model, _ any, err error) {
				if err != nil {
					m.failure(err)
					return
				}
				m.toast(m.formatNumbers(m.tr("Оценка сохранена: %d / 5", "Rating saved: %d / 5", "Баға сақталды: %d / 5"), rating), false)
				m.refreshLibrary()
			})
		}})
	}
	m.choices(m.tr("Личная оценка", "Personal rating", "Жеке баға"), record.Metadata.Title+m.tr(" · Enter сохраняет выбранную оценку", " · Enter saves the selected rating", " · Enter таңдалған бағаны сақтайды"), items)
	if record.State.Rating >= 0 && record.State.Rating <= 5 {
		m.dialog.index = record.State.Rating
	}
}

func (m *model) markBook(id string) {
	if m.marked[id] {
		delete(m.marked, id)
	} else if len(m.marked) < maxMarkedBooks {
		m.marked[id] = true
	} else {
		m.toast(m.tr("Предел выбора: 2000 книг; обработайте текущий набор", "Selection limit: 2000 books; process the current selection", "Таңдау шегі: 2000 кітап; ағымдағы таңдауды өңдеңіз"), true)
		return
	}
	m.toast(m.formatNumbers(m.tr("Выбрано: %d · B действия · U снять выбор", "Selected: %d · B actions · U clear selection", "Таңдалды: %d · B әрекеттер · U таңдауды алып тастау"), len(m.marked)), false)
}

func (m *model) markPage() {
	if m.pending["library"] {
		m.toast(m.tr("Дождитесь обновления страницы", "Wait for the page to update", "Беттің жаңартылуын күтіңіз"), false)
		return
	}
	for _, record := range m.page.Items {
		if !m.marked[record.ID] && len(m.marked) >= maxMarkedBooks {
			break
		}
		m.marked[record.ID] = true
	}
	m.toast(m.formatNumbers(m.tr("Выбрано: %d · добавлена текущая страница · B действия", "Selected: %d · current page added · B actions", "Таңдалды: %d · ағымдағы бет қосылды · B әрекеттер"), len(m.marked)), false)
}

func (m *model) markedIDs() []string {
	ids := make([]string, 0, len(m.marked))
	for id := range m.marked {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (m *model) bulkMenu() {
	ids := m.markedIDs()
	if len(ids) == 0 {
		m.toast(m.tr("m отмечает книгу; A выбирает текущую страницу", "m marks a book; A selects the current page", "m кітапты белгілейді; A ағымдағы бетті таңдайды"), false)
		return
	}
	m.choices(m.formatNumbers(m.tr("Действия с выбранными: %d", "Selected books: %d", "Таңдалған кітаптар: %d"), len(ids)), m.tr("Набор включает отмеченные книги с других страниц; U снимает выбор", "Includes selected books from other pages; U clears selection", "Басқа беттердегі таңдалған кітаптар кіреді; U таңдауды алып тастайды"), []choice{
		{label: m.tr("Добавить в избранное", "Add to favorites", "Таңдаулыға қосу"), action: func() {
			value := true
			m.confirmBulk(ids, m.tr("Избранное", "Favorite", "Таңдаулы"), catalog.StatePatch{Favorite: &value})
		}},
		{label: m.tr("Убрать из избранного", "Remove from favorites", "Таңдаулыдан алып тастау"), action: func() {
			value := false
			m.confirmBulk(ids, m.tr("Без избранного", "Not favorite", "Таңдаулы емес"), catalog.StatePatch{Favorite: &value})
		}},
		{label: m.tr("Назначить статус чтения", "Set reading status", "Оқу күйін орнату"), action: func() {
			var choices []choice
			for _, value := range []string{"unread", "reading", "planned", "finished"} {
				status := value
				choices = append(choices, choice{label: m.statusName(status), action: func() {
					m.confirmBulk(ids, m.tr("Статус: ", "Status: ", "Күйі: ")+m.statusName(status), catalog.StatePatch{Status: &status})
				}})
			}
			m.choices(m.tr("Статус выбранных книг", "Reading status of selected books", "Таңдалған кітаптардың оқу күйі"), m.formatNumbers(m.tr("Будет изменено книг: %d", "Books to update: %d", "Жаңартылатын кітаптар: %d"), len(ids)), choices)
		}},
		{label: m.tr("Добавить в коллекцию", "Add to collection", "Жинаққа қосу"), action: func() { m.chooseCollection(ids) }},
		{label: m.tr("Снять выбор", "Clear selection", "Таңдауды алып тастау"), action: func() {
			m.marked = make(map[string]bool)
			m.toast(m.tr("Выбор книг снят", "Book selection cleared", "Кітап таңдауы алынып тасталды"), false)
		}},
	})
}

type bulkResult struct {
	count, total int
	firstError   string
}

// confirmBulk выполняет конечный набор изменений последовательно в существующем пуле.
func (m *model) confirmBulk(ids []string, label string, patch catalog.StatePatch) {
	m.confirm(m.tr("Применить к выбранным книгам?", "Apply to the selected books?", "Таңдалған кітаптарға қолдану керек пе?"), m.formatNumbers(m.tr("%s\nКниг: %d. Изменяются только отмеченные записи; исходники сохраняются.", "%s\nBooks: %d. Only the selected records change; the original files are preserved.", "%s\nКітаптар: %d. Тек таңдалған жазбалар өзгереді; түпнұсқа файлдар сақталады."), label, len(ids)), func() {
		m.mutate(func(ctx context.Context) (any, error) {
			result := bulkResult{total: len(ids)}
			for _, id := range ids {
				if err := ctx.Err(); err != nil {
					return result, err
				}
				if _, err := m.app.Catalog.PatchState(ctx, id, patch); err != nil {
					if result.firstError == "" {
						result.firstError = err.Error()
					}
					continue
				}
				result.count++
			}
			return result, nil
		}, func(m *model, value any, err error) {
			if err != nil {
				m.failure(err)
				return
			}
			result := value.(bulkResult)
			message := m.formatNumbers(m.tr("%s · обработано %d/%d", "%s · processed %d/%d", "%s · өңделді %d/%d"), label, result.count, result.total)
			if result.firstError != "" {
				message += " · " + result.firstError
			}
			m.toast(message, result.count != result.total)
			m.refreshLibrary()
		})
	})
}

func (m *model) chooseCollection(ids []string) {
	m.addBooksToCollection = append([]string{}, ids...)
	m.show(collectionsView)
	m.toast(m.formatNumbers(m.tr("Выберите обычную полку · книг: %d · Enter добавить", "Choose a regular shelf · books: %d · Enter adds them", "Кәдімгі сөрені таңдаңыз · кітаптар: %d · Enter қосады"), len(ids)), false)
}

func (m *model) addToChosenCollection(collection catalog.Collection) {
	if collection.Query != "" {
		m.toast(m.tr("Умная коллекция определяется условиями; выберите обычную полку", "A smart collection is defined by rules; choose a regular shelf", "Ақылды жинақ шарттармен анықталады; кәдімгі сөрені таңдаңыз"), true)
		return
	}
	ids := append([]string{}, m.addBooksToCollection...)
	run := func() {
		m.mutate(func(ctx context.Context) (any, error) {
			return nil, m.app.Catalog.AddToCollection(ctx, collection.ID, ids)
		}, func(m *model, _ any, err error) {
			if err != nil {
				m.failure(err)
				return
			}
			m.addBooksToCollection = nil
			if len(ids) == 1 {
				m.toast(m.tr("Книга добавлена в коллекцию", "Book added to collection", "Кітап жинаққа қосылды"), false)
			} else {
				m.toast(m.formatNumbers(m.tr("В коллекцию добавлено: %d", "Added to collection: %d", "Жинаққа қосылды: %d"), len(ids)), false)
			}
			m.refreshCollections()
		})
	}
	if len(ids) > 1 {
		m.confirm(m.tr("Добавить выбранные книги на полку?", "Add selected books to the shelf?", "Таңдалған кітаптарды сөреге қосу керек пе?"), m.formatNumbers(m.tr("Полка: %s\nКниг: %d. Повторное добавление не создаёт дубликаты.", "Shelf: %s\nBooks: %d. Adding again does not create duplicates.", "Сөре: %s\nКітаптар: %d. Қайта қосу телнұсқа жасамайды."), collection.Name, len(ids)), run)
	} else {
		run()
	}
}

func (m *model) highlightForm() {
	if m.document == nil || !m.document.Capabilities.Text || m.pending["layout"] {
		m.toast(m.tr("Для выделения нужен готовый текстовый слой", "Highlighting requires a prepared text layer", "Белгілеу үшін дайын мәтін қабаты қажет"), true)
		return
	}
	position := m.position()
	if position.Chapter < 0 || position.Chapter >= len(m.document.Chapters) {
		return
	}
	chapter := m.document.Chapters[position.Chapter]
	if position.Block < 0 || position.Block >= len(chapter.Blocks) {
		return
	}
	quote := chapter.Blocks[position.Block].Text
	if strings.TrimSpace(quote) == "" {
		m.toast(m.tr("Текущий блок не содержит текста", "The current block has no text", "Ағымдағы блокта мәтін жоқ"), false)
		return
	}
	if utf8.RuneCountInString(quote) > 64000 {
		m.toast(m.tr("Блок превышает предел выделения 64000 символов", "The block exceeds the 64,000-character highlight limit", "Блок 64 000 таңбалық белгілеу шегінен асып кетті"), true)
		return
	}
	position.Offset = 0
	position.Quote = quote
	id := m.session.BookID
	fields := []field{m.choiceField("color", m.tr("Цвет", "Color", "Түс"), "blue", "blue", "yellow", "green", "pink"), textField("note", m.tr("Заметка", "Note", "Жазба"), "", m.tr("Enter — многострочный комментарий, можно оставить пустым", "Enter opens a multiline comment; may be left blank", "Enter көпжолды түсініктеме ашады; бос қалдыруға болады")), textField("title", m.tr("Название", "Title", "Атауы"), chapter.Title, m.tr("Заголовок записи", "Entry title", "Жазба атауы")), textField("quote", m.tr("Весь текущий блок", "Entire current block", "Ағымдағы блок толық"), quote, m.tr("Выделяется семантический блок у верхней строки; произвольный диапазон не выбирается", "Highlights the semantic block at the top line; arbitrary selections are unavailable", "Жоғарғы жолдағы мағыналық блок белгіленеді; еркін ауқымды таңдау қолжетімсіз"))}
	fields[1].multiline = true
	fields[3].readonly = true
	m.openForm(m.tr("Выделение текущего блока", "Highlight the current block", "Ағымдағы блокты белгілеу"), fields, func(values map[string]string) error {
		color := values["color"]
		if !contains([]string{"blue", "yellow", "green", "pink"}, color) {
			return errors.New(m.tr("выберите blue, yellow, green или pink", "choose blue, yellow, green or pink", "blue, yellow, green немесе pink таңдаңыз"))
		}
		annotation := catalog.Annotation{Kind: "highlight", Title: values["title"], Text: values["note"], Color: color, Position: position}
		dlg := m.dialog
		m.mutate(func(ctx context.Context) (any, error) { return m.app.Catalog.AddAnnotation(ctx, id, annotation) }, func(m *model, _ any, err error) {
			if err != nil {
				m.failure(err)
				return
			}
			if m.dialog == dlg {
				m.dialog = nil
			}
			m.toast(m.tr("Выделение блока сохранено", "Block highlight saved", "Блок белгілеуі сақталды"), false)
			m.refreshBookAnnotations()
		})
		return nil
	})
}
