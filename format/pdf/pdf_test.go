package pdf_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image/png"
	"libreshelf/format"
	"libreshelf/format/pdf"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// makePDF создаёт настоящий PDF с таблицей xref, текстом либо растровой страницей.
func makePDF(scanned bool) []byte {
	return makePDFWithSecondPage(scanned, "", "")
}

func makePDFWithSecondPage(scanned bool, properties, contents string) []byte {
	first := "BT /F1 16 Tf 30 350 Td (First physical page) Tj ET"
	second := "BT /F1 16 Tf 30 350 Td (Second physical page) Tj ET"
	if contents != "" {
		second = contents
	}
	return makePDFWithPages(scanned, properties, first, second,
		"<< /Title (Local PDF sample) /Author (Test Reader) /Subject (Actual page rendering) /CreationDate (D:20240101000000Z) >>")
}

func makePDFWithPages(scanned bool, properties, first, second, information string) []byte {
	resources := "/Font << /F1 5 0 R >>"
	fontOrImage := "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"
	if scanned {
		first = "q 180 0 0 240 30 30 cm /Im1 Do Q"
		second = "q 160 0 0 220 50 50 cm /Im1 Do Q"
		resources = "/XObject << /Im1 5 0 R >>"
		rgb := []byte{255, 0, 0, 0, 255, 0, 0, 0, 255, 230, 230, 230}
		fontOrImage = fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width 2 /Height 2 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n%s\nendstream", len(rgb), rgb)
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 6 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 400] /Resources << " + resources + " >> /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(first), first), fontOrImage,
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 400] " + properties + " /Resources << " + resources + " >> /Contents 7 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(second), second),
		information,
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	offsets := []int{0}
	for i, object := range objects {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info 8 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return out.Bytes()
}

func pdfUnicodeLines(lines ...string) string {
	var stream strings.Builder
	for i, line := range lines {
		fmt.Fprintf(&stream, "BT /F1 12 Tf 25 %d Td /Span << /ActualText <FEFF", 370-i*19)
		for _, unit := range utf16.Encode([]rune(line)) {
			fmt.Fprintf(&stream, "%04X", unit)
		}
		stream.WriteString("> >> BDC (text) Tj EMC ET\n")
	}
	return stream.String()
}

func TestPDFUsesConfirmedBibliographicImprint(t *testing.T) {
	needPoppler(t)
	const title = "Чтение длинных документов: проверочный выпуск"
	const description = "Пособие предлагает практические упражнения по работе с документами и объясняет, как проверять результаты поиска."
	catalog := []string{"ББК 76.1", "УДК 002", "М40", "Морозова Ирина",
		"М40 Чтение длинных документов: проверочный вы-", "пуск. — М.: Издательство, 2021. — 304 с.: ил.",
		"ISBN 978-5-4461-1655-3"}
	h := pdf.New(format.Options{})
	titlePage := pdfUnicodeLines("ИРИНА МОРОЗОВА", "ЧТЕНИЕ ДЛИННЫХ ДОКУМЕНТОВ")
	for _, test := range []struct {
		name, titlePage, information, title, author, description string
		rating                                                   bool
	}{
		{"подтверждённая запись", titlePage, "<< >>", title, "Ирина Морозова", description, true},
		{"сохраняются вложенные поля", titlePage, "<< /Title (Embedded title) /Author (Embedded author) /Subject (Embedded abstract) >>",
			"Embedded title", "Embedded author", "Embedded abstract", true},
		{"нет границы аннотации", titlePage, "<< >>", title, "Ирина Морозова", "", false},
		{"нет подтверждения автора", pdfUnicodeLines("ДРУГОЙ АВТОР", "ЧТЕНИЕ ДЛИННЫХ ДОКУМЕНТОВ"),
			"<< >>", "Имя файла Ирина Морозова", "", "", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			lines := append(append([]string(nil), catalog...), description)
			if test.rating {
				lines = append(lines, "16+ (В соответствии с законом)")
			}
			lines = append(lines, "© Издание на русском языке, 2021")
			filename := write(t, "Имя файла Ирина Морозова.pdf",
				makePDFWithPages(false, "", test.titlePage, pdfUnicodeLines(lines...), test.information))
			metadata, err := h.Inspect(t.Context(), filename)
			if err != nil {
				t.Fatal(err)
			}
			if metadata.Title != test.title || metadata.Description != test.description || (test.author == "" && len(metadata.Authors) != 0) ||
				(test.author != "" && (len(metadata.Authors) != 1 || metadata.Authors[0] != test.author || metadata.Language != "ru")) {
				t.Fatalf("распознанные сведения: %+v", metadata)
			}
			doc, err := h.Open(t.Context(), filename)
			if err != nil || doc.Metadata.Title != metadata.Title || strings.Join(doc.Metadata.Authors, ",") != strings.Join(metadata.Authors, ",") ||
				doc.Metadata.Language != metadata.Language || doc.Metadata.Description != metadata.Description {
				t.Fatalf("читалка использует другие метаданные: %+v, %v", doc, err)
			}
		})
	}
}

func TestPDFTextCoordinatesMatchRotatedPNG(t *testing.T) {
	needPoppler(t)
	name := write(t, "rotated.pdf", makePDFWithSecondPage(false, "/CropBox [20 50 280 370] /Rotate 90", "BT /F1 16 Tf 60 320 Td (Rotated page) Tj ET"))
	h := pdf.New(format.Options{})
	layer, err := h.ExtractPageText(t.Context(), name, 2)
	if err != nil {
		t.Fatal(err)
	}
	data, _, err := h.RenderPage(t.Context(), name, 2, 72)
	if err != nil {
		t.Fatal(err)
	}
	image, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if layer.Width != 320 || layer.Height != 260 || image.Bounds().Dx() != 320 || image.Bounds().Dy() != 260 || len(layer.Words) != 2 || layer.Words[0].Text != "Rotated" {
		t.Fatalf("геометрия повёрнутой страницы: %+v, PNG %v", layer, image.Bounds())
	}
	for _, word := range layer.Words {
		ink := 0
		for y := int(word.YMin * float64(image.Bounds().Dy()) / layer.Height); y < int(word.YMax*float64(image.Bounds().Dy())/layer.Height); y++ {
			for x := int(word.XMin * float64(image.Bounds().Dx()) / layer.Width); x < int(word.XMax*float64(image.Bounds().Dx())/layer.Width); x++ {
				r, _, _, _ := image.At(x, y).RGBA()
				if r < 16000 {
					ink++
				}
			}
		}
		if ink < 10 {
			t.Fatalf("границы %q не попадают на текст в PNG: %+v", word.Text, word)
		}
	}
}
func write(t *testing.T, name string, data []byte) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), name)
	if e := os.WriteFile(file, data, 0600); e != nil {
		t.Fatal(e)
	}
	return file
}
func needPoppler(t *testing.T) {
	t.Helper()
	for _, command := range []string{"pdfinfo", "pdftotext", "pdftoppm"} {
		if _, e := exec.LookPath(command); e != nil {
			t.Skipf("real PDF backend unavailable: %s", command)
		}
	}
}

func TestRealPDFPagesTextMetadataAndRendering(t *testing.T) {
	needPoppler(t)
	raw := makePDF(false)
	name := write(t, "actual.pdf", raw)
	h := pdf.New(format.Options{})
	meta, e := h.Inspect(context.Background(), name)
	if e != nil {
		t.Fatal(e)
	}
	if meta.Title != "Local PDF sample" || len(meta.Authors) != 1 || meta.Authors[0] != "Test Reader" {
		t.Fatalf("metadata: %+v", meta)
	}
	d, e := h.Open(context.Background(), name)
	if e != nil {
		t.Fatal(e)
	}
	if d.Pages != 2 || len(d.Chapters) != 2 || !d.Capabilities.Text || !d.Capabilities.PageRendering || d.Capabilities.TOC {
		t.Fatalf("pages/capabilities: %+v", d)
	}
	if len(d.Chapters[0].Blocks) != 1 || !strings.Contains(d.Chapters[0].Blocks[0].Text, "First physical page") || !strings.Contains(d.Chapters[1].Blocks[0].Text, "Second physical page") {
		t.Fatalf("physical page mapping: %+v", d.Chapters)
	}
	digest := sha256.Sum256(raw)
	if d.ContentID != "sha256:"+hex.EncodeToString(digest[:]) {
		t.Fatal("PDF hash mismatch")
	}
	if d.Metadata.CoverID == "" || len(d.Resources) != 1 {
		t.Fatalf("missing first-page preview: %+v", d.Warnings)
	}
	one, mime, e := h.RenderPage(context.Background(), name, 1, 72)
	if e != nil {
		t.Fatal(e)
	}
	if mime != "image/png" {
		t.Fatal(mime)
	}
	dimensions, e := png.DecodeConfig(bytes.NewReader(one))
	if e != nil {
		t.Fatal(e)
	}
	if dimensions.Width != 300 || dimensions.Height != 400 {
		t.Fatalf("72 DPI dimensions: %+v", dimensions)
	}
	two, _, e := h.RenderPage(context.Background(), name, 2, 72)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Equal(one, two) {
		t.Fatal("different physical pages rendered identically")
	}
	larger, _, e := h.RenderPage(context.Background(), name, 1, 144)
	if e != nil {
		t.Fatal(e)
	}
	dimensions, e = png.DecodeConfig(bytes.NewReader(larger))
	if e != nil || dimensions.Width != 600 || dimensions.Height != 800 {
		t.Fatalf("144 DPI dimensions: %+v %v", dimensions, e)
	}
	for _, page := range []int{0, 3} {
		if _, _, e = h.RenderPage(context.Background(), name, page, 72); e == nil {
			t.Fatalf("invalid page %d accepted", page)
		}
	}
}

func TestLargeOutlineKeepsPDFReadable(t *testing.T) {
	needPoppler(t)
	bookmarks := make([]pdfcpu.Bookmark, 513)
	for i := range bookmarks {
		bookmarks[i] = pdfcpu.Bookmark{Title: fmt.Sprintf("Section %d", i+1), PageFrom: 2}
	}
	var output bytes.Buffer
	config := model.NewStatelessConfiguration()
	config.Offline = true
	if err := api.AddBookmarks(t.Context(), bytes.NewReader(makePDF(false)), &output, bookmarks, false, config); err != nil {
		t.Fatal(err)
	}

	h := pdf.New(format.Options{})
	doc, err := h.Open(t.Context(), write(t, "large-outline.pdf", output.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Pages != 2 || len(doc.Chapters) != 2 || len(doc.Chapters[1].Blocks) == 0 ||
		!strings.Contains(doc.Chapters[1].Blocks[0].Text, "Second physical page") {
		t.Fatalf("оглавление изменило физические страницы: %+v", doc.Chapters)
	}
	if len(doc.TOC) != 512 || doc.TOC[511].Title != "Section 512" || doc.TOC[511].Chapter != 1 {
		t.Fatalf("ожидались первые 512 пунктов оглавления, получено %d", len(doc.TOC))
	}
}

func TestRealScannedPDFIsNotEmptyTextBook(t *testing.T) {
	needPoppler(t)
	name := write(t, "scan.pdf", makePDF(true))
	h := pdf.New(format.Options{})
	d, e := h.Open(context.Background(), name)
	if e != nil {
		t.Fatal(e)
	}
	if d.Pages != 2 || d.Capabilities.Text || !d.Capabilities.PageRendering || len(d.Chapters) != 2 {
		t.Fatalf("scanned document: %+v", d)
	}
	if len(d.Chapters[0].Blocks) != 0 || len(d.Warnings) == 0 {
		t.Fatal("scan was fabricated as text")
	}
	page, _, e := h.RenderPage(context.Background(), name, 1, 72)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = png.Decode(bytes.NewReader(page)); e != nil {
		t.Fatal(e)
	}
}

func TestPDFLimitsAndMalformed(t *testing.T) {
	needPoppler(t)
	name := write(t, "test.pdf", makePDF(false))
	for _, options := range []format.Options{{MaxFileBytes: 30}, {MaxPages: 1}, {MaxChapters: 1}} {
		if _, e := pdf.New(options).Open(context.Background(), name); !errors.Is(e, format.ErrLimit) {
			t.Fatalf("limit: %v", e)
		}
	}
	if _, e := pdf.New(format.Options{}).Open(context.Background(), write(t, "broken.pdf", []byte("%PDF-1.4 broken"))); e == nil {
		t.Fatal("malformed PDF accepted")
	}
	if _, _, e := pdf.New(format.Options{}).RenderPage(context.Background(), name, 1, 10000); e == nil {
		t.Fatal("unbounded DPI accepted")
	}
}

func executable(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell executable fixture is Unix-specific")
	}
	filename := write(t, "backend", []byte("#!/bin/sh\n"+body+"\n"))
	if e := os.Chmod(filename, 0700); e != nil {
		t.Fatal(e)
	}
	return filename
}

func TestPDFProcessCancellationAndOutputLimit(t *testing.T) {
	name := write(t, "test.pdf", makePDF(false))
	hanging := executable(t, "exec sleep 5")
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, e := pdf.New(format.Options{PDFInfoCommand: hanging}).Inspect(ctx, name)
	if !errors.Is(e, context.DeadlineExceeded) {
		t.Fatalf("cancel: %v", e)
	}
	if time.Since(started) > 2*time.Second {
		t.Fatal("PDF process did not stop promptly")
	}
	_, e = pdf.New(format.Options{PDFInfoCommand: hanging, PDFTimeout: 40 * time.Millisecond}).Inspect(context.Background(), name)
	if !errors.Is(e, context.DeadlineExceeded) {
		t.Fatalf("backend timeout: %v", e)
	}
}

func TestPDFPageTextProcessCancellationAndOutputLimit(t *testing.T) {
	needPoppler(t)
	name := write(t, "text.pdf", makePDF(false))
	h := pdf.New(format.Options{MaxResourceBytes: 256})
	if _, err := h.ExtractPageText(t.Context(), name, 2); !errors.Is(err, format.ErrLimit) {
		t.Fatalf("ограничение вывода координат не сработало: %v", err)
	}
	h = pdf.New(format.Options{PDFTextCommand: executable(t, "exec sleep 5")})
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := h.ExtractPageText(ctx, name, 2); !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 2*time.Second {
		t.Fatalf("процесс извлечения координат не завершился при отмене: %v", err)
	}
}

func TestPDFTextProcessLimitsPreserveGraphicReading(t *testing.T) {
	needPoppler(t)
	name := write(t, "with-text.pdf", makePDF(false))
	t.Run("timeout", func(t *testing.T) {
		hanging := executable(t, "exec sleep 5")
		h := pdf.New(format.Options{PDFTextCommand: hanging, PDFTimeout: time.Second})
		assertGraphicOnly(t, h, name)
	})
	t.Run("output limit", func(t *testing.T) {
		producing := executable(t, "while :; do printf '0123456789012345678901234567890123456789012345678901234567890123456789012345678901234567890123456789'; done")
		h := pdf.New(format.Options{PDFTextCommand: producing, MaxFileBytes: 4096})
		assertGraphicOnly(t, h, name)
	})
}

func TestPDFMissingTextBackendPreservesGraphicReading(t *testing.T) {
	needPoppler(t)
	h := pdf.New(format.Options{PDFTextCommand: filepath.Join(t.TempDir(), "not-installed")})
	assertGraphicOnly(t, h, write(t, "test.pdf", makePDF(false)))
}

func assertGraphicOnly(t *testing.T, h *pdf.Handler, name string) {
	t.Helper()
	d, e := h.Open(t.Context(), name)
	if e != nil {
		t.Fatal(e)
	}
	if d.Capabilities.Text || d.Pages != 2 || !d.Capabilities.PageRendering {
		t.Fatalf("backend availability: %+v", d)
	}
	if !strings.Contains(strings.Join(d.Warnings, " "), "ошибки извлечения") {
		t.Fatalf("text process error incorrectly presented as confirmed scan: %+v", d.Warnings)
	}
	image, mime, e := h.RenderPage(t.Context(), name, 2, 72)
	if e != nil || mime != "image/png" {
		t.Fatalf("render page 2: %q, %v", mime, e)
	}
	if _, e = png.Decode(bytes.NewReader(image)); e != nil {
		t.Fatalf("decode real PDF page: %v", e)
	}
}
