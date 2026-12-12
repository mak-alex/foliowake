package tui

import (
	"libreshelf/book"
	"libreshelf/source"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestBibliographyFiltersAndOpensTheNextVolume(t *testing.T) {
	app, _ := newApp(t)
	const primary = "Лира Север"
	const series = "Спираль"
	fixtures := []struct {
		key, title, author string
		number             float64
	}{
		{"first", "Первый том", primary, 1},
		{"second", "Второй том", primary, 2},
		{"unrelated", "Лира Север в названии", "Другой автор", 1.5},
	}
	temp := t.TempDir()
	var entries []source.Entry
	for _, fixture := range fixtures {
		path := filepath.Join(temp, fixture.title+".txt")
		if err := os.WriteFile(path, []byte("Текст экземпляра · "+fixture.title), 0600); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, source.Entry{SourceID: "local", Key: fixture.key, Format: "txt", Availability: "present", Location: source.Locator{Path: path}, Metadata: book.Metadata{
			Title: fixture.title, Authors: []string{fixture.author}, Series: series, SeriesIndex: fixture.number, Language: "ru",
		}})
	}
	if err := app.Catalog.UpsertBatch(t.Context(), entries, 0); err != nil {
		t.Fatal(err)
	}
	s, done, _ := runObserved(t, app, 140, 34)
	waitFrame(t, s, "Первый том")
	s.InjectKey(tcell.KeyRune, 'a', tcell.ModAlt)
	waitFrame(t, s, "Каталог авторов")
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Имя или название")
	s.typeText("Лира")
	s.key(tcell.KeyCtrlS)
	authors := waitFrame(t, s, "Совпадений: 1 · Enter")
	if !strings.Contains(authors, "Лира Север · 2") {
		t.Fatalf("поиск не нашёл нужного автора:\n%s", authors)
	}
	s.key(tcell.KeyDown)
	s.key(tcell.KeyEnter)
	books := waitFrame(t, s, "2 книги  ·  Автор: Лира Север")
	if strings.Contains(books, "Лира Север в названии") || !strings.Contains(books, "Первый том") || !strings.Contains(books, "Второй том") {
		t.Fatalf("точный автор не ограничил книги:\n%s", books)
	}
	s.InjectKey(tcell.KeyRune, 's', tcell.ModAlt)
	waitFrame(t, s, "Спираль · Лира Север · ru · 2")
	s.key(tcell.KeyDown)
	s.key(tcell.KeyEnter)
	ordered := waitFrame(t, s, "2 книги  ·  Автор: Лира Север  ·  Серия: Спираль")
	if strings.Index(ordered, "Первый том") > strings.Index(ordered, "Второй том") {
		t.Fatalf("серия показывает книги вне порядка номеров:\n%s", ordered)
	}
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Текст экземпляра · Первый том")
	s.typeText("N")
	waitFrame(t, s, "Текст экземпляра · Второй том")
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}
