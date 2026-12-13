package pdf_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"libreshelf/format"
	"libreshelf/format/pdf"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestOCRRejectsOversizeRaster(t *testing.T) {
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewGray(image.Rect(0, 0, 4097, 1))); err != nil {
		t.Fatal(err)
	}
	if _, err := pdf.RecognizePage(t.Context(), "ru", raster.Bytes()); !errors.Is(err, format.ErrLimit) {
		t.Fatalf("неверный результат для слишком широкого растра: %v", err)
	}
}

func TestOCRHonorsRequestDeadline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("тестовый Tesseract запускается через локальный shell")
	}
	tools := t.TempDir()
	marker := filepath.Join(tools, "started")
	t.Setenv("FOLIO_TEST_TESSERACT_STARTED", marker)
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	const recognizer = `#!/bin/sh
touch "$FOLIO_TEST_TESSERACT_STARTED"
exec /bin/sleep 30
`
	if err := os.WriteFile(filepath.Join(tools, "tesseract"), []byte(recognizer), 0700); err != nil {
		t.Fatal(err)
	}
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewGray(image.Rect(0, 0, 64, 64))); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	started := time.Now()
	_, err := pdf.RecognizePage(ctx, "ru", raster.Bytes())
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 4*time.Second {
		t.Fatalf("распознавание не остановилось по сроку запроса: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("процесс распознавания не успел запуститься: %v", err)
	}
}
