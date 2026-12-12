package tui

import (
	"libreshelf/catalog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestTerminalNoteTagsEditFilterAndExport(t *testing.T) {
	app, id := newApp(t)
	const title = "РедактируемаяЗапись"
	const text = "Исходный текст заметки"
	note, err := app.Catalog.AddAnnotation(t.Context(), id, catalog.Annotation{Kind: "note", Title: title, Text: text, Tags: []string{"старый"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Catalog.AddAnnotation(t.Context(), id, catalog.Annotation{Kind: "note", Title: "ЧужаяЗапись", Text: "Другая заметка", Tags: []string{"Русский язык"}}); err != nil {
		t.Fatal(err)
	}
	s, done, _ := runObserved(t, app, 130, 34)
	waitFrame(t, s, "Тестовая книга")
	s.key(tcell.KeyF4)
	waitFrame(t, s, title)
	s.typeText("/")
	s.typeText(title)
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Заметки  ·  1")
	s.typeText("t")
	waitFrame(t, s, "Теги заметки")
	s.key(tcell.KeyCtrlA)
	s.typeText(" Русский , Çédille , русский ")
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Теги заметки сохранены")
	stored, err := app.Catalog.GetAnnotation(t.Context(), note.ID)
	if err != nil || !slices.Equal(stored.Tags, []string{"Русский", "Çédille"}) || stored.Text != text {
		t.Fatalf("сохранение тегов или текста: %+v, %v", stored, err)
	}
	s.typeText("/")
	s.key(tcell.KeyCtrlA)
	s.key(tcell.KeyBackspace2)
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Заметки  ·  2")
	s.typeText("g")
	waitFrame(t, s, "Отбор заметок по тегу")
	s.typeText("РУССКИЙ")
	s.key(tcell.KeyCtrlS)
	filtered := waitFrame(t, s, "Заметки  ·  1  ·  Тег: РУССКИЙ")
	if !strings.Contains(filtered, title) || strings.Contains(filtered, "ЧужаяЗапись") {
		t.Fatalf("отбор тега сработал как поиск по подстроке:\n%s", filtered)
	}
	output := filepath.Join(t.TempDir(), "tags.md")
	s.typeText("x")
	waitFrame(t, s, "Экспорт заметок и закладок")
	s.key(tcell.KeyCtrlA)
	s.typeText(output)
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Экспортировано 2 записей")
	data, err := os.ReadFile(output)
	if err != nil || !strings.Contains(string(data), "Теги: Русский, Çédille") {
		t.Fatalf("экспорт Markdown потерял теги: %s, %v", data, err)
	}
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}
