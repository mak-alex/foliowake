package tui

import (
	"libreshelf/book"
	"libreshelf/catalog"
	"os"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestAnnotationNavigationAfterTextReplacement(t *testing.T) {
	const quote = "Читаемая строка 49."
	for _, test := range []struct {
		name, extra string
		wide        bool
	}{
		{name: "однозначная цитата", wide: true},
		{name: "повторяющаяся цитата", extra: "\n\nДругая сцена: " + quote},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, id := newApp(t)
			original, err := app.OpenBook(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			note, err := app.Catalog.AddAnnotation(t.Context(), id, catalog.Annotation{Kind: "note", Title: "Записанный фрагмент", Text: "Ручной текст заметки", Position: book.Position{ContentID: original.ContentID, Block: 49, Quote: quote}})
			if err != nil {
				t.Fatal(err)
			}
			path := app.Config().Sources[0].Path + "/Тестовая книга.txt"
			if err := os.WriteFile(path, []byte("Начало новой редакции.\n\n"+strings.Repeat("Переходный абзац.\n\n", 30)+"中🙂 "+quote+test.extra), 0600); err != nil {
				t.Fatal(err)
			}
			width := 100
			if test.wide {
				width = 150
			}
			s, done, _ := runObserved(t, app, width, 30)
			waitFrame(t, s, "Тестовая книга")
			if test.wide {
				s.key(tcell.KeyEnter)
				waitFrame(t, s, "Записанный фрагмент")
				s.key(tcell.KeyTab)
				s.key(tcell.KeyTab)
				s.key(tcell.KeyEnter)
				waitFrame(t, s, "中🙂 "+quote)
			} else {
				s.key(tcell.KeyF4)
				waitFrame(t, s, "Записанный фрагмент")
				s.key(tcell.KeyEnter)
				frame := waitFrame(t, s, "Нужно проверить место")
				if strings.Contains(frame, quote) {
					t.Fatal("ридер перешёл к неоднозначной цитате")
				}
				waitFrame(t, s, "Начало новой редакции.")
			}
			stored, err := app.Catalog.GetAnnotation(t.Context(), note.ID)
			if err != nil || stored.Position != note.Position || stored.Text != note.Text {
				t.Fatalf("переход изменил привязку или текст заметки: %+v, %v", stored, err)
			}
			if !test.wide {
				s.typeText("R")
				waitFrame(t, s, "Привязать заметку к текущему месту?")
				s.typeText("y")
				waitFrame(t, s, "Место заметки обновлено")
				stored, err = app.Catalog.GetAnnotation(t.Context(), note.ID)
				if err != nil || stored.Position.ContentID == original.ContentID || stored.Position.Quote != "Начало новой редакции." || stored.Text != note.Text {
					t.Fatalf("подтверждённая ручная привязка: %+v, %v", stored, err)
				}
			}
			s.key(tcell.KeyCtrlQ)
			if err := waitDone(t, done); err != nil {
				t.Fatal(err)
			}
		})
	}
}
