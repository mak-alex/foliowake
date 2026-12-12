package tui

import (
	"bytes"
	"errors"
	"libreshelf/catalog"
	"libreshelf/service"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestBackupPreviewAndRestoreFromTerminal(t *testing.T) {
	app, id := newApp(t)
	const text = "Сохраняемая личная заметка"
	note, err := app.Catalog.AddAnnotation(t.Context(), id, catalog.Annotation{Kind: "note", Title: "Резервирование", Text: text})
	if err != nil {
		t.Fatal(err)
	}
	s, done, _ := runObserved(t, app, 130, 36)
	waitFrame(t, s, "Тестовая книга")
	root := t.TempDir()
	backup := filepath.Join(root, "archive.json")
	target := filepath.Join(root, "restored")

	makeBackup := func() {
		s.key(tcell.KeyF9)
		waitFrame(t, s, "Резервная копия и восстановление")
		s.key(tcell.KeyEnter)
		waitFrame(t, s, "Новый файл резервной копии")
		s.typeText(backup)
		s.key(tcell.KeyCtrlS)
	}
	makeBackup()
	waitFrame(t, s, "Резервная копия сохранена")
	original, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	makeBackup()
	waitFrame(t, s, "файл резервной копии уже существует")
	unchanged, err := os.ReadFile(backup)
	if err != nil || !bytes.Equal(unchanged, original) {
		t.Fatalf("существующая копия была изменена: %v", err)
	}
	s.key(tcell.KeyEsc)

	s.key(tcell.KeyF9)
	waitFrame(t, s, "Резервная копия и восстановление")
	s.key(tcell.KeyDown)
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Восстановление отдельного профиля")
	s.typeText(backup)
	s.key(tcell.KeyTab)
	s.typeText(target)
	s.key(tcell.KeyCtrlS)
	preview := waitFrame(t, s, "Восстановить отдельный профиль?")
	if !strings.Contains(preview, "Книг: 1") || !strings.Contains(preview, "Заметок: 1") {
		t.Fatalf("предпросмотр не показал состав копии:\n%s", preview)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("профиль появился до подтверждения: %v", err)
	}
	if err := os.WriteFile(backup, append(bytes.Clone(original), '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	s.typeText("y")
	waitFrame(t, s, "резервная копия изменилась после предпросмотра")
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("профиль появился из изменившейся копии: %v", err)
	}
	if err := os.WriteFile(backup, original, 0600); err != nil {
		t.Fatal(err)
	}
	s.key(tcell.KeyCtrlS)
	waitFrame(t, s, "Восстановить отдельный профиль?")
	s.typeText("y")
	waitFrame(t, s, "Профиль восстановлен")
	profile, err := service.New(t.Context(), service.Options{DataDir: target})
	if err != nil {
		t.Fatal(err)
	}
	defer profile.Close()
	restored, err := profile.Catalog.GetAnnotation(t.Context(), note.ID)
	if err != nil || restored.Text != text || restored.BookID != id {
		t.Fatalf("личная заметка не восстановилась: %+v, %v", restored, err)
	}
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestTerminalMergeAndReplaceClosedProfile(t *testing.T) {
	app, id := newApp(t)
	const copied = "Заметка из копии"
	const newer = "Более новая заметка назначения"
	note, err := app.Catalog.AddAnnotation(t.Context(), id, catalog.Annotation{Kind: "note", Title: "Совпадающий ID", Text: copied})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	backup, target := filepath.Join(root, "backup.json"), filepath.Join(root, "target")
	if _, err := app.BackupToFile(t.Context(), backup); err != nil {
		t.Fatal(err)
	}
	archive, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.RestoreBackup(t.Context(), bytes.NewReader(archive), target); err != nil {
		t.Fatal(err)
	}
	open := func(path string) *service.App {
		t.Helper()
		profile, err := service.New(t.Context(), service.Options{DataDir: path})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = profile.Close() })
		return profile
	}
	profile := open(target)
	note.Text = newer
	if _, err := profile.Catalog.UpdateAnnotation(t.Context(), note.ID, note); err != nil {
		t.Fatal(err)
	}
	local, err := profile.Catalog.AddAnnotation(t.Context(), id, catalog.Annotation{Kind: "note", Text: "Локальная запись"})
	if err != nil {
		t.Fatal(err)
	}

	s, done, _ := runObserved(t, app, 140, 38)
	waitFrame(t, s, "Тестовая книга")
	openMode := func(index int, title string) {
		t.Helper()
		s.key(tcell.KeyF9)
		waitFrame(t, s, "Объединить с закрытым профилем")
		for range index {
			s.key(tcell.KeyDown)
		}
		s.key(tcell.KeyEnter)
		waitFrame(t, s, title)
		s.typeText(backup)
		s.key(tcell.KeyTab)
		s.typeText(target)
		s.key(tcell.KeyCtrlS)
	}
	openMode(2, "Слияние с закрытым профилем")
	waitFrame(t, s, "каталог данных уже используется другим экземпляром LibreShelf")
	if err := profile.Close(); err != nil {
		t.Fatal(err)
	}
	s.key(tcell.KeyCtrlS)
	preview := waitFrame(t, s, "Объединить копию с профилем?")
	if !strings.Contains(preview, "Конфликты: заметки 1") {
		t.Fatalf("не показан конфликт заметки:\n%s", preview)
	}
	s.typeText("y")
	merged := waitFrame(t, s, "Слияние завершено")
	if !strings.Contains(merged, "Прежний профиль для отката") {
		t.Fatalf("путь для отката не показан:\n%s", merged)
	}
	s.key(tcell.KeyEsc)
	profile = open(target)
	saved, err := profile.Catalog.GetAnnotation(t.Context(), note.ID)
	if err != nil || saved.Text != newer {
		t.Fatalf("слияние потеряло свежую запись: %+v, %v", saved, err)
	}
	if _, err := profile.Catalog.GetAnnotation(t.Context(), local.ID); err != nil {
		t.Fatal(err)
	}
	if err := profile.Close(); err != nil {
		t.Fatal(err)
	}

	openMode(3, "Замена закрытого профиля")
	preview = waitFrame(t, s, "Заменить данные профиля копией?")
	if !strings.Contains(preview, "Конфликты: заметки 1") {
		t.Fatalf("не показан конфликт заметки перед заменой:\n%s", preview)
	}
	s.typeText("y")
	waitFrame(t, s, "Замена завершена")
	s.key(tcell.KeyEsc)
	profile = open(target)
	saved, err = profile.Catalog.GetAnnotation(t.Context(), note.ID)
	if err != nil || saved.Text != copied {
		t.Fatalf("замена не применила копию: %+v, %v", saved, err)
	}
	if _, err := profile.Catalog.GetAnnotation(t.Context(), local.ID); !catalog.IsNotFound(err) {
		t.Fatalf("локальная запись осталась в заменённом профиле: %v", err)
	}
	previous, err := filepath.Glob(filepath.Join(root, ".libreshelf-previous-*", "profile", "catalog.sqlite"))
	if err != nil || len(previous) != 2 {
		t.Fatalf("каталоги для отката: %+v, %v", previous, err)
	}
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}
