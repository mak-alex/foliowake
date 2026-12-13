package pdf

import (
	"bytes"
	"context"
	"errors"
	"libreshelf/book"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

type cancelAfterPDFWrite struct {
	context.Context
	cancel context.CancelFunc
	dir    string
	seen   bool
}

func (c *cancelAfterPDFWrite) Err() error {
	files, _ := filepath.Glob(filepath.Join(c.dir, ".prepare-annotated-pdf-*"))
	for _, name := range files {
		if info, err := os.Stat(name); err == nil && info.Size() > 0 {
			c.seen = true
			c.cancel()
			break
		}
	}
	return c.Context.Err()
}

func TestWriteAnnotatedCopyDropsUnsafeAndCancelledOutput(t *testing.T) {
	raw, err := os.ReadFile("../../tests/testdata/pdf-annotation-export.pdf")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	original := filepath.Join(root, "source.pdf")
	if err := os.WriteFile(original, raw, 0444); err != nil {
		t.Fatal(err)
	}
	mark := ExportAnnotation{ID: "test", Kind: "area", Page: 2, Areas: []book.PageRegion{{X: .9, Y: .2, Width: .2, Height: .3}}}
	if file, err := WriteAnnotatedCopy(t.Context(), original, root, []ExportAnnotation{mark}); file != "" || err == nil {
		t.Fatalf("область вне PDF создала файл: %q, %v", file, err)
	}
	mark.Areas[0].X = .4
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	probe := &cancelAfterPDFWrite{Context: ctx, cancel: cancel, dir: root}
	if file, err := WriteAnnotatedCopy(probe, original, root, []ExportAnnotation{mark}); file != "" || !errors.Is(err, context.Canceled) || !probe.seen {
		t.Fatalf("отмена не удалила начатую копию: %q, %v, запись началась: %t", file, err, probe.seen)
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 1 || files[0].Name() != "source.pdf" {
		t.Fatalf("после отмены остались временные файлы: %v, %v", files, err)
	}
	if current, err := os.ReadFile(original); err != nil || !bytes.Equal(raw, current) {
		t.Fatalf("исходный файл изменился: %v", err)
	}
}

func TestWriteAnnotatedCopyPreservesCompatibleRevision(t *testing.T) {
	raw, err := os.ReadFile("../../tests/testdata/pdf-annotation-export.pdf")
	if err != nil {
		t.Fatal(err)
	}
	legacy := bytes.Replace(raw, []byte("%PDF-1.4"), []byte("%PDF-1.3"), 1)
	modern := bytes.Replace(raw, []byte("%PDF-1.4"), []byte("%PDF-2.0"), 1)
	// В PDF 2.0 уже существующая видимая заметка тоже требует вид.
	annots := []byte("/Annots [9 0 R]")
	modern = bytes.Replace(modern, annots, bytes.Repeat([]byte(" "), len(annots)), 1)
	var stream, encrypted bytes.Buffer
	if err := api.Optimize(t.Context(), bytes.NewReader(raw), &stream, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := api.Encrypt(t.Context(), bytes.NewReader(raw), &encrypted, model.NewAESConfiguration("", "fixture", 128)); err != nil {
		t.Fatal(err)
	}
	for _, input := range []struct {
		name string
		data []byte
		fail string
	}{
		{name: "classic", data: raw},
		{name: "stream", data: stream.Bytes()},
		{name: "2.0", data: modern},
		{name: "1.3", data: legacy, fail: "1.4"},
		{name: "encrypted", data: encrypted.Bytes(), fail: "зашифрованного"},
	} {
		t.Run(input.name, func(t *testing.T) {
			temp := t.TempDir()
			source := filepath.Join(temp, "original.pdf")
			if err := os.WriteFile(source, input.data, 0600); err != nil {
				t.Fatal(err)
			}
			mark := ExportAnnotation{ID: "test", Kind: "area", Text: "Область ☀", Page: 2, Areas: []book.PageRegion{{X: .2, Y: .26, Width: .28, Height: .29}}}
			output, err := WriteAnnotatedCopy(t.Context(), source, temp, []ExportAnnotation{mark})
			if input.fail != "" {
				if err == nil || !strings.Contains(err.Error(), input.fail) || output != "" {
					t.Fatalf("экспорт неподдерживаемого PDF: %q, %v", output, err)
				}
				if files, err := os.ReadDir(temp); err != nil || len(files) != 1 {
					t.Fatalf("создана временная выдача: %v %v", files, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			copy, err := os.ReadFile(output)
			if err != nil || !bytes.HasPrefix(copy, input.data) || len(copy) <= len(input.data) {
				t.Fatalf("исходный PDF заменён: %v", err)
			}
			annotations, err := api.Annotations(t.Context(), bytes.NewReader(copy), nil, nil)
			if err != nil || len(annotations[2][model.AnnSquare].Map) != 1 {
				t.Fatalf("область отсутствует на физической странице: %v %v", annotations, err)
			}
			for _, a := range annotations[2][model.AnnSquare].Map {
				r := a.Rectangle()
				if a.Content() != mark.Text || math.Abs(r.LL.X-137.5) > .01 || math.Abs(r.LL.Y-206.6) > .01 ||
					math.Abs(r.UR.X-210) > .01 || math.Abs(r.UR.Y-299) > .01 {
					t.Fatalf("смещена область или изменился комментарий: %s %q", a.RectString(), a.Content())
				}
			}
		})
	}
}
