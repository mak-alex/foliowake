package main

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"libreshelf-android/internal/bookimportandroid"
)

func TestSharedZIPImportsOriginalBookOrFindsExistingCopy(t *testing.T) {
	const contents = `<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><description><title-info><book-title>Книга для отправки</book-title></title-info></description><body><section><p>Страница для сверки.</p></section></body></FictionBook>`
	const name = "Книга.FB2"
	original := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(original, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	archive, err := packageShareZIP(t.Context(), cache, original, name)
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 1 || z.File[0].Name != name {
		t.Fatalf("неверный список файлов: %v", z.File)
	}
	member, err := z.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer member.Close()
	sent, err := io.ReadAll(member)
	if err != nil || string(sent) != contents {
		t.Fatalf("изменились байты оригинала: %v", err)
	}

	session := openCoverTestLibrary(t, t.TempDir())
	selection := bookimportandroid.Selection{Selected: true, Files: []bookimportandroid.File{{Path: archive, Name: name + ".zip"}}}
	first := session.importSelection(t.Context(), importReceived, selection, nil)
	second := session.importSelection(t.Context(), importReceived, selection, nil)
	if id := first.receivedReaderID(selection); id == "" || second.receivedReaderID(selection) != id || second.duplicates != 1 {
		t.Fatalf("ZIP не открыл ту же книгу: %+v, %+v", first, second)
	}
}

func TestShareZIPCacheIsBoundedAndCancelledRequestsLeaveNoFile(t *testing.T) {
	cache, input := t.TempDir(), filepath.Join(t.TempDir(), "book.epub")
	if err := os.WriteFile(input, []byte("содержимое книги"), 0600); err != nil {
		t.Fatal(err)
	}
	expired, err := packageShareZIP(t.Context(), cache, input, "book.epub")
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(expired, old, old); err != nil {
		t.Fatal(err)
	}
	for range maxShareZIPs + 1 {
		if _, err := packageShareZIP(t.Context(), cache, input, "book.epub"); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := packageShareZIP(ctx, cache, input, "book.epub"); !errors.Is(err, context.Canceled) {
		t.Fatalf("отмена не остановила подготовку ZIP: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(cache, shareZIPDirectory))
	if err != nil || len(entries) != maxShareZIPs {
		t.Fatalf("кэш не ограничен: %v, %v", entries, err)
	}
	if _, err = os.Stat(expired); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("просроченный архив остался в кэше: %v", err)
	}
}
