package tui

import (
	"context"
	"errors"
	"fmt"
	"github.com/mattn/go-runewidth"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/reader"
	"libreshelf/service"
	"strings"
	"time"
	"unicode/utf8"
)

const splitReaderWidth = 140

var errLayoutLimit = errors.New("раздел превышает предел терминальной вёрстки")

type readerLine struct {
	text   string
	block  int
	offset int
	kind   string
}
type opened struct {
	session      service.ReadingSession
	document     *book.Document
	reviewID     string
	matchMissing bool
}
type laidOut struct {
	chapter, width int
	lines          []readerLine
}

func (m *model) openBook(id string, override *book.Position, annotationID string) {
	if cancel := m.cancels["position"]; cancel != nil {
		cancel()
		m.epochs["position"]++
		delete(m.pending, "position")
		delete(m.cancels, "position")
	}
	previousID := m.session.BookID
	previousPosition := m.restore
	savePrevious := m.positionDirty && previousID != "" && m.cfg.Reader.RememberPosition
	var target *book.Position
	if override != nil {
		copy := *override
		target = &copy
	}
	m.toast(m.tr("Открываем книгу…", "Opening the book…", "Кітап ашылып жатыр…"), false)
	m.enqueue("open", func(ctx context.Context) (any, error) {
		if savePrevious {
			if _, err := m.app.Catalog.PatchState(ctx, previousID, statePosition(previousPosition)); err != nil {
				return nil, err
			}
		}
		session, err := m.app.OpenBook(ctx, id)
		if err != nil {
			return nil, err
		}
		managed, err := m.app.Reader.Get(session.ID)
		if err != nil {
			return nil, err
		}
		value := opened{session: session, document: managed.Document}
		if target != nil {
			location, err := reader.LocateAnnotation(ctx, managed.Document, *target)
			if err != nil {
				return nil, err
			}
			if location.Status == "unresolved" {
				value.reviewID = annotationID
				value.matchMissing = annotationID == ""
			} else {
				value.session.Position = location.Position
			}
		}
		return value, nil
	}, func(m *model, v any, err error) {
		if err != nil {
			prefix := m.tr("", "Could not open the book: ", "Кітапты ашу мүмкін болмады: ")
			width, _ := m.screen.Size()
			// Keep the underlying reason visible in the single-line footer.
			if prefix != "" && displayWidth(prefix)+displayWidth(err.Error()) <= width-2 {
				err = fmt.Errorf("%s%w", prefix, err)
			}
			m.failure(err)
			return
		}
		value := v.(opened)
		m.session = value.session
		m.document = value.document
		m.annotationReview = value.reviewID
		m.bookmarks = nil
		m.selection[readerView] = 0
		m.chapter = value.session.Position.Chapter
		m.restore = value.session.Position
		m.lines = nil
		m.line = 0
		m.positionDirty = false
		if target != nil && value.reviewID == "" && !value.matchMissing {
			m.markPosition()
		}
		m.view = readerView
		m.focus = 0
		m.searchEditing = false
		m.requestLayout()
		m.refreshBookAnnotations()
		if value.matchMissing {
			m.toast(m.tr("Совпадение не найдено в текущей версии книги", "No match in this version of the book", "Кітаптың осы нұсқасында сәйкестік жоқ"), true)
		} else {
			m.toast(m.tr("Книга открыта · b закладка · n заметка", "Book opened · b bookmark · n note", "Кітап ашылды · b бетбелгі · n жазба"), false)
		}
	})
}
func (m *model) readerWidth() int {
	w, _ := m.screen.Size()
	if w >= splitReaderWidth {
		return w - 64
	}
	return w - 8
}
func (m *model) requestLayout() {
	if m.document == nil || m.chapter < 0 || m.chapter >= len(m.document.Chapters) {
		return
	}
	width := m.readerWidth()
	if width < 12 {
		width = 12
	}
	chapter := m.chapter
	doc := m.document
	m.enqueue("layout", func(ctx context.Context) (any, error) {
		lines, err := layoutChapter(ctx, doc.Chapters[chapter], width)
		return laidOut{chapter, width, lines}, err
	}, func(m *model, v any, err error) {
		if err != nil {
			if errors.Is(err, errLayoutLimit) {
				err = errors.New(m.tr(errLayoutLimit.Error(), "The section exceeds the terminal layout limit", "Бөлім терминалда беттеу шегінен асып кетті"))
			}
			m.failure(err)
			return
		}
		value := v.(laidOut)
		if value.chapter != m.chapter {
			return
		}
		m.lines = value.lines
		m.layoutWidth = value.width
		m.line = 0
		for i, l := range m.lines {
			if l.block == m.restore.Block && l.offset <= m.restore.Offset {
				m.line = i
			}
		}
	})
}
func layoutChapter(ctx context.Context, chapter book.Chapter, width int) ([]readerLine, error) {
	var lines []readerLine
	for bi, block := range chapter.Blocks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		runes := []rune(block.Text)
		for start := 0; start < len(runes); {
			if len(lines) >= 1000000 {
				return nil, errLayoutLimit
			}
			if len(lines)%256 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			if runes[start] == '\n' {
				lines = append(lines, readerLine{"", bi, start, block.Kind})
				start++
				continue
			}
			end, lastSpace, columns := start, -1, 0
			for end < len(runes) && runes[end] != '\n' {
				cw := runewidth.RuneWidth(runes[end])
				if runes[end] == '\t' {
					cw = 4
				}
				if columns+cw > width && end > start {
					break
				}
				columns += cw
				if runes[end] == ' ' || runes[end] == '\t' {
					lastSpace = end
				}
				end++
				if columns >= width {
					break
				}
			}
			if end == start {
				end++
			}
			if end < len(runes) && runes[end] != '\n' && lastSpace > start && block.Kind != "pre" {
				end = lastSpace
			}
			text := strings.ReplaceAll(string(runes[start:end]), "\t", "    ")
			lines = append(lines, readerLine{text, bi, start, block.Kind})
			start = end
			if block.Kind != "pre" {
				for start < len(runes) && (runes[start] == ' ' || runes[start] == '\t') {
					start++
				}
			}
			if start < len(runes) && runes[start] == '\n' {
				start++
			}
		}
		lines = append(lines, readerLine{"", -1, 0, ""})
	}
	return lines, nil
}
func (m *model) position() book.Position {
	p := m.restore
	p.ContentID = m.session.ContentID
	p.Chapter = m.chapter
	if m.line >= 0 && m.line < len(m.lines) {
		line := m.lines[m.line]
		if line.block < 0 {
			for i := m.line + 1; i < len(m.lines); i++ {
				if m.lines[i].block >= 0 {
					line = m.lines[i]
					break
				}
			}
		}
		if line.block >= 0 {
			p.Block = line.block
			p.Offset = line.offset
		}
	}
	if m.document == nil {
		return p
	}
	if m.document.Pages > 0 {
		p.Page = m.chapter + 1
		within := 0.0
		if len(m.lines) > 0 {
			within = float64(m.line) / float64(len(m.lines))
		}
		p.Fraction = (float64(m.chapter) + within) / float64(m.document.Pages)
	} else {
		total, done := 0, 0
		for ci, ch := range m.document.Chapters {
			count := len(ch.Blocks)
			if count == 0 {
				count = 1
			}
			total += count
			if ci < m.chapter {
				done += count
			}
		}
		if total > 0 {
			p.Fraction = float64(done+p.Block) / float64(total)
		}
	}
	if p.Fraction < 0 {
		p.Fraction = 0
	}
	if p.Fraction > 1 {
		p.Fraction = 1
	}
	if m.chapter >= 0 && m.chapter < len(m.document.Chapters) {
		blocks := m.document.Chapters[m.chapter].Blocks
		if p.Block >= 0 && p.Block < len(blocks) {
			r := []rune(blocks[p.Block].Text)
			offset := p.Offset
			if offset > len(r) {
				offset = len(r)
			}
			end := offset + 80
			if end > len(r) {
				end = len(r)
			}
			p.Quote = string(r[offset:end])
		}
	}
	return p
}
func (m *model) markPosition() {
	m.restore = m.position()
	m.positionDirty = true
	m.positionVersion++
	m.positionDue = time.Now().Add(450 * time.Millisecond)
	m.dirty = true
}
func (m *model) savePosition() {
	if m.session.BookID == "" || !m.cfg.Reader.RememberPosition {
		m.positionDirty = false
		return
	}
	if !m.positionDirty {
		return
	}
	position := m.restore
	id := m.session.BookID
	version := m.positionVersion
	m.enqueue("position", func(ctx context.Context) (any, error) {
		return m.app.Catalog.PatchState(ctx, id, statePosition(position))
	}, func(m *model, _ any, err error) {
		if err != nil {
			if err != context.Canceled {
				m.failure(fmt.Errorf("%s: %w", m.tr("Не удалось сохранить позицию", "Could not save the reading position", "Оқу орнын сақтау мүмкін болмады"), err))
			}
			return
		}
		if m.session.BookID == id && m.positionVersion == version {
			m.positionDirty = false
		}
	})
}
func (m *model) scrollReader(delta int) {
	if m.pending["layout"] {
		return
	}
	if m.document == nil {
		return
	}
	if len(m.lines) == 0 {
		if delta > 0 {
			m.changeChapter(1)
		} else if delta < 0 {
			m.changeChapter(-1)
		}
		return
	}
	next := m.line + delta
	if next >= len(m.lines) {
		if m.line == len(m.lines)-1 && m.chapter+1 < len(m.document.Chapters) {
			m.changeChapter(1)
			return
		}
		next = len(m.lines) - 1
	}
	if next < 0 {
		if m.line == 0 && m.chapter > 0 {
			m.changeChapter(-1)
			return
		}
		next = 0
	}
	m.line = next
	m.markPosition()
}
func (m *model) changeChapter(delta int) {
	if m.document == nil {
		return
	}
	chapter := m.chapter + delta
	if chapter < 0 || chapter >= len(m.document.Chapters) {
		return
	}
	m.chapter = chapter
	m.line = 0
	m.lines = nil
	m.restore = book.Position{ContentID: m.session.ContentID, Chapter: chapter, Page: chapter + 1}
	if delta < 0 {
		blocks := m.document.Chapters[chapter].Blocks
		if len(blocks) > 0 {
			m.restore.Block = len(blocks) - 1
			m.restore.Offset = utf8.RuneCountInString(blocks[len(blocks)-1].Text)
		}
	}
	m.markPosition()
	m.requestLayout()
}
func (m *model) jump(chapter, block, offset int) {
	if m.document == nil || chapter < 0 || chapter >= len(m.document.Chapters) {
		return
	}
	m.chapter = chapter
	m.lines = nil
	m.line = 0
	m.restore = book.Position{ContentID: m.session.ContentID, Chapter: chapter, Block: block, Offset: offset, Page: chapter + 1}
	m.markPosition()
	m.requestLayout()
}
func (m *model) toc() {
	if m.document == nil {
		return
	}
	var choices []choice
	for _, entry := range m.session.TOC {
		e := entry
		choices = append(choices, choice{label: strings.Repeat("  ", e.Level) + e.Title, action: func() {
			block := 0
			if e.Chapter >= 0 && e.Chapter < len(m.document.Chapters) {
				for i, b := range m.document.Chapters[e.Chapter].Blocks {
					if b.ID == e.Anchor || (b.Kind == "heading" && b.Text == e.Title) {
						block = i
						break
					}
				}
			}
			m.jump(e.Chapter, block, 0)
		}})
	}
	if len(choices) == 0 {
		for i, ch := range m.document.Chapters {
			chapter := i
			choices = append(choices, choice{label: ch.Title, action: func() { m.jump(chapter, 0, 0) }})
		}
	}
	m.choices(m.tr("Оглавление", "Contents", "Мазмұны"), m.tr("Enter — перейти · Esc — продолжить чтение", "Enter — jump · Esc — resume reading", "Enter — өту · Esc — оқуды жалғастыру"), choices)
}
func (m *model) searchBook() {
	if m.document == nil {
		return
	}
	doc := m.document
	query := m.bookQuery
	m.enqueue("book-search", func(ctx context.Context) (any, error) {
		hits, total, e := reader.Search(ctx, doc, query, 200)
		return struct {
			hits  []reader.Hit
			total int
		}{hits, total}, e
	}, func(m *model, v any, e error) {
		if e != nil {
			m.failure(fmt.Errorf("%s: %w", m.tr("Не удалось выполнить поиск в книге", "Could not search the book", "Кітаптан іздеу мүмкін болмады"), e))
			return
		}
		r := v.(struct {
			hits  []reader.Hit
			total int
		})
		m.hits = r.hits
		m.hitTotal = r.total
		m.hit = 0
		if len(m.hits) > 0 {
			h := m.hits[0]
			m.jump(h.Chapter, h.Block, h.Offset)
			m.toast(m.formatNumbers(m.tr("Найдено %d совпадений · f/F следующее/предыдущее", "Matches found: %d · f/F next/previous", "Табылған сәйкестік: %d · f/F келесі/алдыңғы"), r.total), false)
		} else if query != "" {
			m.toast(m.tr("В тексте книги совпадений нет", "No matches in the book", "Кітап мәтінінде сәйкестік жоқ"), false)
		}
	})
}
func (m *model) nextHit(delta int) {
	if len(m.hits) == 0 {
		m.toast(m.tr("Сначала выполните поиск в книге клавишей /", "Press / to search the book first", "Алдымен / пернесімен кітаптан іздеңіз"), false)
		return
	}
	m.hit = (m.hit + delta + len(m.hits)) % len(m.hits)
	hit := m.hits[m.hit]
	m.jump(hit.Chapter, hit.Block, hit.Offset)
}
func (m *model) refreshBookAnnotations() {
	if m.session.BookID == "" {
		return
	}
	id := m.session.BookID
	m.enqueue("book-annotations", func(ctx context.Context) (any, error) { return m.app.Catalog.Annotations(ctx, id, "", "") }, func(m *model, v any, e error) {
		if e != nil {
			m.failure(e)
			return
		}
		m.bookmarks = v.([]catalog.Annotation)
	})
}
func (m *model) bookAnnotations() {
	var items []choice
	for _, annotation := range m.bookmarks {
		a := annotation
		items = append(items, choice{label: a.Title + " · " + m.annotationKindLabel(a.Kind), detail: a.Text, action: func() { m.openAnnotation(a) }})
	}
	m.choices(m.tr("Закладки и заметки книги", "Book bookmarks and notes", "Кітаптың бетбелгілері мен жазбалары"), m.tr("Enter — перейти к сохранённому месту", "Enter — jump to the saved position", "Enter — сақталған орынға өту"), items)
}

func (m *model) annotationKindLabel(kind string) string {
	switch kind {
	case "bookmark":
		return m.tr("закладка", "bookmark", "бетбелгі")
	case "note":
		return m.tr("заметка", "note", "жазба")
	case "highlight":
		return m.tr("выделение", "highlight", "белгіленген үзінді")
	default:
		return kind
	}
}

func (m *model) openAnnotation(annotation catalog.Annotation) {
	if m.document == nil || m.session.BookID != annotation.BookID {
		m.openBook(annotation.BookID, &annotation.Position, annotation.ID)
		return
	}
	document := m.document
	sessionID := m.session.ID
	m.enqueue("annotation-location", func(ctx context.Context) (any, error) {
		return reader.LocateAnnotation(ctx, document, annotation.Position)
	}, func(m *model, value any, err error) {
		if m.session.ID != sessionID || m.pending["open"] {
			return
		}
		if err != nil {
			m.failure(err)
			return
		}
		location := value.(reader.AnnotationLocation)
		m.view = readerView
		m.focus = 0
		m.searchEditing = false
		if location.Status == "unresolved" {
			m.annotationReview = annotation.ID
			return
		}
		m.annotationReview = ""
		p := location.Position
		m.jump(p.Chapter, p.Block, p.Offset)
	})
}

func (m *model) reanchorAnnotation() {
	id := m.annotationReview
	if id == "" || m.document == nil {
		return
	}
	position := m.position()
	m.confirm(m.tr("Привязать заметку к текущему месту?", "Attach the note to the current position?", "Жазбаны осы орынға байланыстыру керек пе?"), m.tr("Новая привязка заменит прежние координаты и связанную цитату.", "This replaces the saved position and linked quote.", "Сақталған орын мен оған байланысты дәйексөз ауыстырылады."), func() {
		m.mutate(func(ctx context.Context) (any, error) {
			return nil, m.app.Catalog.SetAnnotationPosition(ctx, id, position)
		}, func(m *model, _ any, err error) {
			if err != nil {
				m.failure(err)
				return
			}
			if m.annotationReview == id {
				m.annotationReview = ""
			}
			m.toast(m.tr("Место заметки обновлено", "Note position updated", "Жазбаның орны жаңартылды"), false)
			m.refreshBookAnnotations()
			if m.view == notesView {
				m.refreshNotes()
			}
		})
	})
}

func (m *model) addBookmark() {
	if m.document == nil {
		return
	}
	position := m.position()
	id := m.session.BookID
	title := m.document.Chapters[m.chapter].Title
	a := catalog.Annotation{Kind: "bookmark", Title: title, Position: position, Color: "blue"}
	m.mutate(func(ctx context.Context) (any, error) { return m.app.Catalog.AddAnnotation(ctx, id, a) }, func(m *model, _ any, e error) {
		if e != nil {
			m.failure(fmt.Errorf("%s: %w", m.tr("Не удалось сохранить закладку", "Could not save the bookmark", "Бетбелгіні сақтау мүмкін болмады"), e))
			return
		}
		m.toast(m.tr("Закладка сохранена", "Bookmark saved", "Бетбелгі сақталды"), false)
		m.refreshBookAnnotations()
	})
}
func (m *model) noteEditor(existing *catalog.Annotation) {
	if existing == nil && m.document == nil {
		m.toast(m.tr("Откройте книгу для создания заметки", "Open a book to add a note", "Жазба қосу үшін кітапты ашыңыз"), false)
		return
	}
	annotation := catalog.Annotation{Kind: "note", Color: "blue"}
	id := m.session.BookID
	title := m.tr("Новая заметка", "New note", "Жаңа жазба")
	if existing != nil {
		annotation = *existing
		id = existing.BookID
		title = m.tr("Редактировать заметку", "Edit note", "Жазбаны өңдеу")
	} else {
		annotation.Position = m.position()
		annotation.Title = m.document.Chapters[m.chapter].Title
	}
	m.openEditor(title, m.tr("Ctrl+S — сохранить · Enter — новая строка · Esc — отменить", "Ctrl+S — save · Enter — new line · Esc — cancel", "Ctrl+S — сақтау · Enter — жаңа жол · Esc — бас тарту"), annotation.Text, func(text string) error {
		if strings.TrimSpace(text) == "" {
			return errors.New(m.tr("введите текст заметки", "Enter the note text", "Жазба мәтінін енгізіңіз"))
		}
		annotation.Text = text
		dlg := m.dialog
		m.mutate(func(ctx context.Context) (any, error) {
			if annotation.ID != "" {
				return m.app.Catalog.UpdateAnnotation(ctx, annotation.ID, annotation)
			}
			return m.app.Catalog.AddAnnotation(ctx, id, annotation)
		}, func(m *model, _ any, e error) {
			if e != nil {
				m.failure(fmt.Errorf("%s: %w", m.tr("Не удалось сохранить заметку", "Could not save the note", "Жазбаны сақтау мүмкін болмады"), e))
				return
			}
			if m.dialog == dlg {
				m.dialog = nil
			}
			m.toast(m.tr("Заметка сохранена", "Note saved", "Жазба сақталды"), false)
			m.refreshBookAnnotations()
			if m.view == notesView {
				m.refreshNotes()
			}
		})
		return nil
	})
}
