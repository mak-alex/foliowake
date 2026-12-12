package integration

import (
	"bytes"
	"image/png"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/demo"
	"libreshelf/source"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestFilesScanIndexesEmbeddedPDFMetadataBeforeOpening(t *testing.T) {
	if _, err := exec.LookPath("pdfinfo"); err != nil {
		t.Skip("для проверки требуется Poppler")
	}
	ctx := t.Context()
	root := t.TempDir()
	if _, err := demo.Generate(ctx, filepath.Join(root, "sample")); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, filepath.Join(root, "profile"))
	path := filepath.Join(root, "Имя из загрузки.pdf")
	if err := os.Rename(filepath.Join(root, "sample", "books", "The Geometry of Quiet.pdf"), path); err != nil {
		t.Fatal(err)
	}
	def := source.Definition{ID: "uploaded", Kind: "files", Path: path, Enabled: true}
	if err := app.Catalog.UpsertBatch(ctx, []source.Entry{{
		Key: "file:" + filepath.Base(path), SourceID: def.ID, Location: source.Locator{Path: path},
		Format: "pdf", Availability: "present", Metadata: book.Metadata{Title: "Имя из загрузки"},
	}}, 0); err != nil {
		t.Fatal(err)
	}
	scanSource(t, app, def)
	page, err := app.Catalog.Search(ctx, catalog.Query{Q: "Geometry", SourceID: def.ID, Formats: []string{"pdf"}})
	if err != nil || page.Total != 1 || page.Items[0].Metadata.Title != "The Geometry of Quiet" ||
		page.Items[0].MetadataSource != "embedded" {
		t.Fatalf("каталог PDF после сканирования: %+v, %v", page, err)
	}
	authors, err := app.Catalog.Authors(ctx, catalog.Query{Q: "Rowan", SourceID: def.ID})
	if err != nil || authors.Total != 1 || authors.Items[0].Name != "Alex Rowan" {
		t.Fatalf("поиск авторов PDF после сканирования: %+v, %v", authors, err)
	}
	id := page.Items[0].ID
	if _, err := exec.LookPath("pdftoppm"); err == nil {
		data, mime, err := app.Cover(ctx, id)
		if err != nil || mime != "image/png" || page.Items[0].CoverSource != "embedded" {
			t.Fatalf("обложка PDF до открытия: %s, %v", mime, err)
		}
		if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
	}
	before := page.Items[0]
	legacy := book.Metadata{Title: "Имя из загрузки", Language: "und-Latn", CoverID: before.Metadata.CoverID}
	if err := app.Catalog.SetMetadata(ctx, id, legacy, false); err != nil {
		t.Fatal(err)
	}
	scan, err := app.ScanSource(def.ID)
	if err != nil || awaitJob(t, app, scan).State != "completed" {
		t.Fatalf("повторное сканирование PDF: %v", err)
	}
	after, err := app.Catalog.Get(ctx, id)
	if err != nil || after.Metadata.Title != before.Metadata.Title || len(after.Metadata.Authors) != 1 ||
		after.Metadata.Authors[0] != "Alex Rowan" || after.Metadata.Language != "und-Latn" || after.CoverPath != before.CoverPath {
		t.Fatalf("повторное сканирование не восстановило сведения прежней записи: %+v, %v", after, err)
	}
}
