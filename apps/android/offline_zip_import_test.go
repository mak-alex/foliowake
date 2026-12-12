package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"libreshelf-android/internal/bookimportandroid"
)

type zipImportFixture struct {
	name, data, comment string
	mode                os.FileMode
}

func makeZIPImportFixture(t *testing.T, name string, entries []zipImportFixture, corrupt string) string {
	t.Helper()
	var result bytes.Buffer
	archive := zip.NewWriter(&result)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Store, Comment: entry.comment}
		header.SetMode(entry.mode)
		output, err := archive.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := output.Write([]byte(entry.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if corrupt != "" {
		index := bytes.Index(result.Bytes(), []byte(corrupt))
		if index < 0 {
			t.Fatal("не найден фрагмент для повреждения контрольной суммы")
		}
		result.Bytes()[index] ^= 1
	}
	archivePath := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(archivePath, result.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return archivePath
}

func TestEachLocalZIPBookKeepsNestedBooksAndSkipsUnsafeMembers(t *testing.T) {
	t.Setenv("GODEBUG", "zipinsecurepath=0")
	archivePath := makeZIPImportFixture(t, "избранное.FB2.ZIP", []zipImportFixture{
		{name: "Раздел/", mode: os.ModeDir},
		{name: "Раздел/Книга.FB2", data: "<FictionBook/>"},
		{name: "mirrors/Страница.ePuB", data: "EPUB"},
		{name: "Роман.MOBI", data: "MOBI"},
		{name: "../вне.fb2", data: "небезопасный путь"},
		{name: "C:/вне.fb2", data: "абсолютный путь Windows"},
		{name: "a\\b.fb2", data: "обратная косая черта"},
		{name: "Ссылка.fb2", data: "внешний путь", mode: os.ModeSymlink},
		{name: "readme.txt", data: "сопроводительный текст"},
		{name: "Пустая.fb2"},
		{name: "Брак.fb2", data: "повреждаемое содержимое"},
		{name: "Вложение.zip", data: "вложенный архив"},
	}, "повреждаемое содержимое")
	got := make(map[string]string)
	var staged []string
	skipped, limited, err := eachLocalZIPBook(t.Context(), archivePath, func(file bookimportandroid.File) bool {
		data, err := os.ReadFile(file.Path)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(file.Path) != file.Name || strings.HasPrefix(file.Name, "/") {
			t.Fatalf("имя временной книги не сохранено: %q", file.Name)
		}
		staged = append(staged, file.Path)
		got[file.Name] = string(data)
		return true
	})
	if err != nil || limited || skipped != 8 {
		t.Fatalf("ошибка или неверное число пропущенных записей: %d %t %v", skipped, limited, err)
	}
	if want := map[string]string{"Книга.FB2": "<FictionBook/>", "Страница.ePuB": "EPUB", "Роман.MOBI": "MOBI"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ожидались три книги в исходном виде, получено %+v", got)
	}
	for _, filename := range staged {
		if _, err := os.Stat(filename); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("после импорта остался временный файл")
		}
	}
}

func TestEachLocalZIPBookCancelsAndRejectsMalformedArchives(t *testing.T) {
	archivePath := makeZIPImportFixture(t, "книги.zip", []zipImportFixture{
		{name: "one.fb2", data: "первая"}, {name: "two.fb2", data: "вторая"},
	}, "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var visited int
	_, _, err := eachLocalZIPBook(ctx, archivePath, func(file bookimportandroid.File) bool { visited++; cancel(); return true })
	if !errors.Is(err, context.Canceled) || visited != 1 {
		t.Fatalf("остановка архива не сработала: %d, %v", visited, err)
	}
	visited = 0
	_, limited, err := eachLocalZIPBook(t.Context(), archivePath, func(file bookimportandroid.File) bool { visited++; return false })
	if err != nil || !limited || visited != 1 {
		t.Fatalf("предел пакета не остановил чтение архива: %d, %t, %v", visited, limited, err)
	}
	malformed := filepath.Join(t.TempDir(), "повреждён.zip")
	if err := os.WriteFile(malformed, []byte("это не ZIP"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _, err = eachLocalZIPBook(t.Context(), malformed, func(file bookimportandroid.File) bool {
		t.Fatal("повреждённый архив передал книгу")
		return false
	})
	if !errors.Is(err, zip.ErrFormat) {
		t.Fatalf("ожидалась ошибка формата: %v", err)
	}
}

func TestLocalZIPBookCanBeReadAfterRemovingPickerCopy(t *testing.T) {
	const text = "Глава из автономной книги."
	const fixture = `<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0">` +
		`<description><title-info><book-title>Книга из ZIP</book-title><lang>ru</lang></title-info></description>` +
		`<body><section><p>` + text + `</p></section></body></FictionBook>`
	archivePath := makeZIPImportFixture(t, "книга.fb2.zip", []zipImportFixture{{name: "Папка/книга.FB2", data: fixture}}, "")
	data := t.TempDir()
	session := openCoverTestLibrary(t, data)
	var id string
	skipped, limited, err := eachLocalZIPBook(t.Context(), archivePath, func(file bookimportandroid.File) bool {
		imported, err := session.importLocal(t.Context(), file.Path, file.Name)
		if err != nil {
			t.Fatal(err)
		}
		id = imported
		return true
	})
	if err != nil || limited || skipped != 0 || id == "" {
		t.Fatalf("книга не импортирована: %d %t %v", skipped, limited, err)
	}
	if err := os.Remove(archivePath); err != nil {
		t.Fatal(err)
	}
	session.close()
	reopened := openCoverTestLibrary(t, data)
	got := httptest.NewRecorder()
	reopened.ServeHTTP(got, httptest.NewRequest(http.MethodGet, reopened.androidOrigin()+"/api/v1/books/"+id+"/excerpt", nil))
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), text) {
		t.Fatalf("импортированная книга не прочиталась: %d %s", got.Code, got.Body.String())
	}
}

func TestReceivedBookOpensImportedOrExistingCopy(t *testing.T) {
	const fixture = `<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><description><title-info><book-title>Полученная книга</book-title></title-info></description><body><section><p>Текст для проверки.</p></section></body></FictionBook>`
	one := makeZIPImportFixture(t, "книга.fb2.zip", []zipImportFixture{{name: "книга.fb2", data: fixture}}, "")
	selection := bookimportandroid.Selection{Selected: true, Files: []bookimportandroid.File{{Path: one, Name: filepath.Base(one)}}}
	session := openCoverTestLibrary(t, t.TempDir())
	first := session.importSelection(t.Context(), selection, nil)
	id := first.receivedReaderID(selection)
	if id == "" || first.added != 1 {
		t.Fatalf("полученная книга не открывается после импорта: %+v", first)
	}
	second := session.importSelection(t.Context(), selection, nil)
	if second.receivedReaderID(selection) != id || second.duplicates != 1 {
		t.Fatalf("повторный импорт не открыл исходную копию: %+v", second)
	}
	selection.Multiple = true
	if second.receivedReaderID(selection) != "" {
		t.Fatal("пакет файлов ошибочно направлен в читалку")
	}
	two := makeZIPImportFixture(t, "антология.zip", []zipImportFixture{
		{name: "первая.fb2", data: fixture},
		{name: "вторая.fb2", data: strings.ReplaceAll(fixture, "Полученная книга", "Вторая книга")},
	}, "")
	selection = bookimportandroid.Selection{Selected: true, Files: []bookimportandroid.File{{Path: two, Name: filepath.Base(two)}}}
	batch := session.importSelection(t.Context(), selection, nil)
	if batch.added != 1 || batch.duplicates != 1 || batch.receivedReaderID(selection) != "" {
		t.Fatalf("архив с несколькими книгами не обработан как пакет: %+v", batch)
	}
}

func TestEachLocalZIPBookLimitsLargeCentralDirectory(t *testing.T) {
	comment := strings.Repeat("я", 30_000)
	entries := make([]zipImportFixture, maxLocalZIPDirectory/len(comment)+2)
	for i := range entries {
		entries[i] = zipImportFixture{name: "книга.fb2", data: "книга", comment: comment}
	}
	archivePath := makeZIPImportFixture(t, "длинный каталог.zip", entries, "")
	_, limited, err := eachLocalZIPBook(t.Context(), archivePath, func(file bookimportandroid.File) bool {
		t.Fatal("каталог сверх допустимого размера не должен начинать импорт")
		return false
	})
	if err != nil || !limited {
		t.Fatalf("ограничение каталога не применено: %t, %v", limited, err)
	}
}
