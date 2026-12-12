package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == desktopCrashMonitorArg {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestDesktopCrashMonitorPersistsOnlyLocalFrames(t *testing.T) {
	const privatePath = "/home/reader/private.epub"
	const privateMessage = "private message and " + privatePath
	if os.Getenv("FOLIOWAKE_TEST_FATAL_PANIC") == "1" {
		if err := startDesktopCrashMonitor(os.Args[len(os.Args)-1]); err != nil {
			t.Fatal(err)
		}
		panic(privateMessage)
	}
	profile := filepath.Join(t.TempDir(), "Профиль на флешке")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDesktopCrashMonitorPersistsOnlyLocalFrames$", "--", profile)
	child.Env = append(os.Environ(), "FOLIOWAKE_TEST_FATAL_PANIC=1")
	output, err := child.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || !strings.Contains(string(output), "panic: "+privateMessage) {
		t.Fatalf("ожидалось завершение из-за паники: %v, %s", err, output)
	}
	diagnostics := desktopCrash{dataDir: profile}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		history := diagnostics.History()
		if len(history.Events) != 0 {
			event := history.Events[0]
			if !history.Supported || history.Platform != "desktop" || len(history.Events) != 1 ||
				event.TimestampMS <= 0 || event.Reason != "go_fatal" ||
				event.Version != history.Version || len(event.Frames) == 0 ||
				!strings.HasSuffix(event.Frames[0], ".TestDesktopCrashMonitorPersistsOnlyLocalFrames") {
				t.Fatalf("неверный отчёт: %+v", history)
			}
			raw, err := os.ReadFile(filepath.Join(profile, desktopCrashFilename))
			if err != nil || len(raw) > desktopCrashFileLimit || strings.Contains(string(raw), privatePath) ||
				strings.Contains(string(raw), "private message") || strings.Contains(string(raw), ".go:") {
				t.Fatalf("в отчёте остались детали паники: %v, %s", err, raw)
			}
			if err := diagnostics.Clear(); err != nil || len(diagnostics.History().Events) != 0 {
				t.Fatalf("отчёт не удалён: %v", err)
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("локальный отчёт не записан")
		case <-ticker.C:
		}
	}
}
