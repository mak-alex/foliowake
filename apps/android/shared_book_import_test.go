package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"libreshelf-android/internal/bookimportandroid"
)

func TestSharedImportContinuesPastPreviouslyImportedBooks(t *testing.T) {
	storage := t.TempDir()
	save := func(rel string, data []byte) {
		t.Helper()
		path := filepath.Join(storage, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	book := func(title string) string {
		return `<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><description><title-info><book-title>` +
			title + `</book-title><lang>ru</lang></title-info></description><body><section><p>Глава книги.</p></section></body></FictionBook>`
	}
	seen := book("Книга уже импортирована")
	save("Download/Оригинал.fb2", []byte(seen))
	save("Documents/Библиотека/Другая.FB2", []byte(book("Книга из внутренней памяти")))
	save("Android/media/Служебная.fb2", []byte(book("Служебная книга")))
	save("Download/.cache/Временная.fb2", []byte(book("Скрытая книга")))
	save("Download/Личное.txt", []byte("Личные данные"))
	outside := filepath.Join(t.TempDir(), "Внешняя.fb2")
	if err := os.WriteFile(outside, []byte(book("Книга за пределами памяти")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(storage, "Download", "Ссылка.fb2")); err != nil {
		t.Fatal(err)
	}
	for i := range 205 {
		save(fmt.Sprintf("Download/Старый файл %d.FB2", i), []byte(seen))
	}
	archive := makeZIPImportFixture(t, "Книги.ZIP", []zipImportFixture{
		{name: "Книги/Новая.fb2", data: book("Книга из архива")},
		{name: "Книги/Старая.fb2", data: seen},
	}, "")
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	save("Download/Книги.ZIP", data)

	session := openCoverTestLibrary(t, t.TempDir())
	if _, err := session.importLocal(t.Context(), filepath.Join(storage, "Download", "Оригинал.fb2"), "Первый импорт.fb2"); err != nil {
		t.Fatal(err)
	}
	downloads := bookimportandroid.Selection{Selected: true, SharedRoot: filepath.Join(storage, "Download")}
	first := session.importSelection(t.Context(), importDownloads, downloads, nil)
	if first.added != 1 || first.duplicates != 207 || first.skipped != 0 || first.limited || first.err != nil {
		t.Fatalf("импорт из загрузок: %+v", first)
	}
	internal := bookimportandroid.Selection{Selected: true, SharedRoot: storage}
	second := session.importSelection(t.Context(), importStorage, internal, nil)
	if second.added != 1 || second.duplicates != 208 || second.skipped != 0 || second.limited || second.err != nil {
		t.Fatalf("импорт из внутренней памяти: %+v", second)
	}
	left, err := filepath.Glob(filepath.Join(session.local.deviceDir, ".pending-device-import-*"))
	if err != nil || len(left) != 0 {
		t.Fatalf("временные копии не удалены: %v, %v", left, err)
	}
	if same, err := os.ReadFile(filepath.Join(storage, "Download", "Книги.ZIP")); err != nil || string(same) != string(data) {
		t.Fatal("исходный архив изменился при импорте")
	}
}

func TestSharedImportStopsWithContext(t *testing.T) {
	root, staging := t.TempDir(), t.TempDir()
	for _, name := range []string{"Первая.epub", "Вторая.mobi"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	visited := 0
	_, _, err := eachSharedBook(ctx, root, staging, func(file bookimportandroid.File) bool {
		visited++
		cancel()
		return true
	})
	if !errors.Is(err, context.Canceled) || visited != 1 {
		t.Fatalf("импорт не остановился после отмены: %d, %v", visited, err)
	}
	left, err := os.ReadDir(staging)
	if err != nil || len(left) != 0 {
		t.Fatalf("после отмены остались временные копии: %v, %v", left, err)
	}
}
