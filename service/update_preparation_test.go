package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"libreshelf/instance"
)

func TestDesktopPortableInstallRequiresReleaseLayout(t *testing.T) {
	parent, err := realUpdateDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	install := filepath.Join(parent, "installation")
	writePortableActivationFixture(t, install, Version, "CLI fixture")
	executable := filepath.Join(install, "foliowake-desktop")
	switch runtime.GOOS {
	case "darwin":
		executable = filepath.Join(install, "Foliowake.app", "Contents", "MacOS", "Foliowake")
	case "windows":
		executable = filepath.Join(install, "Foliowake.exe")
	case "linux":
	default:
		t.Skip("проверяются переносимые настольные пакеты")
	}
	if err := os.MkdirAll(filepath.Dir(executable), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executable, []byte("GUI fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	if got, err := DesktopPortableInstall(executable); err != nil || got != install {
		t.Fatalf("папка переносимого пакета: %q (%v)", got, err)
	}
	if err := os.Remove(filepath.Join(install, "BUILD-INFO.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := DesktopPortableInstall(executable); err == nil {
		t.Fatal("установка без метаданных переносимого пакета принята")
	}
}

func TestPreparePortableUpdatePublishesOnlyCompletedPackage(t *testing.T) {
	profile := updateRecoveryFixture(t)
	parent, err := realUpdateDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	install := filepath.Join(parent, "running")
	writePortableActivationFixture(t, install, Version, "running release")
	owner, err := instance.Acquire(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()

	var workspace string
	stage := func(ctx context.Context, directory string) (string, error) {
		workspace = directory
		published := filepath.Join(directory, "foliowake-staged-fixture")
		path := filepath.Join(published, "verified")
		if err := os.MkdirAll(path, 0700); err != nil {
			return "", err
		}
		return path, os.WriteFile(filepath.Join(published, "verified.zip"), []byte("archive fixture"), 0600)
	}
	lock, err := lockPortableInstall(parent, filepath.Base(install))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := preparePortableUpdate(t.Context(), install, profile, stage); !errors.Is(err, instance.ErrInUse) || workspace != "" {
		t.Fatalf("началась подготовка при занятой установке: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := preparePortableUpdate(ctx, install, profile, func(ctx context.Context, directory string) (string, error) {
		path, err := stage(ctx, directory)
		cancel()
		return path, err
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("отмена подготовки: %v", err)
	}
	if _, err := os.Lstat(workspace); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("осталась временная папка после отмены: %v", err)
	}
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 2 {
		t.Fatalf("после отмены появились выходные файлы: %v (%v)", entries, err)
	}

	ready, err := preparePortableUpdate(t.Context(), install, profile, stage)
	if err != nil || filepath.Dir(filepath.Dir(ready)) != parent ||
		!strings.HasPrefix(filepath.Base(filepath.Dir(ready)), "foliowake-prepared-") {
		t.Fatalf("выпуск не опубликован рядом с установкой: %q (%v)", ready, err)
	}
	if _, err := os.Stat(ready); err != nil {
		t.Fatal(err)
	}
	if contents := readUpdateRecoveryTestFile(t, filepath.Join(filepath.Dir(ready), "verified.zip")); string(contents) != "archive fixture" {
		t.Fatalf("готовый архив потерян: %q", contents)
	}
	if contents := readUpdateRecoveryTestFile(t, filepath.Join(install, PortableUpdateExecutableName())); string(contents) != "running release" {
		t.Fatalf("установка изменилась: %q", contents)
	}
}
