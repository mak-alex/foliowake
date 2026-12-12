package tui

import (
	"libreshelf/service"
	"libreshelf/source"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestTerminalTextSearchShowsCoverageAndOpensMatchingPassage(t *testing.T) {
	root := t.TempDir()
	app, err := service.New(t.Context(), service.Options{DataDir: filepath.Join(root, "data")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	const match = "中🙂 Редкая полезная цитата"
	for _, fixture := range []struct{ id, name, title, text string }{
		{"alpha", "Алфавитный источник", "Первая публикация", strings.Repeat("Переходной абзац.\n\n", 30) + match},
		{"beta", "Второй источник", "Вторая публикация", "Пока не индексируется."},
	} {
		path := filepath.Join(root, fixture.title+".txt")
		if err := os.WriteFile(path, []byte(fixture.text), 0600); err != nil {
			t.Fatal(err)
		}
		def, err := app.SaveSource(source.Definition{ID: fixture.id, Kind: "files", Name: fixture.name, Path: path, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		job, err := app.ScanSource(def.ID)
		if err != nil {
			t.Fatal(err)
		}
		finished, err := app.Jobs.Wait(t.Context(), job.ID)
		if err != nil || finished.State != "completed" {
			t.Fatalf("индексация каталога: %+v, %v", finished, err)
		}
	}
	s, done, _ := runObserved(t, app, 134, 32)
	waitFrame(t, s, "Первая публикация")
	s.key(tcell.KeyF6)
	waitFrame(t, s, "Алфавитный источник")
	s.typeText("T")
	waitFrame(t, s, "Полнотекстовая индексация запущена")
	for _, job := range app.Jobs.List() {
		if job.Kind == "text-index" {
			finished, err := app.Jobs.Wait(t.Context(), job.ID)
			if err != nil || finished.State != "completed" {
				t.Fatalf("полнотекстовая индексация: %+v, %v", finished, err)
			}
		}
	}
	s.key(tcell.KeyF2)
	waitFrame(t, s, "Первая публикация")
	s.key(tcell.KeyCtrlF)
	form := waitFrame(t, s, "Поиск по текстам библиотеки")
	if !strings.Contains(form, "В индексе: 1/2") {
		t.Fatalf("до ввода не показано неполное покрытие:\n%s", form)
	}
	s.typeText("полезная цитата")
	s.key(tcell.KeyCtrlS)
	results := waitFrame(t, s, "Совпадений: 1")
	if !strings.Contains(results, "В индексе: 1/2") || !strings.Contains(results, match) {
		t.Fatalf("в результате нет покрытия или выдержки:\n%s", results)
	}
	s.key(tcell.KeyEnter)
	reading := waitFrame(t, s, "Чтение  ·  Первая публикация")
	if !strings.Contains(reading, match) {
		waitFrame(t, s, match)
	}
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}
