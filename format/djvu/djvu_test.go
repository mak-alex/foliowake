package djvu

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"io"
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
		return pageCount(t.Context(), bytes.NewReader(data), int64(len(data)), 5, 10, nil)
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

func TestBundledComponentDirectory(t *testing.T) {
	data, err := os.ReadFile("../../tests/testdata/synthetic-shared.djvu")
	if err != nil {
		t.Fatal(err)
	}
	// Проверенный вывод bzz для DIRM тестового файла.
	directory := []byte("\x00\x00\x8e\x00\x00\x3c\x00\x00\x96\x00\x00\x96\x01\x03\x01\x01" +
		"1.djvu\x00shared_anno.iff\x00blank.djvu\x002.djvu\x00")
	decode := func(io.Reader) ([]byte, error) { return directory, nil }
	read := func(data []byte, decode directoryDecoder) (int, error) {
		return pageCount(t.Context(), bytes.NewReader(data), int64(len(data)), 5, 10, decode)
	}
	if _, err := read(data, nil); !errors.Is(err, errSharedDirectory) {
		t.Fatalf("не запрошена проверка каталога: %v", err)
	}
	if pages, err := read(data, decode); pages != 3 || err != nil {
		t.Fatalf("страницы: %d, %v", pages, err)
	}
	missing := bytes.Replace(data, []byte("shared_anno.iff"), []byte("missing_ref.iff"), 1)
	if _, err := read(missing, decode); !errors.Is(err, format.ErrUnsupported) {
		t.Fatalf("принята ссылка на отсутствующий компонент: %v", err)
	}
	wrongSize := bytes.Clone(directory)
	wrongSize[5]++
	if _, err := read(data, func(io.Reader) ([]byte, error) { return wrongSize, nil }); !errors.Is(err, format.ErrMalformed) {
		t.Fatalf("каталог с неверным размером компонента принят: %v", err)
	}
}

func TestDecodersReadBundledSharedComponents(t *testing.T) {
	for _, name := range []string{"DjVuLibre", "Android"} {
		t.Run(name, func(t *testing.T) {
			var h *Handler
			var err error
			if name == "DjVuLibre" {
				dir := os.Getenv("FOLIOWAKE_DJVULIBRE_DIR")
				if dir == "" {
					t.Skip("нужен FOLIOWAKE_DJVULIBRE_DIR")
				}
				h, err = New(format.Options{}, dir)
			} else {
				program := os.Getenv("FOLIOWAKE_DJVU_TEST_DECODER")
				if program == "" {
					t.Skip("нужен абсолютный путь к собранному декодеру Android")
				}
				var executable *ExecutableHandler
				executable, err = NewExecutable(format.Options{}, program)
				if err == nil {
					h = executable.Handler
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, fixture := range []struct {
				name  string
				pages int
				text  string
			}{
				{"synthetic-shared.djvu", 3, ""},
				{"synthetic-shared-dictionary.djvu", 2, "Synthetic shared dictionary page two"},
			} {
				t.Run(fixture.name, func(t *testing.T) {
					file := "../../tests/testdata/" + fixture.name
					doc, err := h.Open(t.Context(), file)
					if err != nil {
						t.Fatal(err)
					}
					if doc.Pages != fixture.pages || len(doc.Resources) != 1 {
						t.Fatalf("страницы или обложка отсутствуют: %d, %d", doc.Pages, len(doc.Resources))
					}
					last := doc.Chapters[fixture.pages-1]
					if fixture.text != "" && (len(last.Blocks) != 1 || last.Blocks[0].Text != fixture.text) {
						t.Fatalf("не прочитан текст последней страницы: %+v", last.Blocks)
					}
					raw, _, err := h.RenderPage(t.Context(), file, fixture.pages, 72)
					if err != nil {
						t.Fatal(err)
					}
					image, err := png.Decode(bytes.NewReader(raw))
					if err != nil {
						t.Fatal(err)
					}
					if image.Bounds().Dx() <= image.Bounds().Dy() {
						t.Fatalf("не открылась горизонтальная последняя страница: %v", image.Bounds())
					}
					if fixture.text != "" {
						if !hasDarkPixel(image) {
							t.Fatal("страница с общим словарём пуста")
						}
					}
				})
			}
		})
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

func hasDarkPixel(img image.Image) bool {
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			r, _, _, _ := img.At(x, y).RGBA()
			if r < 0x4000 {
				return true
			}
		}
	}
	return false
}
