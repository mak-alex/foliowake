package pdfandroid

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/reader"
)

func TestOpenPreservesDesktopPDFPositionAndRendersPhysicalPages(t *testing.T) {
	path, data := samplePDF(t)
	h := New(format.Options{})
	var rendered string
	h.call = func(_ context.Context, method string, input, result any) error {
		req := input.(pdfRequest)
		if req.Path != path || req.DeadlineMillis <= 0 {
			t.Fatalf("некорректный запрос к рендереру: %+v", req)
		}
		switch method {
		case "pages":
			*result.(*int) = 2
		case "render":
			if req.Page != 2 || req.DPI != 120 || req.MaxBytes <= 0 {
				t.Fatalf("некорректный запрос страницы: %+v", req)
			}
			rendered = req.Output
			out, err := os.OpenFile(rendered, os.O_WRONLY|os.O_TRUNC, 0)
			if err != nil {
				return err
			}
			defer out.Close()
			view := image.NewGray(image.Rect(0, 0, 40, 60))
			view.SetGray(1, 1, color.Gray{Y: 255})
			return png.Encode(out, view)
		default:
			t.Fatalf("неизвестный вызов: %q", method)
		}
		return nil
	}
	doc, err := h.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	contentID := fmt.Sprintf("sha256:%x", sha256.Sum256(data))
	if doc.ContentID != contentID || doc.Pages != 2 || len(doc.Chapters) != 2 ||
		!doc.Capabilities.FixedLayout || !doc.Capabilities.PageRendering || doc.Capabilities.Text {
		t.Fatalf("некорректные свойства документа: %+v", doc)
	}
	if pos, changed := reader.Restore(doc, book.Position{ContentID: contentID, Page: 2, Chapter: 1, Fraction: .75}); changed || pos.Page != 2 || pos.Chapter != 1 || pos.Fraction != .75 {
		t.Fatalf("изменена сохранённая позиция: %+v", pos)
	}
	image, mime, err := h.RenderPage(t.Context(), path, 2, 0)
	if err != nil || mime != "image/png" || len(image) == 0 {
		t.Fatalf("страница не отображена: %q %v", mime, err)
	}
	if _, err := os.Stat(rendered); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("временная страница не удалена: %v", err)
	}
}

func TestLimitsAndCancellationBeforeNativeCall(t *testing.T) {
	path, data := samplePDF(t)
	h := New(format.Options{MaxFileBytes: int64(len(data) - 1)})
	h.call = func(_ context.Context, _ string, _, _ any) error {
		t.Fatal("рендерер не должен открывать повреждённые и отменённые запросы")
		return nil
	}
	if _, err := h.Open(t.Context(), path); !errors.Is(err, format.ErrLimit) {
		t.Fatalf("ожидалось ограничение размера: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := h.Open(ctx, path); !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидалась отмена открытия: %v", err)
	}
	if _, _, err := h.RenderPage(t.Context(), path, 0, 0); err == nil {
		t.Fatal("принята страница с номером 0")
	}
}

func samplePDF(t *testing.T) (string, []byte) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "tests", "testdata", "scanned-two-pages.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sample.pdf")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path, data
}
