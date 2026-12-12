package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"libreshelf/instance"
	"libreshelf/internal/releaseupdate"
)

func TestWindowsPortableInstallPreservesProfileAndPreviousRelease(t *testing.T) {
	profile := updateRecoveryFixture(t)
	app, err := New(t.Context(), Options{DataDir: profile})
	if err != nil {
		t.Fatal(err)
	}
	imported, err := app.ImportBook(t.Context(), "Проверочная книга.txt", strings.NewReader("Текст для проверки отката."))
	if closeErr := app.Close(); err != nil || closeErr != nil {
		t.Fatal(errors.Join(err, closeErr))
	}
	database, err := sql.Open("sqlite", filepath.Join(profile, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	database.SetMaxOpenConns(1)
	if _, err := database.Exec(`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;
		CREATE TABLE portable_update_test(note TEXT); INSERT INTO portable_update_test VALUES ('retained note')`); err != nil {
		t.Fatal(err)
	}
	original := make(map[string][]byte)
	for _, name := range []string{"catalog.sqlite", "catalog.sqlite-wal", "catalog.sqlite-shm", "settings.json", "keys/device"} {
		original[name] = readUpdateRecoveryTestFile(t, filepath.Join(profile, name))
	}
	if bytes.Contains(original["catalog.sqlite"], []byte("retained note")) || !bytes.Contains(original["catalog.sqlite-wal"], []byte("retained note")) {
		t.Fatal("тестовая заметка должна оставаться в WAL")
	}

	parent, err := realUpdateDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(parent, "existing")
	writePortableActivationFixture(t, current, Version, "previous binary")
	release := portableActivationRelease()
	stem := "foliowake-" + release.Version + "-windows-" + runtime.GOARCH
	next := filepath.Join(parent, stem)
	nativeCLI := buildPortableProbe(t)
	stage := func(_ context.Context, _ releaseupdate.Result, stageDir string) (string, error) {
		candidate := filepath.Join(stageDir, stem)
		if err := os.Mkdir(candidate, 0700); err != nil {
			return "", err
		}
		return candidate, os.WriteFile(filepath.Join(candidate, PortableUpdateExecutableName()), nativeCLI, 0600)
	}
	owner, err := instance.Acquire(profile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := activatePortableUpdate(t.Context(), current, profile, Version, release, stage); !errors.Is(err, instance.ErrInUse) {
		t.Fatalf("принят занятый профиль: %v", err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FOLIOWAKE_TEST_WINDOWS_PORTABLE_PROBE_FAIL", "1")
	if _, err := activatePortableUpdate(t.Context(), current, profile, Version, release, stage); err == nil {
		t.Fatal("опубликован выпуск после ошибки проверки")
	}
	if _, err := os.Lstat(next); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("папка нового выпуска появилась после ошибки: %v", err)
	}
	t.Setenv("FOLIOWAKE_TEST_WINDOWS_PORTABLE_PROBE_FAIL", "")
	result, err := activatePortableUpdate(t.Context(), current, profile, Version, release, stage)
	if err != nil || result.Install != next || result.PreviousInstall != current || result.RecoveryProfile == "" {
		t.Fatalf("неверный результат установки: %+v %v", result, err)
	}
	if got := string(readUpdateRecoveryTestFile(t, filepath.Join(current, PortableUpdateExecutableName()))); got != "previous binary" {
		t.Fatalf("прежний файл изменился: %q", got)
	}
	for name, contents := range original {
		if got := readUpdateRecoveryTestFile(t, filepath.Join(profile, name)); !bytes.Equal(got, contents) {
			t.Fatalf("исходный профиль изменился: %s", name)
		}
	}
	snapshot, err := sql.Open("sqlite", filepath.Join(result.RecoveryProfile, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	var note string
	if err := snapshot.QueryRow("SELECT note FROM portable_update_test").Scan(&note); err != nil || note != "retained note" {
		t.Fatalf("снимок потерял запись WAL: %q (%v)", note, err)
	}
	if err := errors.Join(database.Close(), snapshot.Close()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(profile, profile+"-after-update"); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(profile, os.DirFS(result.RecoveryProfile)); err != nil {
		t.Fatal(err)
	}
	restored, err := New(t.Context(), Options{DataDir: profile})
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if _, err := restored.OpenBook(t.Context(), imported.ID); err != nil {
		t.Fatalf("книга не открывается после возврата снимка на исходный путь: %v", err)
	}
}
