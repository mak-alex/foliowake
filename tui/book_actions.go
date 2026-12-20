package tui

import (
	"context"
	"errors"
	"fmt"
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
		label := fmt.Sprintf("%d / 5", rating)
		if rating == 0 {
			label = "0 — без оценки"
		}
		items = append(items, choice{label: label, action: func() {
			m.mutate(func(ctx context.Context) (any, error) {
				return m.app.Catalog.PatchState(ctx, record.ID, catalog.StatePatch{Rating: &rating})
			}, func(m *model, _ any, err error) {
				if err != nil {
					m.failure(err)
					return
				}
				m.toast(fmt.Sprintf("Оценка сохранена: %d / 5", rating), false)
				m.refreshLibrary()
			})
		}})
	}
	m.choices("Личная оценка", record.Metadata.Title+" · Enter сохраняет выбранную оценку", items)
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
		m.toast("Предел выбора: 2000 книг; обработайте текущий набор", true)
		return
	}
	m.toast(fmt.Sprintf("Выбрано: %d · B действия · U снять выбор", len(m.marked)), false)
}

func (m *model) markPage() {
	if m.pending["library"] {
		m.toast("Дождитесь обновления страницы", false)
		return
	}
	for _, record := range m.page.Items {
		if !m.marked[record.ID] && len(m.marked) >= maxMarkedBooks {
			break
		}
		m.marked[record.ID] = true
	}
	m.toast(fmt.Sprintf("Выбрано: %d · добавлена текущая страница · B действия", len(m.marked)), false)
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
		m.toast("m отмечает книгу; A выбирает текущую страницу", false)
		return
	}
	m.choices(fmt.Sprintf("Действия с выбранными: %d", len(ids)), "Набор включает отмеченные книги с других страниц; U снимает выбор", []choice{
		{label: "Добавить в избранное", action: func() { value := true; m.confirmBulk(ids, "Избранное", catalog.StatePatch{Favorite: &value}) }},
		{label: "Убрать из избранного", action: func() {
			value := false
			m.confirmBulk(ids, "Без избранного", catalog.StatePatch{Favorite: &value})
		}},
		{label: "Назначить статус чтения", action: func() {
			var choices []choice
			for _, value := range []string{"unread", "reading", "planned", "finished"} {
				status := value
				choices = append(choices, choice{label: m.statusName(status), action: func() { m.confirmBulk(ids, "Статус: "+m.statusName(status), catalog.StatePatch{Status: &status}) }})
			}
			m.choices("Статус выбранных книг", fmt.Sprintf("Будет изменено книг: %d", len(ids)), choices)
		}},
		{label: "Добавить в коллекцию", action: func() { m.chooseCollection(ids) }},
		{label: "Снять выбор", action: func() { m.marked = make(map[string]bool); m.toast("Выбор книг снят", false) }},
	})
}

type bulkResult struct {
	count, total int
	firstError   string
}

// confirmBulk выполняет конечный набор изменений последовательно в существующем пуле.
func (m *model) confirmBulk(ids []string, label string, patch catalog.StatePatch) {
	m.confirm("Применить к выбранным книгам?", fmt.Sprintf("%s\nКниг: %d. Изменяются только отмеченные записи; исходники сохраняются.", label, len(ids)), func() {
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
			message := fmt.Sprintf("%s · обработано %d/%d", label, result.count, result.total)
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
	m.toast(fmt.Sprintf("Выберите обычную полку · книг: %d · Enter добавить", len(ids)), false)
}

func (m *model) addToChosenCollection(collection catalog.Collection) {
	if collection.Query != "" {
		m.toast("Умная коллекция определяется условиями; выберите обычную полку", true)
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
				m.toast("Книга добавлена в коллекцию", false)
			} else {
				m.toast(fmt.Sprintf("В коллекцию добавлено: %d", len(ids)), false)
			}
			m.refreshCollections()
		})
	}
	if len(ids) > 1 {
		m.confirm("Добавить выбранные книги на полку?", fmt.Sprintf("Полка: %s\nКниг: %d. Повторное добавление не создаёт дубликаты.", collection.Name, len(ids)), run)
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
