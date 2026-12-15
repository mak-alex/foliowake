package djvu

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image/png"
	"libreshelf/format"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixture = "../../tests/testdata/synthetic-pages.djvu"

func TestBundledPageDirectory(t *testing.T) {
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	read := func(data []byte) (int, error) {
		return pageCount(t.Context(), bytes.NewReader(data), int64(len(data)), 5, 10)
	}
	if n, err := read(data); n != 3 || err != nil {
		t.Fatalf("страницы: %d, %v", n, err)
	}
	if _, err := read(data[:50]); !errors.Is(err, format.ErrMalformed) {
		t.Fatalf("усечённый контейнер: %v", err)
	}
	indirect := bytes.Clone(data)
	indirect[24] &= 0x7f
	if _, err := read(indirect); !errors.Is(err, format.ErrUnsupported) {
		t.Fatalf("раздельный контейнер: %v", err)
	}
}

func TestDjVuLibreReadsPhysicalPages(t *testing.T) {
	dir := os.Getenv("FOLIOWAKE_DJVULIBRE_DIR")
	if dir == "" {
		t.Skip("для проверки установленного DjVuLibre нужен FOLIOWAKE_DJVULIBRE_DIR")
	}
	h, err := New(format.Options{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := h.Open(t.Context(), fixture)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Pages != 3 || len(doc.Chapters) != 3 || len(doc.Resources) != 1 || !doc.Capabilities.Text ||
		len(doc.Chapters[1].Blocks) != 0 || len(doc.Chapters[2].Blocks) != 1 ||
		doc.Chapters[2].Blocks[0].Text != "Synthetic page number 2" {
		t.Fatalf("текст или изображения: %+v", doc.Chapters)
	}
	raw, mime, err := h.RenderPage(t.Context(), fixture, 3, 72)
	if err != nil || mime != "image/png" {
		t.Fatalf("страница: %s, %v", mime, err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	bounds := img.Bounds()
	if bounds.Dx() != 720 || bounds.Dy() != 540 {
		t.Fatalf("размер страницы: %v", bounds)
	}
	if _, _, err := h.RenderPage(t.Context(), fixture, 4, 72); err == nil {
		t.Fatal("принята отсутствующая страница")
	}
}

func TestDjVuLibreDiagnosesDocumentWithoutText(t *testing.T) {
	dir := os.Getenv("FOLIOWAKE_DJVULIBRE_DIR")
	if dir == "" {
		t.Skip("для проверки установленного DjVuLibre нужен FOLIOWAKE_DJVULIBRE_DIR")
	}
	h, err := New(format.Options{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	// Вторая страница тестового контейнера содержит только изображение.
	offset := int(binary.BigEndian.Uint32(data[31:35]))
	end := offset + 8 + int(binary.BigEndian.Uint32(data[offset+4:offset+8]))
	filename := filepath.Join(t.TempDir(), "scan.djv")
	if err := os.WriteFile(filename, append([]byte("AT&T"), data[offset:end]...), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := h.Open(t.Context(), filename)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Pages != 1 || doc.Capabilities.Text || doc.TextError != nil || !strings.Contains(strings.Join(doc.Warnings, " "), "не содержит текстового слоя") {
		t.Fatalf("нет диагностики для графической страницы: %+v", doc.Warnings)
	}
}
