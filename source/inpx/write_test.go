package inpx

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"libreshelf/book"
	"libreshelf/source"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestWriteReadsBooksAndComicsFromTheirOriginalFiles(t *testing.T) {
	ctx := context.Background()
	booksArchive := makeIndex(t, map[string]string{"nested/42.FB2": "Текст книги"})
	root := t.TempDir()
	rootArchive := filepath.Join(root, "Архивы", "books.ZIP")
	comic := filepath.Join(root, "Комиксы", " Выпуск.CBR.CBR")
	for _, name := range []string{rootArchive, comic} {
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	archiveBytes, err := os.ReadFile(booksArchive)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rootArchive, archiveBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(comic, []byte("Содержимое комикса"), 0600); err != nil {
		t.Fatal(err)
	}
	resolver := source.NewResolver(source.ResolveOptions{})
	defer resolver.Close()
	for _, tc := range []struct {
		name, payload string
		entry         source.Entry
	}{
		{
			name: "books", payload: "Текст книги",
			entry: source.Entry{
				LibraryID: "42", Location: source.Locator{Archive: rootArchive, Member: "nested/42.FB2"},
				Format: "fb2", Size: int64(len("Текст книги")), Modified: 1797033600,
				Metadata: book.Metadata{
					Title: "Ночная обсерватория", Authors: []string{"Рабиға Сыздық", "John Doe"},
					Genres: []string{"science", "sf"}, Language: "kk", Series: "Созвездия", SeriesIndex: 2.5,
					Description: "Книга о небе.", Publisher: "Пример", ISBN: "0123", Year: "2026",
				},
			},
		},
		{
			name: "comics", payload: "Содержимое комикса",
			entry: source.Entry{
				LibraryID: "local-issue", Location: source.Locator{Path: comic}, IndexDeleted: true,
				Format: "cbr", Size: int64(len("Содержимое комикса")),
				Metadata: book.Metadata{Title: "Выпуск", Series: "Том", SeriesVolume: "0", SeriesNumber: "0A", Language: "en"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := Write(ctx, &out, root, tc.name, func(yield func(source.Entry) error) error { return yield(tc.entry) })
			if err != nil {
				t.Fatal(err)
			}
			filename := filepath.Join(t.TempDir(), tc.name+".inpx")
			if err := os.WriteFile(filename, out.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			archive, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
			if err != nil || archive.Comment != GeneratedComment {
				t.Fatalf("отсутствует маркер управляемого индекса: %v", err)
			}
			var count int
			err = New().Scan(ctx, source.Definition{Path: filename, ArchiveRoot: root}, func(entry source.Entry) error {
				count++
				if entry.LibraryID != tc.entry.LibraryID || entry.Location != tc.entry.Location ||
					entry.Format != tc.entry.Format || entry.Size != tc.entry.Size || entry.Modified != tc.entry.Modified ||
					entry.IndexDeleted != tc.entry.IndexDeleted || !reflect.DeepEqual(entry.Metadata, tc.entry.Metadata) {
					t.Fatalf("неполная запись после чтения INPX: %+v", entry)
				}
				opened, err := resolver.Open(ctx, entry.Location)
				if err != nil {
					return err
				}
				defer opened.Close()
				data, err := io.ReadAll(opened)
				if string(data) != tc.payload {
					t.Fatalf("открыто содержимое другого файла: %q", data)
				}
				return err
			})
			if err != nil || count != 1 {
				t.Fatalf("записей %d, ошибка %v", count, err)
			}
		})
	}
}

func TestWriteRejectsUnsafeLocationsAndHonorsCancellation(t *testing.T) {
	root := t.TempDir()
	for _, location := range []source.Locator{
		{Path: filepath.Join(root, "..", "escape.fb2")},
		{Path: "path\x04with.fb2"},
		{Archive: "allowed.zip", Member: "../escape.fb2"},
		{Path: "allowed.fb2", URL: "https://example.com/book.fb2"},
	} {
		if err := Write(context.Background(), io.Discard, root, "books", func(yield func(source.Entry) error) error {
			return yield(source.Entry{Location: location, Format: "fb2"})
		}); err == nil {
			t.Fatalf("небезопасное местоположение: %+v", location)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := Write(ctx, io.Discard, root, "books", func(yield func(source.Entry) error) error {
		cancel()
		return yield(source.Entry{Location: source.Locator{Path: "42.fb2"}, Format: "fb2"})
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидалась отмена: %v", err)
	}
}

func TestScanRejectsUnsafeLooseFolders(t *testing.T) {
	filename := makeIndex(t, map[string]string{
		"structure.info": "TITLE;FILE;EXT;FOLDER;" + looseField + ";",
		"books.inp":      "Книга\x0442\x04fb2\x04../escape\x041\x04\r\n",
	})
	if err := New().Scan(context.Background(), source.Definition{Path: filename}, func(source.Entry) error {
		t.Fatal("запись вне корня принята")
		return nil
	}); err == nil {
		t.Fatal("ожидалась ошибка")
	}
}
