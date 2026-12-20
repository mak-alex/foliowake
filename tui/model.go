package tui

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/gdamore/tcell/v2"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/jobs"
	"libreshelf/reader"
	"libreshelf/service"
	"libreshelf/source"
	"strings"
	"time"
)

type view int

const (
	libraryView view = iota
	readerView
	notesView
	collectionsView
	sourcesView
	jobsView
	settingsView
)

var viewNames = [][3]string{
	{"Библиотека", "Library", "Кітапхана"},
	{"Чтение", "Reading", "Оқу"},
	{"Заметки", "Notes", "Жазбалар"},
	{"Коллекции", "Collections", "Жинақтар"},
	{"Источники", "Sources", "Дереккөздер"},
	{"Задачи", "Tasks", "Тапсырмалар"},
	{"Настройки", "Settings", "Баптаулар"},
}

type model struct {
	app                  *service.App
	screen               tcell.Screen
	workCtx              context.Context
	cancelWork           context.CancelFunc
	tasks                chan work
	priority             chan work
	results              chan completion
	epochs               map[string]uint64
	pending              map[string]bool
	cancels              map[string]context.CancelFunc
	cfg                  config.Config
	settings             config.Config
	settingsDirty        bool
	settingsVersion      uint64
	sourcesEdited        bool
	group                int
	setting              int
	settingsFocus        bool
	view                 view
	selection            [7]int
	focus                int
	sidebar              int
	inspector            bool
	detailOffset         int
	dirty                bool
	loaded               bool
	quitting             bool
	finished             bool
	exitError            error
	updates              *updateFlow
	paste                []rune
	query                catalog.Query
	page                 catalog.Page[catalog.Record]
	libraryBackground    bool
	facets               catalog.Facets
	searchEditing        bool
	search               input
	searchDue            time.Time
	searchNotice         bool
	allLanguages         bool
	explicitQuery        bool
	notes                []catalog.Annotation
	noteQuery            string
	noteKind             string
	noteTag              string
	collections          []catalog.Collection
	sources              []source.Definition
	health               map[string]string
	jobList              []jobs.Snapshot
	feed                 *source.Feed
	feedSource           string
	feedHistory          []string
	session              service.ReadingSession
	document             *book.Document
	chapter              int
	line                 int
	lines                []readerLine
	layoutWidth          int
	layoutDue            time.Time
	restore              book.Position
	positionDirty        bool
	positionVersion      uint64
	positionDue          time.Time
	bookQuery            string
	hits                 []reader.Hit
	hitTotal             int
	hit                  int
	bookmarks            []catalog.Annotation
	annotationReview     string
	marked               map[string]bool
	addBooksToCollection []string
	status               string
	statusError          bool
	statusUntil          time.Time
	dialog               *dialog
	refreshAt            time.Time
}

func newModel(app *service.App, screen tcell.Screen, ctx context.Context, cancel context.CancelFunc) *model {
	defaults := config.Default()
	return &model{app: app, screen: screen, workCtx: ctx, cancelWork: cancel, tasks: make(chan work, 16), priority: make(chan work, 1), results: make(chan completion, 32), epochs: make(map[string]uint64), pending: make(map[string]bool), cancels: make(map[string]context.CancelFunc), cfg: defaults, settings: defaults, health: make(map[string]string), marked: make(map[string]bool), dirty: true, query: catalog.Query{Limit: defaults.Library.PageSize, Sort: "title"}}
}
func (m *model) tr(ru, en, kk string) string {
	if m.updates != nil && m.updates.translate != nil {
		return m.updates.translate(m.cfg.Appearance.Language, ru, en, kk)
	}
	switch m.cfg.Appearance.Language {
	case "en":
		return en
	case "kk":
		return kk
	default:
		return ru
	}
}

func (m *model) toast(text string, bad bool) {
	m.status = text
	m.statusError = bad
	m.statusUntil = time.Now().Add(8 * time.Second)
	m.dirty = true
}
func (m *model) failure(err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		text := m.errorText(err)
		m.toast(text, true)
		if m.dialog != nil {
			m.dialog.err = text
		}
	}
}
func (m *model) bootstrap() {
	m.enqueue("bootstrap", func(ctx context.Context) (any, error) { return m.app.Config(), nil }, func(m *model, value any, err error) {
		if err != nil {
			m.failure(err)
			return
		}
		m.cfg = value.(config.Config)
		m.settings = cloneConfig(m.cfg)
		m.sources = m.cfg.Sources
		m.query.Limit = m.cfg.Library.PageSize
		m.query.IncludeDeleted = m.cfg.Library.ShowDeleted
		m.loaded = true
		m.refreshLibrary()
		m.refreshJobs()
		m.refreshSources()
	})
}
func cloneConfig(c config.Config) config.Config {
	data, _ := json.Marshal(c)
	var copy config.Config
	_ = json.Unmarshal(data, &copy)
	return copy
}
func (m *model) effectiveQuery() catalog.Query {
	q := m.query
	q.Limit = m.cfg.Library.PageSize
	if !m.explicitQuery && len(q.Languages) == 0 && !m.allLanguages {
		q.Languages = append([]string{}, m.cfg.Library.Languages...)
	}
	if !m.explicitQuery && q.Availability == "" && !m.cfg.Library.ShowMissing {
		q.Availability = "present"
	}
	return q
}
func (m *model) refreshLibrary() { m.loadLibrary(false) }
func (m *model) loadLibrary(keepSelection bool) {
	q := m.effectiveQuery()
	keepSelection = keepSelection && (!m.pending["library"] || m.libraryBackground)
	if m.enqueue("library", func(ctx context.Context) (any, error) {
		return m.app.Catalog.Search(ctx, q)
	}, func(m *model, value any, err error) {
		if err != nil {
			m.failure(err)
			return
		}
		page := value.(catalog.Page[catalog.Record])
		if selected, ok := m.selectedBook(); keepSelection && ok {
			for index, record := range page.Items {
				if record.ID == selected.ID {
					m.selection[libraryView] = index
					break
				}
			}
		}
		m.page = page
		if m.searchNotice {
			m.searchNotice = false
			m.toast(m.formatNumbers(m.tr("Найдено: %d", "Found: %d", "Табылды: %d"), m.page.Total), false)
		}
		m.clampSelection(libraryView, len(m.page.Items))
		m.refreshFacets()
	}) {
		m.libraryBackground = keepSelection
	}
}
func (m *model) refreshFacets() {
	if m.pending["facets"] {
		return
	}
	m.enqueue("facets", func(ctx context.Context) (any, error) {
		return m.app.Facets(ctx)
	}, func(m *model, value any, err error) {
		if err != nil {
			m.failure(err)
			return
		}
		m.facets = value.(catalog.Facets)
	})
}
func (m *model) refreshNotes() {
	query, kind, tag := m.noteQuery, m.noteKind, m.noteTag
	m.enqueue("notes", func(ctx context.Context) (any, error) {
		return m.app.Catalog.AnnotationsWithTag(ctx, "", kind, query, tag, "")
	}, func(m *model, v any, e error) {
		if e != nil {
			m.failure(e)
			return
		}
		m.notes = v.([]catalog.Annotation)
		m.clampSelection(notesView, len(m.notes))
	})
}
func (m *model) refreshCollections() {
	m.enqueue("collections", func(ctx context.Context) (any, error) { return m.app.Catalog.Collections(ctx) }, func(m *model, v any, e error) {
		if e != nil {
			m.failure(e)
			return
		}
		m.collections = v.([]catalog.Collection)
		m.clampSelection(collectionsView, len(m.collections))
	})
}
func (m *model) refreshSources() {
	m.enqueue("sources", func(ctx context.Context) (any, error) {
		cfg := m.app.Config()
		health := make(map[string]string)
		for _, s := range cfg.Sources {
			health[s.ID] = m.app.SourceHealth(s.ID)
		}
		return struct {
			sources []source.Definition
			health  map[string]string
		}{cfg.Sources, health}, nil
	}, func(m *model, v any, e error) {
		if e != nil {
			m.failure(e)
			return
		}
		data := v.(struct {
			sources []source.Definition
			health  map[string]string
		})
		m.sources = data.sources
		m.cfg.Sources = data.sources
		if !m.sourcesEdited {
			m.settings.Sources = data.sources
		}
		m.health = data.health
		m.clampSelection(sourcesView, len(m.sources))
	})
}
func (m *model) refreshJobs() {
	if m.pending["jobs"] {
		return
	}
	m.enqueue("jobs", func(context.Context) (any, error) { return m.app.Jobs.List(), nil }, func(m *model, v any, e error) {
		if e != nil {
			m.failure(e)
			return
		}
		list := v.([]jobs.Snapshot)
		changed := len(list) != len(m.jobList)
		if !changed {
			for i := range list {
				if list[i].State != m.jobList[i].State {
					changed = true
					break
				}
			}
		}
		m.jobList = list
		m.clampSelection(jobsView, len(list))
		if changed && m.loaded {
			m.loadLibrary(!m.searchEditing && m.searchDue.IsZero())
			m.refreshSources()
		}
	})
}
func (m *model) show(v view) {
	m.searchEditing = false
	m.focus = 0
	m.inspector = false
	m.view = v
	m.dirty = true
	switch v {
	case libraryView:
		m.refreshLibrary()
	case readerView:
		if m.document == nil {
			m.toast(m.tr("Выберите книгу и нажмите Enter", "Select a book and press Enter", "Кітапты таңдап, Enter пернесін басыңыз"), false)
		} else {
			m.requestLayout()
		}
	case notesView:
		m.refreshNotes()
	case collectionsView:
		m.refreshCollections()
	case sourcesView:
		m.refreshSources()
	case jobsView:
		m.refreshJobs()
	case settingsView:
		if !m.settingsDirty {
			m.settings = cloneConfig(m.cfg)
		}
	}
}
func (m *model) clampSelection(v view, count int) {
	if m.selection[v] >= count {
		m.selection[v] = count - 1
	}
	if m.selection[v] < 0 {
		m.selection[v] = 0
	}
}
func (m *model) selectedBook() (catalog.Record, bool) {
	index := m.selection[libraryView]
	if index < 0 || index >= len(m.page.Items) {
		return catalog.Record{}, false
	}
	return m.page.Items[index], true
}
func (m *model) tick(now time.Time) {
	if m.quitting {
		return
	}
	if !m.searchDue.IsZero() && !now.Before(m.searchDue) {
		m.searchDue = time.Time{}
		switch m.view {
		case libraryView:
			m.refreshLibrary()
		case notesView:
			m.refreshNotes()
		case readerView:
			m.searchBook()
		}
	}
	if !m.layoutDue.IsZero() && !now.Before(m.layoutDue) {
		m.layoutDue = time.Time{}
		m.requestLayout()
	}
	if m.positionDirty && !m.pending["position"] && !now.Before(m.positionDue) {
		m.savePosition()
	}
	if !now.Before(m.refreshAt) {
		m.refreshAt = now.Add(2 * time.Second)
		if m.loaded {
			m.refreshJobs()
		}
	}
	if !m.statusUntil.IsZero() && now.After(m.statusUntil) {
		m.status = ""
		m.statusUntil = time.Time{}
		m.dirty = true
	}
}
func (m *model) resize() {
	m.dirty = true
	if m.document != nil {
		m.layoutDue = time.Now().Add(100 * time.Millisecond)
	}
}
func (m *model) fitReaderFocus(width int) {
	if width < splitReaderWidth {
		m.focus = 0
	}
}
func (m *model) searchChanged() {
	value := string(m.search.runes)
	switch m.view {
	case libraryView:
		m.query.Q = value
		m.query.Offset = 0
		m.selection[libraryView] = 0
	case notesView:
		m.noteQuery = value
	case readerView:
		m.bookQuery = value
	}
	m.searchDue = time.Now().Add(180 * time.Millisecond)
	m.dirty = true
}
func (m *model) beginSearch() {
	m.searchEditing = true
	value := ""
	switch m.view {
	case libraryView:
		value = m.query.Q
	case notesView:
		value = m.noteQuery
	case readerView:
		value = m.bookQuery
	}
	m.search = newInput(value)
	m.dirty = true
}
func (m *model) quickFilter(index int) {
	m.explicitQuery = false
	m.query.Status = ""
	m.query.Favorite = nil
	m.query.Availability = ""
	m.query.CollectionID = ""
	switch index {
	case 0:
		m.query.Author, m.query.Series, m.query.SeriesAuthor, m.query.SeriesLanguage = "", "", nil, ""
		if m.query.Sort == "series" {
			m.query.Sort = "title"
		}
	case 1:
		m.query.Status = "reading"
	case 2:
		m.query.Status = "planned"
	case 3:
		m.query.Status = "finished"
	case 4:
		v := true
		m.query.Favorite = &v
	case 5:
		m.query.Availability = "missing"
	case 6:
		m.query.IncludeDeleted = !m.query.IncludeDeleted
		m.query.IndexDeleted = nil
	}
	m.query.Offset = 0
	m.selection[libraryView] = 0
	m.refreshLibrary()
}
func statePosition(p book.Position) catalog.StatePatch { return catalog.StatePatch{Position: &p} }
func (m *model) statusName(status string) string {
	switch status {
	case "reading":
		return m.tr("Читаю", "Reading", "Оқып жүрмін")
	case "planned":
		return m.tr("Планирую", "Planned", "Оқуды жоспарладым")
	case "finished":
		return m.tr("Прочитано", "Finished", "Оқылды")
	default:
		return m.tr("Не начато", "Not started", "Басталмады")
	}
}
func (m *model) availabilityName(s string) string {
	switch s {
	case "present":
		return m.tr("Файл доступен", "File available", "Файл қолжетімді")
	case "missing":
		return m.tr("Файл не найден", "File not found", "Файл табылмады")
	case "offline":
		return m.tr("Источник отключён", "Source offline", "Дереккөз ажыратылған")
	case "remote":
		return m.tr("Удалённая книга", "Remote book", "Қашықтағы кітап")
	case "error":
		return m.tr("Ошибка файла", "File error", "Файл қатесі")
	default:
		return m.tr("Ещё не проверено", "Not checked yet", "Әлі тексерілмеген")
	}
}
func comma(s string) []string {
	var result []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			result = append(result, x)
		}
	}
	return result
}
func (m *model) infoLine() string {
	return m.formatNumbers("%d / %d %s · %s", len(m.page.Items), m.page.Total, m.bookCountUnit(m.page.Total), strings.Join(m.query.Languages, ", "))
}
