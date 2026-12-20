package tui

import (
	"context"
	"testing"

	"github.com/gdamore/tcell/v2"
	"libreshelf/book"
	"libreshelf/config"

	"libreshelf/catalog"
	"libreshelf/service"
	"libreshelf/source"
)

func TestLocalFormValidationUsesInterfaceLanguage(t *testing.T) {
	app, _ := newApp(t)
	cases := []struct {
		name  string
		open  func(*model)
		input map[string]string
		want  [3]string
	}{
		{"metadata title", func(m *model) { m.metadataForm(catalog.Record{}) }, nil,
			[3]string{"название не может быть пустым", "the title cannot be empty", "атауы бос болмауы керек"}},
		{"series number", func(m *model) { m.metadataForm(catalog.Record{}) }, map[string]string{"title": "Книга"},
			[3]string{"номер в серии должен быть числом", "the series number must be a number", "сериядағы нөмір сан болуы керек"}},
		{"OPDS source", func(m *model) { m.sourceForm(nil) }, map[string]string{"kind": "opds", "pages": "0"},
			[3]string{"укажите URL OPDS", "enter the OPDS URL", "OPDS URL мекенжайын көрсетіңіз"}},
		{"file source", func(m *model) { m.sourceForm(nil) }, map[string]string{"kind": "files", "pages": "0"},
			[3]string{"укажите путь источника", "enter the source path", "дереккөз жолын көрсетіңіз"}},
		{"OPDS query", func(m *model) { m.feed = &source.Feed{}; m.searchOPDS() }, nil,
			[3]string{"введите запрос", "enter a search query", "іздеу сұрауын енгізіңіз"}},
		{"notes filename", func(m *model) { m.exportNotesForm() }, nil,
			[3]string{"укажите имя файла", "enter a filename", "файл атауын көрсетіңіз"}},
		{"notes current", func(m *model) { m.exportNotesForm() }, map[string]string{"path": "notes.md", "scope": "current"},
			[3]string{"сначала откройте книгу", "open a book first", "алдымен кітапты ашыңыз"}},
		{"original export", func(m *model) { m.exportBookForm("", catalog.Record{}) }, nil,
			[3]string{"укажите файл назначения", "enter the destination file", "мақсатты файлды көрсетіңіз"}},
		{"backup", func(m *model) { m.backupForm() }, nil,
			[3]string{"укажите новый файл резервной копии", "enter a new backup filename", "жаңа сақтық көшірме файлын көрсетіңіз"}},
		{"restore", func(m *model) { m.restoreForm(service.RestoreMerge) }, nil,
			[3]string{"укажите файл копии и каталог назначения", "enter the backup file and destination directory", "сақтық көшірме файлын және мақсатты қалтаны көрсетіңіз"}},
		{"rebind", func(m *model) { m.rebindSourceForm(source.Definition{Kind: "files"}) }, nil,
			[3]string{"укажите новый путь источника или архивов", "enter the new source or archive path", "дереккөздің немесе архивтердің жаңа жолын көрсетіңіз"}},
		{"numeric setting", func(m *model) { m.editSetting(config.Field{Path: "library.page_size", Type: "number"}) }, map[string]string{"value": "invalid"},
			[3]string{"ожидается числовое значение", "a numeric value is required", "сандық мәнді енгізу керек"}},
		{"highlight color", func(m *model) {
			m.document = &book.Document{Capabilities: book.Capabilities{Text: true}, Chapters: []book.Chapter{{Blocks: []book.Block{{Text: "Test"}}}}}
			m.highlightForm()
		}, map[string]string{"color": "invalid"},
			[3]string{"выберите blue, yellow, green или pink", "choose blue, yellow, green or pink", "blue, yellow, green немесе pink таңдаңыз"}},
		{"library text query", func(m *model) {
			m.openTextSearch("")
			task := <-m.tasks
			defer task.cancel()
			value, err := task.run(task.ctx)
			task.done(m, value, err)
		}, nil,
			[3]string{"введите запрос для поиска по текстам библиотеки", "enter a query to search the library texts", "кітапхана мәтіндері бойынша іздеу сұрауын енгізіңіз"}},
	}
	for i, language := range []string{"ru", "en", "kk"} {
		for _, test := range cases {
			t.Run(language+"/"+test.name, func(t *testing.T) {
				m := newModel(app, nil, context.Background(), func() {})
				m.cfg.Appearance.Language = language
				test.open(m)
				form := m.dialog
				if form == nil || form.kind != "form" {
					t.Fatalf("the validation form did not open: %+v", form)
				}
				for field := range form.fields {
					form.fields[field].value = newInput(test.input[form.fields[field].key])
				}
				m.dialogKey(tcell.NewEventKey(tcell.KeyCtrlS, 0, tcell.ModNone))
				if m.dialog != form || form.err != test.want[i] {
					t.Fatalf("got %q, want %q", form.err, test.want[i])
				}
			})
		}
	}
}
