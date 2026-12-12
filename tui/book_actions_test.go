package tui

import (
	"bytes"
	"context"
	"errors"
	"github.com/gdamore/tcell/v2"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/source"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSimulationRatingBatchHighlightAndOriginalExport(t *testing.T) {
	app, firstID := newApp(t)
	first, err := app.Catalog.Get(context.Background(), firstID)
	if err != nil {
		t.Fatal(err)
	}
	secondPath := filepath.Join(filepath.Dir(first.Location.Path), "Ясная вторая.txt")
	if err := os.WriteFile(secondPath, []byte("Вторая книга\n\nЕё собственный текст."), 0600); err != nil {
		t.Fatal(err)
	}
	entry := source.Entry{SourceID: "local", Key: "second", Format: "txt", Availability: "present", Location: source.Locator{Path: secondPath}, Metadata: book.Metadata{Title: "Ясная вторая", Language: "ru"}}
	if err := app.Catalog.UpsertBatch(context.Background(), []source.Entry{entry}, 0); err != nil {
		t.Fatal(err)
	}
	collection, err := app.Catalog.SaveCollection(context.Background(), catalog.Collection{Name: "Выбранные книги"})
	if err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(t.TempDir(), "export.txt")
	originalDestination := []byte("Этот файл нельзя молча перезаписать.")
	if err := os.WriteFile(outputPath, originalDestination, 0600); err != nil {
		t.Fatal(err)
	}
	s, done, _ := runObserved(t, app, 110, 34)
	waitFrame(t, s, "Ясная вторая")
	s.typeText("v")
	waitFrame(t, s, "Личная оценка")
	for range 4 {
		s.key(tcell.KeyDown)
	}
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Оценка сохранена: 4 / 5")
	s.typeText("m")
	s.key(tcell.KeyDown)
	s.typeText("m")
	waitFrame(t, s, "Выбрано: 2")
	s.typeText("B")
	waitFrame(t, s, "Действия с выбранными: 2")
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Применить к выбранным книгам?")
	s.typeText("y")
	waitFrame(t, s, "Избранное · обработано 2/2")
	s.typeText("B")
	waitFrame(t, s, "Действия с выбранными: 2")
	s.key(tcell.KeyDown)
	s.key(tcell.KeyDown)
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Статус выбранных книг")
	s.key(tcell.KeyDown)
	s.key(tcell.KeyDown)
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Применить к выбранным книгам?")
	s.typeText("y")
	waitFrame(t, s, "Статус: Планирую · обработано 2/2")
	s.typeText("B")
	waitFrame(t, s, "Действия с выбранными: 2")
	for range 3 {
		s.key(tcell.KeyDown)
	}
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Выбранные книги")
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Добавить выбранные книги на полку?")
	s.typeText("y")
	waitFrame(t, s, "В коллекцию добавлено: 2")
	page, err := app.Catalog.Search(context.Background(), catalog.Query{CollectionID: collection.ID})
	if err != nil || page.Total != 2 {
		t.Fatalf("bulk membership: %+v %v", page, err)
	}
	for _, record := range page.Items {
		if !record.State.Favorite || record.State.Status != "planned" {
			t.Fatalf("bulk state was not saved: %+v", record.State)
		}
		if record.ID == firstID && record.State.Rating != 4 {
			t.Fatalf("rating was not preserved: %+v", record.State)
		}
	}
	s.key(tcell.KeyF2)
	s.typeText("/")
	s.typeText("Тестовая книга")
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Найдено: 1")
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Читаемая строка 0")
	s.typeText("h")
	waitFrame(t, s, "Выделение текущего блока")
	s.key(tcell.KeyRight)
	s.key(tcell.KeyTab)
	s.typeText("Комментарий к выделенному блоку")
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Выделение блока сохранено")
	annotations, err := app.Catalog.Annotations(context.Background(), firstID, "highlight", "")
	if err != nil || len(annotations) != 1 {
		t.Fatalf("highlight: %+v %v", annotations, err)
	}
	annotation := annotations[0]
	if annotation.Color != "yellow" || annotation.Text != "Комментарий к выделенному блоку" || annotation.Position.Offset != 0 || !strings.Contains(annotation.Position.Quote, "Читаемая строка 0") || annotation.Position.ContentID == "" {
		t.Fatalf("highlight coordinates: %+v", annotation)
	}
	s.typeText("X")
	waitFrame(t, s, "Экспорт исходной книги")
	s.key(tcell.KeyCtrlA)
	s.typeText(outputPath)
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Заменить существующий файл?")
	if data, err := os.ReadFile(outputPath); err != nil || !bytes.Equal(data, originalDestination) {
		t.Fatalf("file changed before confirmation: %q %v", data, err)
	}
	s.typeText("n")
	waitFrame(t, s, "Экспорт исходной книги")
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Заменить существующий файл?")
	s.typeText("y")
	waitFrame(t, s, "Книга экспортирована:")
	want, err := os.ReadFile(first.Location.Path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(outputPath)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("original bytes were not exported: got %d, want %d, %v", len(got), len(want), err)
	}
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestOriginalExportProtectsSourcesAndChangedDestination(t *testing.T) {
	app, id := newApp(t)
	record, err := app.Catalog.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(record.Location.Path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exportOriginal(context.Background(), app, id, record.Location.Path, nil); err == nil {
		t.Fatal("original was offered as an export target")
	}
	destination := filepath.Join(t.TempDir(), "existing.txt")
	if err := os.WriteFile(destination, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	expected, err := os.Stat(destination)
	if err != nil {
		t.Fatal(err)
	}
	changed := []byte("changed after confirmation")
	if err := os.WriteFile(destination, changed, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = exportOriginal(context.Background(), app, id, destination, expected)
	var exists *exportExists
	if !errors.As(err, &exists) {
		t.Fatalf("changed target must request fresh confirmation: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := exportOriginal(ctx, app, id, destination, exists.info); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled export: %v", err)
	}
	got, err := os.ReadFile(destination)
	if err != nil || !bytes.Equal(got, changed) {
		t.Fatalf("target modified: %q %v", got, err)
	}
	got, err = os.ReadFile(record.Location.Path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("source modified: %v", err)
	}
	newPath := filepath.Join(t.TempDir(), "new.txt")
	if _, err := exportOriginal(context.Background(), app, id, newPath, nil); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(newPath)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("new export mismatch: %v", err)
	}
}
