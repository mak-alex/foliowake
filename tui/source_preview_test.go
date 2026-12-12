package tui

import (
	"libreshelf/catalog"
	"libreshelf/service"
	"libreshelf/source"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestSourceRebindRejectsConflictAndPreservesNote(t *testing.T) {
	root := t.TempDir()
	old, moved, wrong := filepath.Join(root, "old"), filepath.Join(root, "moved"), filepath.Join(root, "wrong")
	const original = "Исходный текст книги."
	for path, contents := range map[string]string{old: original, wrong: "Другой документ с несовпадающим размером."} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "Сохраняемая книга.txt"), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	app, err := service.New(t.Context(), service.Options{DataDir: filepath.Join(root, "profile")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	def, err := app.SaveSource(source.Definition{ID: "portable", Kind: "files", Name: "Переносимый источник", Path: old, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	initial, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	job, err := app.Jobs.Wait(t.Context(), initial.ID)
	if err != nil || job.State != "completed" {
		t.Fatalf("первичное сканирование: %+v, %v", job, err)
	}
	page, err := app.Catalog.Search(t.Context(), catalog.Query{SourceID: def.ID})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("ожидалась одна книга: %+v, %v", page, err)
	}
	id := page.Items[0].ID
	note, err := app.Catalog.AddAnnotation(t.Context(), id, catalog.Annotation{Kind: "note", Text: "Заметка переживёт перенос"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(old, moved); err != nil {
		t.Fatal(err)
	}

	s, done, _ := runObserved(t, app, 135, 34)
	waitFrame(t, s, "Сохраняемая книга")
	s.key(tcell.KeyF6)
	waitFrame(t, s, "Переносимый источник")
	s.typeText("P")
	waitFrame(t, s, "Перепривязка источника")
	fill := func(path string) {
		s.key(tcell.KeyCtrlA)
		s.typeText(path)
		s.key(tcell.KeyCtrlS)
	}
	fill(wrong)
	failed := waitFrame(t, s, "Источник требует проверки")
	if !strings.Contains(failed, "Конфликты: 1") {
		t.Fatalf("предпросмотр не показал конфликт:\n%s", failed)
	}
	if current, err := app.FindSource(def.ID); err != nil || current.Path != old {
		t.Fatalf("конфликт изменил привязку: %+v, %v", current, err)
	}
	s.key(tcell.KeyEsc)
	fill(moved)
	approved := waitFrame(t, s, "Перепривязать источник?")
	if !strings.Contains(approved, "Совпало: 1") {
		t.Fatalf("предпросмотр не показал совпадение:\n%s", approved)
	}
	s.typeText("y")
	waitFrame(t, s, "Источник перепривязан")
	var rescanned bool
	for _, candidate := range app.Jobs.List() {
		if candidate.ID != initial.ID && candidate.SourceID == def.ID {
			finished, err := app.Jobs.Wait(t.Context(), candidate.ID)
			if err != nil || finished.State != "completed" {
				t.Fatalf("проверка после перепривязки: %+v, %v", finished, err)
			}
			rescanned = true
		}
	}
	if !rescanned {
		t.Fatal("перепривязка не запустила сканирование")
	}
	record, err := app.Catalog.Get(t.Context(), id)
	if err != nil || record.Location.Path != filepath.Join(moved, "Сохраняемая книга.txt") {
		t.Fatalf("местоположение книги после переноса: %+v, %v", record, err)
	}
	stored, err := app.Catalog.GetAnnotation(t.Context(), note.ID)
	if err != nil || stored.BookID != id || stored.Text != note.Text {
		t.Fatalf("привязка заметки после переноса: %+v, %v", stored, err)
	}
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}
