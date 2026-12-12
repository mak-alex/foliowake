package epub

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"testing"

	"libreshelf/format"
)

func TestImportEditionFingerprintBoundsArchive(t *testing.T) {
	const description = `<container><rootfiles><rootfile full-path="package.opf"/></rootfiles></container>`
	const opf = `<package xmlns="http://www.idpf.org/2007/opf" xmlns:dc="http://purl.org/dc/elements/1.1/" unique-identifier="edition"><metadata><dc:identifier id="edition">test-edition</dc:identifier><dc:creator>B</dc:creator><dc:creator>A</dc:creator></metadata><manifest/><spine/></package>`
	archive := func(style string, duplicate bool) []byte {
		t.Helper()
		var buffer bytes.Buffer
		writer := zip.NewWriter(&buffer)
		parts := [][2]string{{"META-INF/container.xml", description}, {"package.opf", opf}, {"styles/book.css", style}}
		if duplicate {
			parts = append(parts, [2]string{"styles/./book.css", "p { color: red; }"})
		}
		for _, part := range parts {
			entry, err := writer.Create(part[0])
			if err != nil {
				t.Fatal(err)
			}
			if _, err := entry.Write([]byte(part[1])); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		return buffer.Bytes()
	}
	h := New(format.Options{})
	valid := archive("p { color: black; }", false)
	fingerprint, used, err := h.ImportEditionFingerprint(t.Context(), bytes.NewReader(valid), 4096)
	if err != nil || used <= 0 {
		t.Fatalf("корректный архив: %d, %v", used, err)
	}
	if _, _, err := h.ImportEditionFingerprint(t.Context(), bytes.NewReader(valid), used-1); !errors.Is(err, format.ErrLimit) {
		t.Fatalf("не сработал предел распаковки: %v", err)
	}
	modified := archive("p { color: blue; }", false)
	if changed, _, err := h.ImportEditionFingerprint(t.Context(), bytes.NewReader(modified), 4096); err != nil || changed == fingerprint {
		t.Fatalf("изменение стилей EPUB не изменило отпечаток: %v", err)
	}
	if _, _, err := h.ImportEditionFingerprint(t.Context(), bytes.NewReader(archive("p { color: black; }", true)), 4096); !errors.Is(err, format.ErrMalformed) {
		t.Fatalf("повторный путь ZIP принят: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := h.ImportEditionFingerprint(ctx, bytes.NewReader(valid), 4096); !errors.Is(err, context.Canceled) {
		t.Fatalf("отмена проигнорирована: %v", err)
	}
}
