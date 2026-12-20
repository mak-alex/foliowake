package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"libreshelf/catalog"
	"libreshelf/jobs"
)

func TestCatalogDialogsUseInterfaceLanguage(t *testing.T) {
	app, id := newApp(t)
	record, err := app.Catalog.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	changed := record.Metadata
	changed.Title = "Қазақша кітап"
	if err := app.Catalog.SetMetadata(t.Context(), id, changed, true); err != nil {
		t.Fatal(err)
	}
	for i, language := range []string{"ru", "en", "kk"} {
		t.Run(language, func(t *testing.T) {
			newTestModel := func() *model {
				m := newModel(app, nil, t.Context(), func() {})
				m.cfg.Appearance.Language = language
				return m
			}
			m := newTestModel()
			m.cfg.Library.GenreMapping = map[string]string{"sf_action": "Жеке жанр"}
			m.facets.Genres = []catalog.Facet{
				{Value: "sf_fantasy", Label: "Қазақша жанр", Count: 1},
				{Value: "sci_history", Label: "История", Count: 1},
				{Value: "sf_action", Label: "Боевая фантастика", Count: 1},
				{Value: "custom_code", Label: "Custom source label", Count: 1},
			}
			m.facetPicker("genres")
			if want := [3]string{"Жанры", "Genres", "Жанрлар"}[i]; m.dialog.title != want || !strings.Contains(m.dialog.choices[1].label, "Қазақша жанр") {
				t.Fatalf("wrong facet: %+v", m.dialog)
			}
			for j, want := range []string{[3]string{"История", "History", "Тарих"}[i], "Жеке жанр", "Custom source label"} {
				if got := m.dialog.choices[j+2].label; !strings.Contains(got, want) {
					t.Fatalf("genre label %q lacks %q", got, want)
				}
			}
			m.dialog.choices[2].action()
			if !slices.Equal(m.query.Genres, []string{"sci_history"}) {
				t.Fatalf("facet code changed: %v", m.query.Genres)
			}
			m = newTestModel()
			m.filterForm()
			if want := [3]string{"Комбинированные фильтры", "Combined filters", "Біріктірілген сүзгілер"}[i]; m.dialog.title != want {
				t.Fatalf("wrong filter form %q", m.dialog.title)
			}
			if !slices.Equal(m.dialog.fields[4].options, []string{"", "unread", "reading", "planned", "finished"}) {
				t.Fatal("filter technical values changed")
			}
			m.ratingForm(record)
			if want := [3]string{"Личная оценка", "Personal rating", "Жеке баға"}[i]; m.dialog.title != want {
				t.Fatalf("rating dialog %q, want %q", m.dialog.title, want)
			}
			m.markBook(id)
			m.bulkMenu()
			if want := [3]string{"Действия с выбранными: 1", "Selected books: 1", "Таңдалған кітаптар: 1"}[i]; m.dialog.title != want {
				t.Fatalf("bulk menu %q, want %q", m.dialog.title, want)
			}
			m.dialog.choices[0].action()
			if want := [3]string{"Применить к выбранным книгам?", "Apply to the selected books?", "Таңдалған кітаптарға қолдану керек пе?"}[i]; m.dialog.title != want || m.dialog.kind != "confirm" {
				t.Fatal("bulk confirmation missing or untranslated")
			}
			original, err := app.Catalog.Get(t.Context(), id)
			if err != nil || original.State.Favorite {
				t.Fatal("bulk operation ran before confirmation")
			}
			m.collectionForm(&catalog.Collection{Name: "Қазақша сөре"})
			if want := [3]string{"Коллекция", "Collection", "Жинақ"}[i]; m.dialog.title != want || string(m.dialog.fields[0].value.runes) != "Қазақша сөре" {
				t.Fatal("collection form or original shelf name changed")
			}
			form := m.dialog
			form.fields[2].value = newInput(`{"Q":"x"} {}`)
			m.dialogKey(tcell.NewEventKey(tcell.KeyCtrlS, 0, tcell.ModNone))
			if want := [3]string{"условия коллекции должны содержать один объект JSON", "collection rules must contain a single JSON object", "жинақ шарттарында бір JSON нысаны болуы керек"}[i]; m.dialog != form || form.err != want {
				t.Fatalf("wrong collection validation: %q, want %q", form.err, want)
			}
			if _, err := m.collectionQuery("language=%ZZ", 25); err == nil || !strings.HasPrefix(err.Error(), [3]string{"условия коллекции:", "collection rules:", "жинақ шарттары:"}[i]) || !strings.Contains(err.Error(), "%ZZ") {
				t.Fatalf("collection diagnostic lost: %v", err)
			}
			m = newTestModel()
			m.openTextSearch("")
			complete := func(m *model) {
				t.Helper()
				work := <-m.tasks
				value, err := work.run(work.ctx)
				work.cancel()
				delete(m.pending, work.name)
				delete(m.cancels, work.name)
				if err != nil {
					t.Fatal(err)
				}
				work.done(m, value, err)
			}
			complete(m)
			if want := [3]string{"Поиск по текстам библиотеки", "Search library texts", "Кітапхана мәтіндері бойынша іздеу"}[i]; m.dialog.title != want {
				t.Fatalf("text search %q, want %q", m.dialog.title, want)
			}
			m = newTestModel()
			m.browseBibliography(false, "", 0)
			complete(m)
			if want := [3]string{"Каталог авторов", "Author catalog", "Авторлар каталогы"}[i]; m.dialog.title != want || len(m.dialog.choices) < 2 || !strings.Contains(m.dialog.choices[1].label, "Иван Тестов") {
				t.Fatalf("bibliography labels or author value incorrect: %+v", m.dialog)
			}
			m = newTestModel()
			m.showMetadataHistory(id, 0)
			complete(m)
			revisions, err := app.Catalog.MetadataHistory(t.Context(), id, 1, 0)
			if err != nil || len(revisions.Items) != 1 {
				t.Fatalf("metadata history: %v", err)
			}
			wantDate := time.UnixMilli(revisions.Items[0].CreatedAt).Format([3]string{"02.01.2006 15:04", "Jan 2, 2006 15:04", "02.01.2006 15:04"}[i])
			if !strings.HasPrefix(m.dialog.choices[0].label, wantDate+" · ") {
				t.Fatalf("date formatting %q, want %q", m.dialog.choices[0].label, wantDate)
			}
			if want := [3]string{"История метаданных", "Metadata history", "Метадеректер тарихы"}[i]; m.dialog.title != want || !strings.Contains(m.dialog.choices[0].detail, [3]string{"Название: ", "Title: ", "Атауы: "}[i]+"Тестовая книга → Қазақша кітап") {
				t.Fatalf("history labels or original values incorrect: %+v", m.dialog)
			}
		})
	}
}

func TestCatalogScreenStatusLanguage(t *testing.T) {
	for i, language := range []string{"ru", "en", "kk"} {
		t.Run(language, func(t *testing.T) {
			screen := newObserved(120, 30)
			if err := screen.Init(); err != nil {
				t.Fatal(err)
			}
			defer screen.Fini()
			m := newModel(nil, screen, t.Context(), func() {})
			m.cfg.Appearance.Language = language
			m.view = collectionsView
			m.collections = []catalog.Collection{{Name: "Қазақша сөре", Query: "language=kk"}}
			m.render()
			frame := waitFrame(t, screen, [3]string{"Полки и сохранённые запросы", "Shelves and saved searches", "Сөрелер мен сақталған сұраулар"}[i])
			if !strings.Contains(frame, "Қазақша сөре") || !strings.Contains(frame, [3]string{"умная подборка", "smart selection", "ақылды топтама"}[i]) {
				t.Fatalf("collection frame wrong: %s", frame)
			}
			if got := m.bookCountUnit(1); got != [3]string{"книга", "book", "кітап"}[i] {
				t.Fatalf("single book unit: %s", got)
			}
			if got := m.bookCountUnit(2); got != [3]string{"книги", "books", "кітап"}[i] {
				t.Fatalf("two book unit: %s", got)
			}
			if got := m.availabilityName("missing"); got != [3]string{"Файл не найден", "File not found", "Файл табылмады"}[i] {
				t.Fatalf("file status not localized: %s", got)
			}
			m.view = jobsView
			m.jobList = []jobs.Snapshot{
				{Kind: "scan", Title: "Индексация · Қазақша · сөре", State: "queued", Phase: "presence", Message: "Архив 001.zip"},
				{Kind: "custom", Title: "Индексация · custom job", State: "running", Phase: "vendor-phase", Error: "RAW details: книга.pdf"},
				{Kind: "scan", Title: "Индексация · Другой каталог", State: "running", Phase: "catalog", Message: "Каталог сохранён", MessageEN: "Catalog saved", MessageKK: "Каталог сақталды"},
			}
			m.render()
			frame = waitFrame(t, screen, [3]string{"Фоновая обработка", "Background tasks", "Фондық тапсырмалар"}[i])
			for _, want := range []string{
				[3]string{"В очереди", "Queued", "Кезекте"}[i],
				[3]string{"Индексация", "Indexing", "Индекстеу"}[i] + " · Қазақша · сөре",
				[3]string{"Проверка наличия файлов", "Checking file availability", "Файлдардың бар-жоғын тексеру"}[i],
				"Архив 001.zip", "Индексация · custom job", "vendor-phase", "RAW details: книга.pdf",
				[3]string{"Каталог сохранён", "Catalog saved", "Каталог сақталды"}[i],
			} {
				if !strings.Contains(frame, want) {
					t.Fatalf("job display lost %q: %s", want, frame)
				}
			}
		})
	}
}
