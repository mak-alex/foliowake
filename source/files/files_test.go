package files

import (
	"archive/zip"
	"context"
	"errors"
	"libreshelf/source"
	"os"
	"path/filepath"
	"testing"
)

func writeZIP(t *testing.T, filename string, members map[string]string) {
	t.Helper()
	f, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for name, body := range members {
		out, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := out.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDirectoryArchivesRecursionAndStableKeys(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"plain.txt": "one", "ignored.bin": "ignore", "nested/deep.txt": "two"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeZIP(t, filepath.Join(dir, "books.zip"), map[string]string{"a.fb2": "<FictionBook/>", "inner/b.epub": "epub", "skip.jpg": "image"})
	for _, name := range []string{"._books.zip", "._plain.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte{0, 5, 22, 7}, 0600); err != nil {
			t.Fatal(err)
		}
	}
	def := source.Definition{ID: "files-id", Path: dir}
	scan := func(def source.Definition) map[string]source.Entry {
		result := map[string]source.Entry{}
		if err := New().Scan(context.Background(), def, func(e source.Entry) error { result[e.Key] = e; return nil }); err != nil {
			t.Fatal(err)
		}
		return result
	}
	shallow := scan(def)
	if len(shallow) != 3 {
		t.Fatalf("неверное число записей: %d", len(shallow))
	}
	for _, e := range shallow {
		if e.SourceID != "files-id" || e.Availability != "present" {
			t.Fatalf("неверная запись: %+v", e)
		}
	}
	def.Recursive = true
	deep := scan(def)
	if len(deep) != 4 {
		t.Fatalf("подкаталог пропущен: %d", len(deep))
	}
	for key := range shallow {
		if _, ok := deep[key]; !ok {
			t.Fatalf("ключ изменился: %q", key)
		}
	}
	def.Extensions = []string{".txt"}
	if count := len(scan(def)); count != 2 {
		t.Fatalf("фильтр форматов: %d", count)
	}
}

func TestCancellationLimitsAndUnsafeZIP(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	err := New().Scan(ctx, source.Definition{Path: dir}, func(e source.Entry) error { n++; cancel(); return nil })
	if !errors.Is(err, context.Canceled) || n != 1 {
		t.Fatalf("отмена: %d %v", n, err)
	}
	err = New(Options{MaxEntries: 1}).Scan(context.Background(), source.Definition{Path: dir}, func(e source.Entry) error { return nil })
	if !errors.Is(err, source.ErrLimitExceeded) {
		t.Fatalf("лимит: %v", err)
	}
	archive := filepath.Join(t.TempDir(), "bad.zip")
	writeZIP(t, archive, map[string]string{"../escape.txt": "bad"})
	err = New().Scan(context.Background(), source.Definition{Path: archive}, func(e source.Entry) error { t.Fatal("опасная запись выдана"); return nil })
	if err == nil {
		t.Fatal("небезопасный ZIP принят")
	}
}

func TestSymbolicDirectoryIsNotFollowed(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(dir, filepath.Join(dir, "cycle")); err != nil {
		t.Skip(err)
	}
	err := New().Scan(context.Background(), source.Definition{Path: dir, Recursive: true}, func(e source.Entry) error {
		t.Fatal("обнаружена несуществующая книга")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestScanComicFilenameAndNestedFolderMetadata(t *testing.T) {
	dir := t.TempDir()
	series := filepath.Join(dir, "(2024) Moon Keep")
	if err := os.Mkdir(series, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Moon Keep 003A.CBR", "Moon Keep (2025 Annual).cbz", "Moon Keep 003.epub"} {
		if err := os.WriteFile(filepath.Join(series, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeZIP(t, filepath.Join(dir, "collection.zip"), map[string]string{
		"Moon Keep/Vol 2/Moon Keep #003.cbz":           "fixture",
		"Moon Keep/Year Two/Moon Keep Year Two 03.cbr": "fixture",
	})
	entries := map[string]source.Entry{}
	err := New().Scan(t.Context(), source.Definition{ID: "local", Path: dir, Recursive: true}, func(entry source.Entry) error {
		entries[entry.Key] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 5 {
		t.Fatalf("число записей: %d", len(entries))
	}
	for _, tc := range []struct {
		key, format, series, volume, issue string
	}{
		{"file:(2024) Moon Keep/Moon Keep 003A.CBR", "cbr", "(2024) Moon Keep", "", "003A"},
		{"file:(2024) Moon Keep/Moon Keep (2025 Annual).cbz", "cbz", "", "", ""},
		{"file:(2024) Moon Keep/Moon Keep 003.epub", "epub", "", "", ""},
		{"zip:collection.zip\x00Moon Keep/Vol 2/Moon Keep #003.cbz", "cbz", "Moon Keep", "2", "003"},
		{"zip:collection.zip\x00Moon Keep/Year Two/Moon Keep Year Two 03.cbr", "cbr", "Moon Keep — Year Two", "", "03"},
	} {
		entry := entries[tc.key]
		if entry.SourceID != "local" || entry.Format != tc.format || entry.Metadata.Series != tc.series ||
			entry.Metadata.SeriesVolume != tc.volume || entry.Metadata.SeriesNumber != tc.issue {
			t.Fatalf("метаданные %q: %+v", tc.key, entry)
		}
	}
}
