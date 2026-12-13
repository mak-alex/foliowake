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

func TestOCRStopsRunningProcessOnCancellation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("тестовый Tesseract запускается через локальный shell")
	}
	tools := t.TempDir()
	marker := filepath.Join(tools, "started")
	t.Setenv("FOLIO_TEST_TESSERACT_STARTED", marker)
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	const recognizer = `#!/bin/sh
: > "$FOLIO_TEST_TESSERACT_STARTED"
exec /bin/sleep 30
`
	if err := os.WriteFile(filepath.Join(tools, "tesseract"), []byte(recognizer), 0700); err != nil {
		t.Fatal(err)
	}
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewGray(image.Rect(0, 0, 64, 64))); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := pdf.RecognizePage(ctx, "ru", raster.Bytes())
		done <- err
	}()
	startup := time.NewTimer(10 * time.Second)
	defer startup.Stop()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			t.Fatalf("процесс распознавания завершился до отмены: %v", err)
		case <-startup.C:
			t.Fatal("процесс распознавания не успел запуститься")
		case <-poll.C:
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("распознавание не вернуло отмену: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("процесс распознавания продолжил работу после отмены")
	}
}
