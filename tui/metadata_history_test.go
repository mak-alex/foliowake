package tui

import (
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestTerminalMetadataHistoryUndoesOnlyTheSelectedRevision(t *testing.T) {
	app, id := newApp(t)
	record, err := app.Catalog.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	metadata := record.Metadata
	const manual = "Ручное название"
	const newer = "Более поздняя правка аннотации"
	metadata.Title = manual
	if err := app.Catalog.SetMetadata(t.Context(), id, metadata, true); err != nil {
		t.Fatal(err)
	}
	metadata.Description = newer
	if err := app.Catalog.SetMetadata(t.Context(), id, metadata, true); err != nil {
		t.Fatal(err)
	}

	s, done, _ := runObserved(t, app, 140, 34)
	waitFrame(t, s, manual)
	s.typeText("H")
	waitFrame(t, s, "История метаданных")
	s.key(tcell.KeyDown)
	s.typeText("i")
	waitFrame(t, s, "Название: Тестовая книга → Ручное название")
	s.key(tcell.KeyEsc)
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Отменить выбранное изменение?")
	s.typeText("y")
	waitFrame(t, s, "Изменение метаданных отменено")
	waitFrame(t, s, "Отменено ·")
	updated, err := app.Catalog.Get(t.Context(), id)
	if err != nil || updated.Metadata.Title != record.Metadata.Title || updated.Metadata.Description != newer {
		t.Fatalf("отмена нарушила независимое изменение: %+v, %v", updated.Metadata, err)
	}
	s.key(tcell.KeyEsc)
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}
