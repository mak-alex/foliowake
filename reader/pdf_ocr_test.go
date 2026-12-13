package reader_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/png"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/reader"
	"libreshelf/source"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestPDFOCRResumesAndKeepsPhysicalPageAnchors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("тестовый Tesseract запускается через локальный shell")
	}
	root := t.TempDir()
	counter := filepath.Join(root, "called")
	t.Setenv("FOLIO_TEST_OCR_CALLS", counter)
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeTestTesseract(t, root)
	original := filepath.Join(root, "mixed.pdf")
	raw := []byte("%PDF-1.4 synthetic mixed-page fixture")
	if err := os.WriteFile(original, raw, 0400); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	loc := source.Locator{Path: original}
	resolver := source.NewResolver(source.ResolveOptions{})
	defer resolver.Close()
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewGray(image.Rect(0, 0, 100, 100))); err != nil {
		t.Fatal(err)
	}
	registry := format.NewRegistry()
	if err := registry.Register(&ocrPDFTestHandler{raster: raster.Bytes()}); err != nil {
		t.Fatal(err)
	}
	openManager := func() *reader.Manager {
		m, err := reader.New(registry, resolver, reader.Options{
			CacheDir: filepath.Join(root, "render-cache"), PDFOCRDir: filepath.Join(root, "saved-ocr"),
		})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}

	m := openManager()
	originalSession, err := m.Open(ctx, loc, "pdf")
	if err != nil {
		t.Fatal(err)
	}
	id := originalSession.Document.ContentID
	m.CloseSession(originalSession.ID)
	got, err := m.RecognizePDF(ctx, loc, id, "ru+en", func(done, total int) error {
		if total != 3 {
			t.Fatalf("неверное число физических страниц: %d", total)
		}
		if done == 1 {
			return context.Canceled
		}
		return nil
	})
	if got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("отмена после первой страницы: %v, %v", got, err)
	}
	if ready, err := m.PDFOCRReady(ctx, id, ""); ready || err != nil {
		t.Fatalf("частичный результат был опубликован: %v, %v", ready, err)
	}
	if got, err := m.DocumentWithPDFOCR(ctx, originalSession.Document, ""); got != originalSession.Document || err != nil {
		t.Fatalf("несохранённый OCR попал в документ: %v", err)
	}
	m.Close()
	if err := os.RemoveAll(filepath.Join(root, "render-cache")); err != nil {
		t.Fatal(err)
	}
	m = openManager()
	defer m.Close()
	got, err = m.RecognizePDF(ctx, loc, id, "ru+en", nil)
	if err != nil || got.Revision == "" || got.ContentID != id || !got.Capabilities.Text {
		t.Fatalf("готовый смешанный PDF: %+v, %v", got, err)
	}
	if ready, err := m.PDFOCRReady(ctx, id, ""); ready || err != nil {
		t.Fatalf("подготовленный OCR опубликован без каталога: %v, %v", ready, err)
	}
	if ready, err := m.PDFOCRReady(ctx, id, got.Revision); !ready || err != nil {
		t.Fatalf("готовое OCR недоступно: %v, %v", ready, err)
	}
	calls, err := os.ReadFile(counter)
	if err != nil || string(calls) != "page\npage\n" {
		t.Fatalf("должны быть распознаны две страницы и пропущен встроенный текст: %s, %v", calls, err)
	}
	hits, total, err := reader.Search(ctx, got.Document, "МАЯК", 20)
	if err != nil || total != 2 || !slices.Equal([]int{hits[0].Chapter, hits[1].Chapter}, []int{0, 2}) {
		t.Fatalf("поиск по физическим страницам: %v, %d, %v", hits, total, err)
	}
	embeddedHits, total, err := reader.Search(ctx, got.Document, "Riverstone", 20)
	if err != nil || total != 1 || embeddedHits[0].Chapter != 1 {
		t.Fatalf("встроенная страница потерялась или дублировалась: %v, %d, %v", embeddedHits, total, err)
	}
	session, err := m.Open(ctx, loc, "pdf")
	if err != nil {
		t.Fatal(err)
	}
	restored, err := m.DocumentWithPDFOCR(ctx, session.Document, got.Revision)
	if err != nil || restored == session.Document || restored.ContentID != id ||
		len(session.Document.Chapters[0].Blocks) != 0 || len(restored.Chapters[0].Blocks) != 1 || restored.Chapters[0].Blocks[0].Text != "СЕВЕРНЫЙ МАЯК" {
		t.Fatalf("OCR должен дополнять копию исходного документа: %+v, %v", restored, err)
	}
	layer, err := m.PDFPageText(ctx, session.ID, 1, got.Revision)
	if err != nil || layer.Page != 1 || layer.Chapter != 0 || layer.Width != 600 || len(layer.Words) != 2 ||
		layer.Words[1].XMin != 300 || layer.Words[1].Offset == nil || *layer.Words[1].Offset != hits[0].Offset || layer.Blocks[0] != "СЕВЕРНЫЙ МАЯК" {
		t.Fatalf("поиск и координаты не совпадают: %+v, %v", layer, err)
	}
	if _, err := m.RecognizePDF(ctx, loc, id, "ru+en", nil); err != nil {
		t.Fatal(err)
	}
	repeated, err := os.ReadFile(counter)
	if err != nil || !bytes.Equal(repeated, calls) {
		t.Fatalf("готовые страницы распознаны повторно: %s, %v", repeated, err)
	}
	if _, err := m.RecognizePDF(ctx, loc, "sha256:"+strings.Repeat("b", 64), "en", nil); err == nil {
		t.Fatal("запущено OCR для другого содержимого")
	}
	unchanged, err := os.ReadFile(original)
	if err != nil || !bytes.Equal(raw, unchanged) {
		t.Fatal("оригинал PDF был изменён")
	}
}

func writeTestTesseract(t *testing.T, dir string) {
	t.Helper()
	const command = `#!/bin/sh
case "$1" in
  --list-langs) printf 'List of available languages (2):\neng\nrus\n'; exit 0 ;;
  --version) printf 'tesseract 5.5-test\n'; exit 0 ;;
esac
[ "$*" = 'stdin stdout -l rus+eng tsv' ] || exit 2
[ "$OMP_THREAD_LIMIT" = 1 ] || exit 3
cat > /dev/null
printf 'page\n' >> "$FOLIO_TEST_OCR_CALLS"
printf 'level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\n'
printf '5\t1\t1\t1\t1\t1\t10\t20\t35\t12\t98\tСЕВЕРНЫЙ\n'
printf '5\t1\t1\t1\t1\t2\t50\t20\t20\t12\t98\tМАЯК\n'
`
	if err := os.WriteFile(filepath.Join(dir, "tesseract"), []byte(command), 0700); err != nil {
		t.Fatal(err)
	}
}

type ocrPDFTestHandler struct{ raster []byte }

func (*ocrPDFTestHandler) ID() string           { return "pdf" }
func (*ocrPDFTestHandler) Extensions() []string { return []string{".pdf"} }
func (*ocrPDFTestHandler) Capabilities() book.Capabilities {
	return book.Capabilities{FixedLayout: true, PageRendering: true}
}
func (*ocrPDFTestHandler) Inspect(context.Context, string) (book.Metadata, error) {
	return book.Metadata{}, nil
}
func (handler *ocrPDFTestHandler) Open(_ context.Context, file string) (*book.Document, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	return &book.Document{
		Format: "pdf", ContentID: fmt.Sprintf("sha256:%x", sha256.Sum256(data)), Pages: 3, Capabilities: handler.Capabilities(),
		Chapters: []book.Chapter{{ID: "page-1"}, {ID: "page-2", Blocks: []book.Block{{Text: "Riverstone"}}}, {ID: "page-3"}},
	}, nil
}
func (*ocrPDFTestHandler) ExtractPageText(context.Context, string, int) (book.PageText, error) {
	return book.PageText{Width: 600, Height: 400}, nil
}
func (handler *ocrPDFTestHandler) RenderPage(_ context.Context, _ string, page, _ int) ([]byte, string, error) {
	if page == 2 {
		return nil, "", errors.New("встроенная страница не должна растрироваться")
	}
	return handler.raster, "image/png", nil
}
