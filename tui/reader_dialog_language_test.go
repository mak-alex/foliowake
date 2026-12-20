package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"libreshelf/book"
	"libreshelf/catalog"
)

func TestReaderDialogsUseInterfaceLanguage(t *testing.T) {
	app, id := newApp(t)
	record, err := app.Catalog.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	for i, language := range []string{"ru", "en", "kk"} {
		t.Run(language, func(t *testing.T) {
			m := newModel(app, nil, t.Context(), func() {})
			m.cfg.Appearance.Language = language
			m.highlightForm()
			if want := [3]string{"Для выделения нужен готовый текстовый слой", "Highlighting requires a prepared text layer", "Белгілеу үшін дайын мәтін қабаты қажет"}[i]; m.status != want || !m.statusError {
				t.Fatalf("highlight warning = %q, want %q", m.status, want)
			}
			m.document = &book.Document{Capabilities: book.Capabilities{Text: true}, Chapters: []book.Chapter{{Title: "Қазақша тарау", Blocks: []book.Block{{Text: "Текст қазақша"}}}}}
			m.highlightForm()
			if want := [3]string{"Выделение текущего блока", "Highlight the current block", "Ағымдағы блокты белгілеу"}[i]; m.dialog.title != want {
				t.Fatalf("highlight dialog = %q, want %q", m.dialog.title, want)
			}
			if string(m.dialog.fields[3].value.runes) != "Текст қазақша" {
				t.Fatal("the selected book text changed")
			}
			m.editAnnotationTags(catalog.Annotation{Tags: []string{"Тег қазақша"}})
			if want := [3]string{"Теги заметки", "Note tags", "Жазба тегтері"}[i]; m.dialog.title != want || string(m.dialog.fields[0].value.runes) != "Тег қазақша" {
				t.Fatalf("wrong note-tags dialog %q or tag value", m.dialog.title)
			}
			m.filterAnnotationTag()
			if want := [3]string{"Отбор заметок по тегу", "Filter notes by tag", "Жазбаларды тег бойынша сүзу"}[i]; m.dialog.title != want {
				t.Fatalf("tag filter = %q, want %q", m.dialog.title, want)
			}
			m.document = &book.Document{Format: "pdf", Capabilities: book.Capabilities{FixedLayout: true}}
			m.showPageHandoff()
			if want := [3]string{"Для графического просмотра настройте Poppler", "Configure Poppler to view page images", "Бет суреттерін көру үшін Poppler баптаңыз"}[i]; m.status != want {
				t.Fatalf("PDF warning = %q, want %q", m.status, want)
			}
			m.document.Capabilities.PageRendering = true
			m.showPageHandoff()
			if want := [3]string{"Графический просмотр PDF · страница 1", "View PDF page image · page 1", "PDF бетінің суретін көру · 1-бет"}[i]; m.dialog.title != want || !strings.Contains(m.dialog.help, "--page 1") {
				t.Fatalf("wrong PDF dialog %q or launch command", m.dialog.title)
			}
			m.exportBookForm(id, record)
			if want := [3]string{"Экспорт исходной книги", "Export the original book", "Кітаптың түпнұсқасын экспорттау"}[i]; m.dialog.title != want {
				t.Fatalf("original export = %q, want %q", m.dialog.title, want)
			}
			m.textEncodingForm(record)
			if want := [3]string{"Настройка профиля", "Profile setting", "Профиль баптауы"}[i]; string(m.dialog.fields[0].value.runes) != want || m.dialog.fields[0].options[0] != want {
				t.Fatalf("encoding default = %q, want %q", m.dialog.fields[0].value.runes, want)
			}
		})
	}
}

func TestReaderLocalizedEncodingAndExportActions(t *testing.T) {
	app, id := newApp(t)
	for i, language := range []string{"ru", "en", "kk"} {
		t.Run(language, func(t *testing.T) {
			if _, err := app.SetTextEncoding(t.Context(), id, "windows-1251"); err != nil {
				t.Fatal(err)
			}
			record, err := app.Catalog.Get(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			m := newModel(app, nil, t.Context(), func() {})
			m.cfg.Appearance.Language = language
			m.textEncodingForm(record)
			m.dialog.fields[0].value = newInput([3]string{"Настройка профиля", "Profile setting", "Профиль баптауы"}[i])
			m.dialogKey(tcell.NewEventKey(tcell.KeyCtrlS, 0, tcell.ModNone))
			task := <-m.tasks
			defer task.cancel()
			value, err := task.run(task.ctx)
			if err != nil {
				t.Fatal(err)
			}
			task.done(m, value, err)
			record, err = app.Catalog.Get(t.Context(), id)
			if err != nil || record.TextEncoding != "" {
				t.Fatalf("localized profile option was stored as encoding: %q, %v", record.TextEncoding, err)
			}
			if want := [3]string{"Кодировка TXT сохранена · применяется при открытии книги", "TXT encoding saved · applies when opening the book", "TXT кодтауы сақталды · кітап ашылғанда қолданылады"}[i]; m.status != want {
				t.Fatalf("encoding success = %q, want %q", m.status, want)
			}

			m = newModel(app, nil, t.Context(), func() {})
			m.cfg.Appearance.Language = language
			m.exportBookForm(id, record)
			destination := filepath.Join(t.TempDir(), "existing.txt")
			if err := os.WriteFile(destination, []byte("existing"), 0600); err != nil {
				t.Fatal(err)
			}
			m.dialog.fields[0].value = newInput(destination)
			m.dialogKey(tcell.NewEventKey(tcell.KeyCtrlS, 0, tcell.ModNone))
			task = <-m.tasks
			defer task.cancel()
			value, err = task.run(task.ctx)
			task.done(m, value, err)
			if want := [3]string{"Заменить существующий файл?", "Replace the existing file?", "Бар файлды ауыстыру керек пе?"}[i]; m.dialog == nil || m.dialog.kind != "confirm" || m.dialog.title != want {
				t.Fatalf("expected a localized replacement confirmation: %+v", m.dialog)
			}
			if data, err := os.ReadFile(destination); err != nil || string(data) != "existing" {
				t.Fatalf("destination changed before confirmation: %q, %v", data, err)
			}
		})
	}
}

func TestReaderLayoutLimitUsesInterfaceLanguage(t *testing.T) {
	for i, language := range []string{"ru", "en", "kk"} {
		t.Run(language, func(t *testing.T) {
			screen := newObserved(100, 30)
			if err := screen.Init(); err != nil {
				t.Fatal(err)
			}
			defer screen.Fini()
			m := newModel(nil, screen, t.Context(), func() {})
			m.cfg.Appearance.Language = language
			m.document = &book.Document{Chapters: []book.Chapter{{}}}
			m.requestLayout()
			task := <-m.tasks
			defer task.cancel()
			task.done(m, nil, errLayoutLimit)
			if want := [3]string{"раздел превышает предел терминальной вёрстки", "The section exceeds the terminal layout limit", "Бөлім терминалда беттеу шегінен асып кетті"}[i]; m.status != want || !m.statusError {
				t.Fatalf("layout warning = %q, want %q", m.status, want)
			}
		})
	}
}
