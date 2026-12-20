package tui

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/service"
	"libreshelf/source"
)

func TestCommonDialogsUseInterfaceLanguage(t *testing.T) {
	app, _ := newApp(t)
	cases := []struct {
		name   string
		open   func(*model)
		title  [3]string
		labels [3][]string
	}{
		{"metadata", func(m *model) {
			m.metadataForm(catalog.Record{Metadata: book.Metadata{Title: "Книга қазақша"}})
		},
			[3]string{"Метаданные · ручная правка", "Metadata · edit manually", "Метадеректер · қолмен өңдеу"},
			[3][]string{
				{"Название", "Авторы", "Язык", "Жанры", "Серия", "Номер в серии", "Аннотация", "Издатель", "Год", "ISBN"},
				{"Title", "Authors", "Language", "Genres", "Series", "Series number", "Description", "Publisher", "Year", "ISBN"},
				{"Атауы", "Авторлар", "Тіл", "Жанрлар", "Серия", "Сериядағы нөмір", "Сипаттама", "Баспагер", "Жыл", "ISBN"},
			}},
		{"source", func(m *model) { m.sourceForm(nil) },
			[3]string{"Источник коллекции", "Collection source", "Жинақ дереккөзі"},
			[3][]string{
				{"Тип", "Название", "Локальный путь", "Папка ZIP", "URL OPDS", "Включён", "Подкаталоги", "Удалённые INPX", "Предел OPDS-страниц", "Форматы"},
				{"Type", "Name", "Local path", "ZIP folder", "OPDS URL", "Enabled", "Subdirectories", "Deleted INPX entries", "OPDS page limit", "Formats"},
				{"Түрі", "Атауы", "Жергілікті жол", "ZIP қалтасы", "OPDS URL", "Қосылған", "Ішкі қалталар", "Жойылған INPX жазбалары", "OPDS беттерінің шегі", "Пішімдер"},
			}},
		{"OPDS", func(m *model) { m.feed = &source.Feed{}; m.searchOPDS() },
			[3]string{"Поиск в OPDS", "Search OPDS", "OPDS бойынша іздеу"},
			[3][]string{{"Запрос"}, {"Query"}, {"Сұрау"}}},
		{"notes export", func(m *model) { m.exportNotesForm() },
			[3]string{"Экспорт заметок и закладок", "Export notes and bookmarks", "Жазбалар мен бетбелгілерді экспорттау"},
			[3][]string{{"Файл", "Область"}, {"File", "Scope"}, {"Файл", "Ауқым"}}},
		{"rebind", func(m *model) { m.rebindSourceForm(source.Definition{Kind: "inpx", Path: "/books"}) },
			[3]string{"Перепривязка источника", "Relink source", "Дереккөзді қайта байланыстыру"},
			[3][]string{{"Новый локальный путь", "Новая папка ZIP"}, {"New local path", "New ZIP folder"}, {"Жаңа жергілікті жол", "Жаңа ZIP қалтасы"}}},
	}
	for i, language := range []string{"ru", "en", "kk"} {
		for _, test := range cases {
			t.Run(language+"/"+test.name, func(t *testing.T) {
				m := newModel(app, nil, context.Background(), func() {})
				m.cfg.Appearance.Language = language
				test.open(m)
				form := m.dialog
				if form == nil || form.title != test.title[i] {
					t.Fatalf("unexpected form: %+v, expected %q", form, test.title[i])
				}
				var labels []string
				for _, field := range form.fields {
					labels = append(labels, field.label)
				}
				if !slices.Equal(labels, test.labels[i]) {
					t.Fatalf("labels %q, want %q", labels, test.labels[i])
				}
				if test.name == "metadata" && string(form.fields[0].value.runes) != "Книга қазақша" {
					t.Fatal("metadata was translated")
				}
				if test.name == "source" {
					want := [3]string{"←/→ или пробел меняют значение", "←/→ or Space changes the value", "←/→ немесе бос орын мәнді өзгертеді"}
					if form.fields[0].help != want[i] || !slices.Equal(form.fields[0].options, []string{"auto", "files", "inpx", "opds"}) {
						t.Fatalf("wrong source choice: %+v", form.fields[0])
					}
				}
			})
		}
	}
}

func TestSourcePreviewAndNotesExportLanguage(t *testing.T) {
	app, bookID := newApp(t)
	const originalText = "Қазақша сөз, русский текст"
	if _, err := app.Catalog.AddAnnotation(t.Context(), bookID, catalog.Annotation{Kind: "note", Text: originalText, Tags: []string{"Тег"}, Position: book.Position{Fraction: 0.5}}); err != nil {
		t.Fatal(err)
	}
	var firstJSON []byte
	for i, language := range []string{"ru", "en", "kk"} {
		t.Run(language, func(t *testing.T) {
			m := newModel(app, nil, t.Context(), func() {})
			m.cfg.Appearance.Language = language
			preview := m.sourcePreviewDetails(service.SourcePreview{Type: "inpx", Definition: source.Definition{Path: "/Кітаптар/new.inpx"}, Sampled: 3, ArchivesPresent: 2, ArchivesMissing: 1}, "")
			for _, fragment := range []string{[3]string{"Тип: INPX", "Type: INPX", "Түрі: INPX"}[i], [3]string{"Записей в выборке: 3", "Sampled records: 3", "Іріктемедегі жазбалар: 3"}[i], "/Кітаптар/new.inpx"} {
				if !strings.Contains(preview, fragment) {
					t.Fatalf("source preview %q does not contain %q", preview, fragment)
				}
			}
			export := func(extension string) []byte {
				m := newModel(app, nil, t.Context(), func() {})
				m.cfg.Appearance.Language = language
				m.exportNotesForm()
				filename := filepath.Join(t.TempDir(), "notes"+extension)
				if err := m.dialog.onForm(map[string]string{"path": filename, "scope": "all"}); err != nil {
					t.Fatal(err)
				}
				task := <-m.tasks
				defer task.cancel()
				value, err := task.run(task.ctx)
				if err != nil || value != 1 {
					t.Fatalf("notes export returned %v, %v", value, err)
				}
				task.done(m, value, err)
				if m.dialog != nil || m.statusError {
					t.Fatalf("notes export did not finish: %s", m.status)
				}
				data, err := os.ReadFile(filename)
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			markdown := export(".md")
			for _, fragment := range []string{[3]string{"# LibreShelf — заметки", "# LibreShelf — notes", "# LibreShelf — жазбалар"}[i], [3]string{"Глава 1, блок 1", "Chapter 1, block 1", "1-тарау, 1-блок"}[i], [3]string{"Теги: Тег", "Tags: Тег", "Тегтер: Тег"}[i], originalText} {
				if !bytes.Contains(markdown, []byte(fragment)) {
					t.Fatalf("Markdown %s does not contain %q", markdown, fragment)
				}
			}
			json := export(".json")
			if i == 0 {
				firstJSON = json
			} else if !bytes.Equal(firstJSON, json) {
				t.Fatal("JSON export must remain independent of interface language")
			}
		})
	}
}

func TestSourceScreenAndOPDSNavigationLanguage(t *testing.T) {
	app, _ := newApp(t)
	for i, language := range []string{"ru", "en", "kk"} {
		t.Run(language, func(t *testing.T) {
			screen := newObserved(120, 30)
			if err := screen.Init(); err != nil {
				t.Fatal(err)
			}
			defer screen.Fini()
			m := newModel(app, screen, t.Context(), func() {})
			m.cfg.Appearance.Language = language
			m.view = sourcesView
			m.sources = []source.Definition{{ID: "source", Name: "Қазақша жинақ", Kind: "files", Path: "/Кітаптар", Enabled: true}}
			m.health["source"] = "offline"
			m.render()
			frame := waitFrame(t, screen, [3]string{"Подключённые источники", "Connected sources", "Қосылған дереккөздер"}[i])
			for _, fragment := range []string{"Қазақша жинақ", "/Кітаптар", [3]string{"недоступен", "offline", "қолжетімсіз"}[i]} {
				if !strings.Contains(frame, fragment) {
					t.Fatalf("source frame does not contain %q:\n%s", fragment, frame)
				}
			}
			m.feed = &source.Feed{Title: "Каталог қазақша", Links: []source.Link{{Rel: "next"}, {Rel: "section", Title: "Название источника"}}}
			m.render()
			frame = waitFrame(t, screen, [3]string{"Следующая страница", "Next page", "Келесі бет"}[i])
			if !strings.Contains(frame, "Каталог қазақша") || !strings.Contains(frame, "Название источника") {
				t.Fatalf("the provider's title was modified:\n%s", frame)
			}
		})
	}
}
