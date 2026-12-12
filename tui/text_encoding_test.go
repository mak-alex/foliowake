package tui

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"golang.org/x/text/encoding/charmap"
)

func TestTerminalTextEncodingPreviewsAndOpensWindows1251(t *testing.T) {
	app, id := newApp(t)
	const passage = "Кириллица из файла Windows-1251."
	data, err := charmap.Windows1251.NewEncoder().Bytes([]byte(passage))
	if err != nil {
		t.Fatal(err)
	}
	record, err := app.Catalog.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record.Location.Path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := app.SetTextEncoding(t.Context(), id, "utf-8"); err != nil {
		t.Fatal(err)
	}
	s, done, _ := runObserved(t, app, 100, 30)
	waitFrame(t, s, "Тестовая книга")
	s.typeText("K")
	waitFrame(t, s, "Кодировка TXT")
	s.key(tcell.KeyRight)
	s.key(tcell.KeyCtrlP)
	frame := waitFrame(t, s, "Предпросмотр кодировки")
	if !strings.Contains(frame, passage) {
		t.Fatalf("предпросмотр не декодировал Windows-1251:\n%s", frame)
	}
	if _, err := app.OpenBook(t.Context(), id); err == nil {
		t.Fatal("предпросмотр изменил сохранённую кодировку UTF-8")
	}
	s.key(tcell.KeyEsc)
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Кодировка TXT сохранена")
	s.key(tcell.KeyEnter)
	waitFrame(t, s, passage)
	s.typeText("K")
	waitFrame(t, s, "Кодировка TXT")
	for range 3 {
		s.key(tcell.KeyLeft)
	}
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Открываем книгу…")
	waitFrame(t, s, "Книга открыта")
	waitFrame(t, s, passage)
	stored, err := app.Catalog.Get(t.Context(), id)
	if err != nil || stored.TextEncoding != "" {
		t.Fatalf("не восстановлено наследование кодировки: %+v, %v", stored, err)
	}
	if original, err := os.ReadFile(record.Location.Path); err != nil || !bytes.Equal(original, data) {
		t.Fatalf("изменились исходные байты TXT: %v", err)
	}
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}
