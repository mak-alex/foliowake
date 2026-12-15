package tui

import (
	"context"
	"errors"
	"fmt"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"io"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/jobs"
	"libreshelf/service"
	"libreshelf/source"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

type observedScreen struct {
	tcell.SimulationScreen
	frames        chan string
	ready         chan struct{}
	once          sync.Once
	width, height int
	capture       func([]tcell.SimCell, int, int, string)
}

func newObserved(w, h int) *observedScreen {
	return &observedScreen{SimulationScreen: tcell.NewSimulationScreen("UTF-8"), frames: make(chan string, 32), ready: make(chan struct{}), width: w, height: h}
}
func (s *observedScreen) Init() error {
	if err := s.SimulationScreen.Init(); err != nil {
		return err
	}
	s.SetSize(s.width, s.height)
	s.once.Do(func() { close(s.ready) })
	return nil
}
func (s *observedScreen) Show() {
	s.SimulationScreen.Show()
	cells, w, h := s.GetContents()
	var out strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := cells[y*w+x].Runes
			if len(r) == 0 {
				out.WriteRune(' ')
				continue
			}
			out.WriteString(string(r))
			width := runewidth.RuneWidth(r[0])
			if width > 1 {
				x += width - 1
			}
		}
		out.WriteByte('\n')
	}
	frame := out.String()
	if s.capture != nil {
		s.capture(cells, w, h, frame)
	}
	select {
	case s.frames <- frame:
	default:
		select {
		case <-s.frames:
		default:
		}
		select {
		case s.frames <- frame:
		default:
		}
	}
}
func (s *observedScreen) key(key tcell.Key) { s.InjectKey(key, 0, tcell.ModNone) }
func (s *observedScreen) typeText(text string) {
	for _, r := range text {
		s.InjectKey(tcell.KeyRune, r, tcell.ModNone)
	}
}
func waitFrame(t *testing.T, s *observedScreen, fragment string) string {
	t.Helper()
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	last := ""
	for {
		select {
		case frame := <-s.frames:
			last = frame
			if strings.Contains(frame, fragment) {
				return frame
			}
		case <-timer.C:
			t.Fatalf("screen never showed %q; last frame:\n%s", fragment, last)
			return ""
		}
	}
}
func waitDone(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("TUI did not release workers and PollEvent")
		return nil
	}
}
func newApp(t *testing.T) (*service.App, string) {
	t.Helper()
	root := t.TempDir()
	app, e := service.New(context.Background(), service.Options{DataDir: filepath.Join(root, "data")})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { app.Close() })
	folder := filepath.Join(root, "books")
	if e = os.MkdirAll(folder, 0700); e != nil {
		t.Fatal(e)
	}
	filename := filepath.Join(folder, "Тестовая книга.txt")
	var text strings.Builder
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&text, "Читаемая строка %d. Русский текст и 中文, é.\n\n", i)
	}
	if e = os.WriteFile(filename, []byte(text.String()), 0600); e != nil {
		t.Fatal(e)
	}
	definition, e := app.SaveSource(source.Definition{ID: "local", Kind: "files", Name: "Локальная коллекция", Path: folder, Enabled: true, Recursive: true})
	if e != nil {
		t.Fatal(e)
	}
	entry := source.Entry{SourceID: definition.ID, Key: "sample", Location: source.Locator{Path: filename}, Format: "txt", Availability: "present", Metadata: book.Metadata{Title: "Тестовая книга", Authors: []string{"Иван Тестов"}, Language: "ru", Genres: []string{"sf_fantasy"}}}
	if e = app.Catalog.UpsertBatch(context.Background(), []source.Entry{entry}, 0); e != nil {
		t.Fatal(e)
	}
	return app, catalog.ID(definition.ID, entry.Key)
}
func runObserved(t *testing.T, app *service.App, w, h int) (*observedScreen, chan error, context.CancelFunc) {
	t.Helper()
	s := newObserved(w, h)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- RunScreen(ctx, app, s) }()
	t.Cleanup(cancel)
	select {
	case <-s.ready:
	case <-time.After(2 * time.Second):
		t.Fatal("screen was not initialized")
	}
	return s, done, cancel
}

func TestSimulationShellLanguageAndNavigation(t *testing.T) {
	for _, tc := range []struct{ language, tab, library, search, found, settings, commands, notes, help string }{
		{"ru", "F8 Настр.", "Библиотека", "/ Поиск книг:", "Найдено: 1", "Настройки", "Команды", "Заметки", "LibreShelf · клавиши"},
		{"en", "F8 Settings", "Library", "/ Search books:", "Found: 1", "Settings", "Commands", "Notes", "LibreShelf · keys"},
		{"kk", "F8 Баптау", "Кітапхана", "/ Кітап іздеу:", "Табылды: 1", "Баптаулар", "Пәрмендер", "Жазбалар", "LibreShelf · пернелер"},
	} {
		t.Run(tc.language, func(t *testing.T) {
			app, _ := newApp(t)
			cfg := app.Config()
			cfg.Appearance.Language = tc.language
			if err := app.SaveSettings(cfg); err != nil {
				t.Fatal(err)
			}
			screen, done, _ := runObserved(t, app, 100, 30)
			frame := waitFrame(t, screen, "Тестовая книга")
			lines := strings.Split(frame, "\n")
			if !strings.HasPrefix(strings.TrimSpace(lines[2]), tc.library) || !strings.Contains(lines[3], tc.search) {
				t.Fatalf("оболочка должна использовать %s:\n%s", tc.language, frame)
			}
			tab := strings.Index(lines[1], tc.tab)
			if tab < 0 {
				t.Fatalf("в строке вкладок нет %q: %q", tc.tab, lines[1])
			}
			// Правая граница локализованной вкладки должна открывать настройки.
			x := displayWidth(lines[1][:tab]) + displayWidth(tc.tab) - 1
			screen.InjectMouse(x, 1, tcell.Button1, tcell.ModNone)
			waitFrame(t, screen, "\n "+tc.settings+" ")
			screen.key(tcell.KeyF2)
			waitFrame(t, screen, tc.search)
			screen.typeText("/")
			screen.typeText("Тестовая")
			screen.key(tcell.KeyEnter)
			waitFrame(t, screen, tc.found)
			screen.key(tcell.KeyCtrlK)
			waitFrame(t, screen, tc.commands)
			screen.key(tcell.KeyDown)
			screen.key(tcell.KeyDown)
			screen.key(tcell.KeyEnter)
			waitFrame(t, screen, "\n "+tc.notes+"  ·")
			screen.key(tcell.KeyF1)
			waitFrame(t, screen, tc.help)
			screen.key(tcell.KeyEsc)
			screen.key(tcell.KeyCtrlQ)
			if err := waitDone(t, done); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSimulationReaderLanguage(t *testing.T) {
	for _, tc := range []struct {
		language, position, contents, search, missing, found            string
		bookmark, newNote, emptyNote, savedNote, annotations, notesList string
		bookmarkKind                                                    string
	}{
		{"ru", "Глава 1/1 · блок 1", "Оглавление", "/ Поиск в книге:", "В тексте книги совпадений нет", "Найдено 1 совпадений", "Закладка сохранена", "Новая заметка", "введите текст заметки", "Заметка сохранена", "Закладки и заметки книги", "Заметки, цитаты, закладки", "закладка"},
		{"en", "Chapter 1/1 · block 1", "Contents", "/ Search this book:", "No matches in the book", "Matches found: 1", "Bookmark saved", "New note", "Enter the note text", "Note saved", "Book bookmarks and notes", "Notes, quotes and bookmarks", "bookmark"},
		{"kk", "Тарау 1/1 · блок 1", "Мазмұны", "/ Кітаптан іздеу:", "Кітап мәтінінде сәйкестік жоқ", "Табылған сәйкестік: 1", "Бетбелгі сақталды", "Жаңа жазба", "Жазба мәтінін енгізіңіз", "Жазба сақталды", "Кітаптың бетбелгілері мен жазбалары", "Жазбалар, дәйексөздер және бетбелгілер", "бетбелгі"},
	} {
		t.Run(tc.language, func(t *testing.T) {
			app, id := newApp(t)
			cfg := app.Config()
			cfg.Appearance.Language = tc.language
			if err := app.SaveSettings(cfg); err != nil {
				t.Fatal(err)
			}
			screen, done, _ := runObserved(t, app, 100, 30)
			waitFrame(t, screen, "Тестовая книга")
			screen.key(tcell.KeyEnter)
			waitFrame(t, screen, tc.position)
			screen.typeText("t")
			waitFrame(t, screen, tc.contents)
			screen.key(tcell.KeyEsc)
			screen.typeText("/")
			waitFrame(t, screen, tc.search)
			screen.typeText("never found")
			screen.key(tcell.KeyEnter)
			waitFrame(t, screen, tc.missing)
			screen.typeText("/")
			screen.key(tcell.KeyCtrlA)
			screen.typeText("строка 41")
			screen.key(tcell.KeyEnter)
			if frame := waitFrame(t, screen, tc.found); !strings.Contains(frame, "Читаемая строка 41") {
				waitFrame(t, screen, "Читаемая строка 41")
			}
			screen.typeText("b")
			waitFrame(t, screen, tc.bookmark)
			screen.typeText("n")
			waitFrame(t, screen, tc.newNote)
			screen.key(tcell.KeyCtrlS)
			waitFrame(t, screen, tc.emptyNote)
			const note = "Заметка: оқу, read"
			screen.typeText(note)
			screen.key(tcell.KeyCtrlS)
			waitFrame(t, screen, tc.savedNote)
			screen.key(tcell.KeyHome)
			waitFrame(t, screen, "Читаемая строка 0.")
			screen.typeText("B")
			if frame := waitFrame(t, screen, tc.annotations); !strings.Contains(frame, " · "+tc.bookmarkKind+" ") {
				waitFrame(t, screen, " · "+tc.bookmarkKind+" ")
			}
			screen.key(tcell.KeyEnter)
			waitFrame(t, screen, "Читаемая строка 41")
			screen.key(tcell.KeyF4)
			if frame := waitFrame(t, screen, tc.notesList); !strings.Contains(frame, note) {
				waitFrame(t, screen, note)
			}
			screen.key(tcell.KeyCtrlQ)
			if err := waitDone(t, done); err != nil {
				t.Fatal(err)
			}
			annotations, err := app.Catalog.Annotations(t.Context(), id, "", "")
			if err != nil || len(annotations) != 2 {
				t.Fatalf("annotations = %+v, %v", annotations, err)
			}
			for _, a := range annotations {
				if a.Position.ContentID == "" || a.Position.Block == 0 || (a.Kind == "note" && a.Text != note) {
					t.Fatalf("annotation data changed: %+v", a)
				}
			}
			record, err := app.Catalog.Get(t.Context(), id)
			if err != nil || record.State.Position.Block != annotations[0].Position.Block {
				t.Fatalf("reading position = %+v, %v", record.State.Position, err)
			}
		})
	}
}

func TestSimulationSearchReadNoteSettingsQuit(t *testing.T) {
	app, id := newApp(t)
	s, done, _ := runObserved(t, app, 100, 30)
	waitFrame(t, s, "Тестовая книга")
	s.typeText("/")
	s.typeText("Тестовая")
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Найдено: 1")
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Читаемая строка 0")
	s.key(tcell.KeyDown)
	s.key(tcell.KeyDown)
	s.key(tcell.KeyDown)
	s.typeText("n")
	waitFrame(t, s, "Новая заметка")
	s.typeText("Содержательная заметка из TUI")
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Заметка сохранена")
	s.typeText("b")
	waitFrame(t, s, "Закладка сохранена")
	s.key(tcell.KeyF8)
	waitFrame(t, s, "Внешний вид")
	s.key(tcell.KeyEnter)
	s.typeText(" ")
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Настройки сохранены")
	if app.Config().Appearance.Theme != "light" {
		t.Fatalf("settings not persisted: %+v", app.Config().Appearance)
	}
	s.key(tcell.KeyCtrlQ)
	if e := waitDone(t, done); e != nil {
		t.Fatal(e)
	}
	annotations, e := app.Catalog.Annotations(context.Background(), id, "", "")
	if e != nil {
		t.Fatal(e)
	}
	if len(annotations) != 2 {
		t.Fatalf("want note and bookmark: %+v", annotations)
	}
	record, e := app.Catalog.Get(context.Background(), id)
	if e != nil {
		t.Fatal(e)
	}
	if record.State.Position.ContentID == "" || record.State.Position.Block == 0 {
		t.Fatalf("position not persisted: %+v", record.State.Position)
	}
	if !strings.Contains(record.Metadata.Title, "Тестовая книга") {
		t.Fatalf("human title replaced by cache name: %q", record.Metadata.Title)
	}
}

func TestSimulationCollectionsMetadataAndFilters(t *testing.T) {
	app, id := newApp(t)
	s, done, _ := runObserved(t, app, 80, 24)
	waitFrame(t, s, "Тестовая книга")
	s.key(tcell.KeyF5)
	waitFrame(t, s, "Полки и сохранённые")
	s.typeText("n")
	waitFrame(t, s, "Умный запрос")
	s.typeText("Моя полка")
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Коллекция сохранена")
	s.key(tcell.KeyF2)
	waitFrame(t, s, "Тестовая книга")
	s.typeText("a")
	waitFrame(t, s, "Моя полка")
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Книга добавлена")
	collections, e := app.Catalog.Collections(context.Background())
	if e != nil || len(collections) != 1 || collections[0].Count != 1 {
		t.Fatalf("collection membership: %+v %v", collections, e)
	}
	s.key(tcell.KeyF2)
	waitFrame(t, s, "Тестовая книга")
	s.typeText("e")
	waitFrame(t, s, "Метаданные")
	s.key(tcell.KeyCtrlA)
	s.typeText("Отредактированное название")
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Ручные сведения сохранены")
	record, e := app.Catalog.Get(context.Background(), id)
	if e != nil || record.Metadata.Title != "Отредактированное название" {
		t.Fatalf("metadata: %+v %v", record, e)
	}
	s.typeText("f")
	waitFrame(t, s, "Комбинированные фильтры")
	s.key(tcell.KeyTab)
	s.typeText("en")
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Совпадений нет")
	s.key(tcell.KeyCtrlQ)
	if e := waitDone(t, done); e != nil {
		t.Fatal(e)
	}
}

func TestSimulationSmartCollectionUsesGUIParameters(t *testing.T) {
	app, _ := newApp(t)
	configuration := app.Config()
	configuration.Library.Languages = []string{"ru"}
	configuration.Library.ShowMissing = false
	if err := app.SaveSettings(configuration); err != nil {
		t.Fatal(err)
	}
	entry := source.Entry{SourceID: "local", Key: "english", Format: "txt", IndexDeleted: true, Availability: "present", Metadata: book.Metadata{Title: "English Selection", Language: "en"}}
	if err := app.Catalog.UpsertBatch(context.Background(), []source.Entry{entry}, 0); err != nil {
		t.Fatal(err)
	}
	_, err := app.Catalog.SaveCollection(context.Background(), catalog.Collection{Name: "Из GUI", Query: "q=English&format=txt&index_deleted=true&availability=present&favorite=false"})
	if err != nil {
		t.Fatal(err)
	}
	s, done, _ := runObserved(t, app, 100, 30)
	waitFrame(t, s, "Тестовая книга")
	s.key(tcell.KeyF5)
	waitFrame(t, s, "Из GUI")
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "English Selection")
	s.typeText("c")
	waitFrame(t, s, "Умный запрос")
	s.key(tcell.KeyCtrlA)
	s.typeText("Из TUI")
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Коллекция сохранена")
	collections, err := app.Catalog.Collections(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, collection := range collections {
		if collection.Name != "Из TUI" {
			continue
		}
		found = true
		values, err := url.ParseQuery(collection.Query)
		if err != nil {
			t.Fatal(err)
		}
		query, err := catalog.QueryFromValues(values)
		if err != nil || query.Q != "English" || query.IndexDeleted == nil || !*query.IndexDeleted || query.Favorite == nil || *query.Favorite || len(query.Languages) != 0 {
			t.Fatalf("GUI query was not preserved: %+v, %v, %q", query, err, collection.Query)
		}
		if values.Has("limit") || values.Has("offset") {
			t.Fatal("saved collection captured a transient page")
		}
	}
	if !found {
		t.Fatal("TUI collection was not saved")
	}
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestLegacySmartCollectionQueries(t *testing.T) {
	for _, raw := range []string{"Энергия E=mc²", `{"Q":"Энергия E=mc²","Languages":["ru"],"Limit":200,"Offset":180}`} {
		query, err := collectionQuery(raw, 24)
		if err != nil || query.Q != "Энергия E=mc²" || query.Limit != 24 || query.Offset != 0 {
			t.Fatalf("legacy query: %+v %v", query, err)
		}
		roundtrip, err := catalog.QueryFromValues(query.Values())
		if err != nil || roundtrip.Q != query.Q {
			t.Fatalf("canonical query: %+v %v", roundtrip, err)
		}
	}
	for _, raw := range []string{"language=%ZZ", "favorite=invalid", `{"Q":"x","unknown":true}`, `{"Q":"x"} {}`} {
		if _, err := collectionQuery(raw, 24); err == nil {
			t.Errorf("invalid collection query accepted: %s", raw)
		}
	}
}

func TestSimulationOPDSAcquisitionUsesRealParser(t *testing.T) {
	app, _ := newApp(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /feed", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/atom+xml")
		_, _ = io.WriteString(w, `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom"><id>urn:local:test</id><title>Тестовый OPDS</title><entry><id>urn:book:remote</id><title>Удалённая книга</title><author><name>Автор</name></author><link rel="http://opds-spec.org/acquisition/open-access" type="text/plain" href="/book.txt"/></entry></feed>`)
	})
	mux.HandleFunc("GET /book.txt", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "Удалённая книга\n\nОтдельный абзац загруженной публикации.")
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	settings := app.Config()
	settings.Sources = []source.Definition{{ID: "remote", Kind: "opds", Name: "OPDS пример", URL: server.URL + "/feed", Enabled: true}}
	if e := app.SaveSettings(settings); e != nil {
		t.Fatal(e)
	}
	s, done, _ := runObserved(t, app, 100, 30)
	waitFrame(t, s, "Тестовая книга")
	s.key(tcell.KeyF6)
	waitFrame(t, s, "OPDS пример")
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Удалённая книга")
	s.typeText("a")
	waitFrame(t, s, "Книга добавлена в библиотеку")
	page, e := app.Catalog.Search(context.Background(), catalog.Query{Q: "Удалённая", Limit: 10})
	if e != nil || len(page.Items) != 1 || page.Items[0].Availability != "present" || page.Items[0].Location.Archive == "" {
		t.Fatalf("OPDS acquisition: %+v %v", page, e)
	}
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Отдельный абзац загруженной публикации.")
	s.key(tcell.KeyCtrlQ)
	if e := waitDone(t, done); e != nil {
		t.Fatal(e)
	}
}

func TestSimulationCancellationReleasesGoroutines(t *testing.T) {
	before := runtime.NumGoroutine()
	app, _ := newApp(t)
	s, done, cancel := runObserved(t, app, 140, 35)
	waitFrame(t, s, "Тестовая книга")
	cancel()
	if e := waitDone(t, done); !errors.Is(e, context.Canceled) {
		t.Fatalf("cancel returned %v", e)
	}
	app.Close()
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before+3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before+3 {
		t.Fatalf("goroutines before=%d after=%d", before, after)
	}
}

func TestAllSchemaSettingsAccessibleAndStrictJSON(t *testing.T) {
	c := config.Default()
	m := newModel(nil, nil, context.Background(), func() {})
	for _, group := range config.Schema() {
		for _, field := range group.Fields {
			raw, e := configValue(c, field.Path)
			if e != nil {
				t.Fatalf("%s: %v", field.Path, e)
			}
			if e = m.setSetting(field.Path, raw); e != nil {
				t.Fatalf("editable %s: %v", field.Path, e)
			}
		}
	}
	if e := m.settings.Validate(); e != nil {
		t.Fatal(e)
	}
	if e := m.setSetting("reader", []byte(`{"not_a_reader_option":1}`)); e == nil {
		t.Fatal("unknown JSON field silently discarded")
	}
	if _, e := strictConfig([]byte(`{} {}`)); e == nil {
		t.Fatal("multiple JSON values accepted")
	}
	legacy, err := strictConfig([]byte(`{"reader":{"theme":"dark"}}`))
	if err != nil || legacy.Reader.Alignment != "left" || legacy.Reader.Theme != "dark" {
		t.Fatalf("параметры чтения из прежнего JSON: %+v, %v", legacy.Reader, err)
	}
}

func TestReaderWrapPreservesCJKOffsetsAndCancellation(t *testing.T) {
	block := book.Block{ID: "b", Kind: "paragraph", Text: "Русский 中文 текст é и продолжение."}
	lines, e := layoutChapter(context.Background(), book.Chapter{Blocks: []book.Block{block}}, 10)
	if e != nil {
		t.Fatal(e)
	}
	for _, line := range lines {
		if displayWidth(line.text) > 10 {
			t.Fatalf("wide line: %q width=%d", line.text, displayWidth(line.text))
		}
		if line.block >= 0 {
			runes := []rune(block.Text)
			if !strings.HasPrefix(string(runes[line.offset:]), line.text) {
				t.Fatalf("wrong offset %+v", line)
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := layoutChapter(ctx, book.Chapter{Blocks: []book.Block{block}}, 10); !errors.Is(e, context.Canceled) {
		t.Fatalf("layout cancellation: %v", e)
	}
}

func TestReaderRelayoutKeepsStoredTextAnchor(t *testing.T) {
	app, id := newApp(t)
	prefix := "Начало исходного блока " + strings.Repeat("пример ", 9)
	const quote = "Точное место чтения и 中文."
	path := filepath.Join(app.Config().Sources[0].Path, "Тестовая книга.txt")
	if err := os.WriteFile(path, []byte(prefix+quote), 0600); err != nil {
		t.Fatal(err)
	}
	session, err := app.OpenBook(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	start := book.Position{ContentID: session.ContentID, Offset: len([]rune(prefix)), Quote: quote}
	if _, err := app.Catalog.PatchState(t.Context(), id, statePosition(start)); err != nil {
		t.Fatal(err)
	}
	s, done, _ := runObserved(t, app, 132, 30)
	waitFrame(t, s, "Тестовая книга")
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Начало исходного блока")
	s.SetSize(80, 30)
	s.PostEventWait(tcell.NewEventResize(80, 30))
	for strings.Contains(waitFrame(t, s, "Точное место чтения"), "Начало исходного блока") {
	}
	s.key(tcell.KeyEscape)
	waitFrame(t, s, "Enter читать")
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
	record, err := app.Catalog.Get(t.Context(), id)
	if err != nil || record.State.Position != start {
		t.Fatalf("перевёрстка изменила позицию: %+v, %v", record.State.Position, err)
	}
}

func TestSimulationSourceScanPauseCancelAndExport(t *testing.T) {
	app, id := newApp(t)
	record, e := app.Catalog.Get(context.Background(), id)
	if e != nil {
		t.Fatal(e)
	}
	s, done, _ := runObserved(t, app, 100, 30)
	waitFrame(t, s, "Тестовая книга")
	s.key(tcell.KeyF6)
	waitFrame(t, s, "Локальная коллекция")
	s.typeText("n")
	waitFrame(t, s, "Источник коллекции")
	s.key(tcell.KeyTab)
	s.typeText("Вторая папка")
	s.key(tcell.KeyTab)
	s.typeText(filepath.Dir(record.Location.Path))
	s.key(tcell.KeyCtrlS)
	preview := waitFrame(t, s, "Подключить источник?")
	if !strings.Contains(preview, "Записей в выборке: 1") || len(app.Config().Sources) != 1 {
		t.Fatalf("предпросмотр источника: %s", preview)
	}
	s.typeText("y")
	waitFrame(t, s, "Источник сохранён")
	waitFrame(t, s, "Вторая папка")
	s.key(tcell.KeyEnd)
	s.typeText("s")
	waitFrame(t, s, "Индексация поставлена")
	jobsNow := app.Jobs.List()
	if len(jobsNow) == 0 {
		t.Fatal("scan was not submitted")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	snapshot, e := app.Jobs.Wait(ctx, jobsNow[0].ID)
	if e != nil || snapshot.State != "completed" {
		t.Fatalf("scan: %+v %v", snapshot, e)
	}
	s.key(tcell.KeyF7)
	waitFrame(t, s, "Завершено")
	job, e := app.Jobs.Submit("test", "Тест паузы", "", func(ctx context.Context, p *jobs.Progress) error {
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			if e := p.Checkpoint(); e != nil {
				return e
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
				p.Report("test", 1, 0, "Работа для проверки управления")
			}
		}
	})
	if e != nil {
		t.Fatal(e)
	}
	waitFrame(t, s, "Тест паузы")
	s.key(tcell.KeyHome)
	s.typeText("p")
	waitFrame(t, s, "Приостановлено")
	s.typeText("r")
	waitFrame(t, s, "Выполняется")
	s.typeText("c")
	waitFrame(t, s, "Отменено")
	snapshot, e = app.Jobs.Wait(ctx, job.ID)
	if e != nil || snapshot.State != "cancelled" {
		t.Fatalf("controlled job: %+v %v", snapshot, e)
	}
	if _, e = app.Catalog.AddAnnotation(context.Background(), id, catalog.Annotation{Kind: "note", Title: "Экспортная запись", Text: "Текст экспорта"}); e != nil {
		t.Fatal(e)
	}
	s.key(tcell.KeyF4)
	waitFrame(t, s, "Экспортная запись")
	s.typeText("x")
	waitFrame(t, s, "Экспорт заметок")
	destination := filepath.Join(t.TempDir(), "notes.json")
	s.key(tcell.KeyCtrlA)
	s.typeText(destination)
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Экспортировано 1")
	data, e := os.ReadFile(destination)
	if e != nil || !strings.Contains(string(data), "Текст экспорта") {
		t.Fatalf("exported notes: %s %v", data, e)
	}
	s.key(tcell.KeyCtrlQ)
	if e = waitDone(t, done); e != nil {
		t.Fatal(e)
	}
}

func TestSimulationSettingsValidationPreservesStoredValues(t *testing.T) {
	app, _ := newApp(t)
	before := app.Config().Reader.FontSize
	s, done, _ := runObserved(t, app, 80, 24)
	waitFrame(t, s, "Тестовая книга")
	s.key(tcell.KeyF8)
	waitFrame(t, s, "Внешний вид")
	s.key(tcell.KeyDown)
	s.key(tcell.KeyDown)
	s.key(tcell.KeyEnter)
	s.key(tcell.KeyDown)
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Размер шрифта")
	s.key(tcell.KeyCtrlA)
	s.typeText("2")
	s.key(tcell.KeyCtrlS)
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "размер шрифта")
	if app.Config().Reader.FontSize != before {
		t.Fatal("invalid draft changed persisted configuration")
	}
	s.key(tcell.KeyEnter)
	s.key(tcell.KeyCtrlA)
	s.typeText("24")
	s.key(tcell.KeyCtrlS)
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Настройки сохранены")
	if app.Config().Reader.FontSize != 24 {
		t.Fatal("valid setting was not saved")
	}
	s.key(tcell.KeyCtrlQ)
	if e := waitDone(t, done); e != nil {
		t.Fatal(e)
	}
}
