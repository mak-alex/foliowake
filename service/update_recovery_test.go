package service

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"libreshelf/catalog"
	"libreshelf/instance"
)

func TestUpdateRecoverySnapshotIncludesWALWithoutChangingProfile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("в Windows снимок готовится вместе с установкой")
	}
	profile := updateRecoveryFixture(t)
	database := filepath.Join(profile, "catalog.sqlite")
	fixture, err := sql.Open("sqlite", database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fixture.Close() })
	fixture.SetMaxOpenConns(1)
	const novel = "заметка, записанная только в WAL"
	if _, err := fixture.Exec(`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;
		CREATE TABLE recovery_test(note TEXT); INSERT INTO recovery_test VALUES (?)`, novel); err != nil {
		t.Fatal(err)
	}
	before := map[string][]byte{}
	for _, name := range []string{"catalog.sqlite", "catalog.sqlite-wal", "catalog.sqlite-shm", "settings.json", "instance.lock", "keys/device"} {
		before[name] = readUpdateRecoveryTestFile(t, filepath.Join(profile, name))
	}
	if bytes.Contains(before["catalog.sqlite"], []byte(novel)) || !bytes.Contains(before["catalog.sqlite-wal"], []byte(novel)) {
		t.Fatal("фикстура не оставила запись исключительно в WAL")
	}
	output := filepath.Join(t.TempDir(), "recovery-profile")
	if err := PrepareUpdateRecovery(t.Context(), profile, output); err != nil {
		t.Fatal(err)
	}
	copyDB, err := sql.Open("sqlite", filepath.Join(output, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	var note string
	if err := copyDB.QueryRow("SELECT note FROM recovery_test").Scan(&note); err != nil || note != novel {
		t.Fatalf("снимок пропустил записанную заметку: %q (%v)", note, err)
	}
	for _, name := range []string{"settings.json", "keys/device"} {
		if !bytes.Equal(readUpdateRecoveryTestFile(t, filepath.Join(output, name)), before[name]) {
			t.Fatalf("данные снимка изменились: %s", name)
		}
	}
	if err := os.WriteFile(filepath.Join(output, "keys/device"), []byte("изменение снимка"), 0600); err != nil {
		t.Fatal(err)
	}
	for name, data := range before {
		if !bytes.Equal(readUpdateRecoveryTestFile(t, filepath.Join(profile, name)), data) {
			t.Fatalf("оригинал изменился: %s", name)
		}
	}
}

func TestUpdateRecoverySnapshotRejectsBusyAndCleansUpPartialCopy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("в Windows снимок готовится вместе с установкой")
	}
	profile := updateRecoveryFixture(t)
	parent := t.TempDir()
	output := filepath.Join(parent, "recovery-profile")
	owner, err := instance.Acquire(profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := PrepareUpdateRecovery(t.Context(), profile, output); !errors.Is(err, instance.ErrInUse) {
		t.Fatalf("снимок занятого профиля: %v", err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	settings := readUpdateRecoveryTestFile(t, filepath.Join(profile, "settings.json"))
	if err := os.Symlink(filepath.Join(profile, "settings.json"), filepath.Join(profile, "z-unsafe")); err != nil {
		t.Fatal(err)
	}
	if err := PrepareUpdateRecovery(t.Context(), profile, output); err == nil {
		t.Fatal("снимок с символической ссылкой опубликован")
	}
	if files, err := os.ReadDir(parent); err != nil || len(files) != 0 {
		t.Fatalf("частичный снимок остался на диске: %v (%v)", files, err)
	}
	if !bytes.Equal(readUpdateRecoveryTestFile(t, filepath.Join(profile, "settings.json")), settings) {
		t.Fatal("после сбоя изменились настройки профиля")
	}
	if _, err := UpdateRecoveryParent(profile, filepath.Join(profile, "keys")); err == nil {
		t.Fatal("место подготовки внутри профиля принято")
	}
	if err := os.Remove(filepath.Join(profile, "instance.lock")); err != nil {
		t.Fatal(err)
	}
	if err := PrepareUpdateRecovery(t.Context(), profile, output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("снимок профиля без файла блокировки: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(profile, "instance.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("в исходном каталоге создан файл блокировки")
	}
	if err := os.Mkdir(output, 0700); err != nil {
		t.Fatal(err)
	}
	if err := PrepareUpdateRecovery(t.Context(), profile, output); !errors.Is(err, os.ErrExist) {
		t.Fatalf("каталог существующего снимка принят: %v", err)
	}
}

func updateRecoveryFixture(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("требуется атомарная публикация снимка")
	}
	profile := t.TempDir()
	db, err := catalog.Open(t.Context(), filepath.Join(profile, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	owner, err := instance.Acquire(profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(profile, "keys"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"settings.json": "{\n  \"reader\": {}\n}\n", "keys/device": "данные тестового устройства"} {
		if err := os.WriteFile(filepath.Join(profile, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return profile
}

func readUpdateRecoveryTestFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
