package integration

import (
	"archive/zip"
	"context"
	"libreshelf/catalog"
	"libreshelf/source"
	"os"
	"path/filepath"
	"testing"
)

func TestFolderScanAppliesAdjacentINPXWithoutAddingSource(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	books := filepath.Join(root, "Books")
	archives := filepath.Join(books, "archives")
	if err := os.MkdirAll(archives, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, member, body string) {
		t.Helper()
		out, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer out.Close()
		zw := zip.NewWriter(out)
		w, err := zw.Create(member)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(archives, "archive.zip"), "123.fb2", "synthetic member")
	index := filepath.Join(archives, "catalog.inpx")
	write(index, "archive.inp", "Автор,Анна\x04sf\x04Книга из индекса\x04Серия\x041\x04123\x0416\x04123\x040\x04fb2\x042026-12-12\x04ru\r\n")
	app := newApp(t, filepath.Join(root, "data"))
	scanSource(t, app, source.Definition{ID: "books", Kind: "files", Name: "Books", Path: books, Recursive: true, Enabled: true})
	page, err := app.Catalog.Search(ctx, catalog.Query{SourceID: "books"})
	if err != nil || page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("каталог: %+v, %v", page, err)
	}
	got := page.Items[0]
	if got.ID != catalog.ID("books", "zip:archives/archive.zip\x00123.fb2") ||
		got.Metadata.Title != "Книга из индекса" || got.Metadata.Language != "ru" || got.MetadataSource != "inpx" {
		t.Fatalf("запись: %+v", got)
	}
	for _, def := range app.SourceDefinitions() {
		if def.Kind != "opds" && def.ID != "books" {
			t.Fatalf("добавлен лишний источник: %+v", def)
		}
	}
}
