package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"libreshelf/config"
	"libreshelf/instance"
	"libreshelf/internal/releaseupdate"
	"libreshelf/source"
)

func TestPortableUpdateLayoutRequiresPackagedCLIAndProfileSettings(t *testing.T) {
	root := t.TempDir()
	install, profile := filepath.Join(root, "package"), filepath.Join(root, "profile")
	writePortableActivationFixture(t, install, Version, "old executable")
	makeApp := func(data, settingsPath string) *App {
		t.Helper()
		if err := os.MkdirAll(data, 0700); err != nil {
			t.Fatal(err)
		}
		settings, err := config.Open(settingsPath)
		if err != nil {
			t.Fatal(err)
		}
		return &App{DataDir: data, Settings: settings, ctx: t.Context()}
	}
	app := makeApp(profile, filepath.Join(profile, "settings.json"))
	if err := app.CheckPortableUpdateLayout(install); err != nil {
		t.Fatalf("отдельный профиль переносимой установки: %v", err)
	}
	custom := makeApp(profile, filepath.Join(root, "external-settings.json"))
	if err := custom.CheckPortableUpdateLayout(install); err == nil {
		t.Fatal("предложена установка с настройками за пределами снимка")
	}
	managed := filepath.Join(root, "bin")
	if err := os.Mkdir(managed, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(managed, PortableUpdateExecutableName()), []byte("package manager executable"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := app.CheckPortableUpdateLayout(managed); err == nil {
		t.Fatal("предложена автоматическая замена без метки переносимого пакета")
	}
}

func TestPortableActivationPreservesClosedProfileAndPreviousVersion(t *testing.T) {
	profile, install := portableActivationFixture(t)
	for _, outcome := range []string{"wrong-version", "failed-verification", "cancelled", "late-custom-file", "success"} {
		t.Run(outcome, func(t *testing.T) {
			release := portableActivationRelease()
			previousBinary := readUpdateRecoveryTestFile(t, filepath.Join(install, "foliowake"))
			files := []string{"catalog.sqlite", "settings.json", "keys/device", "imports/book.zip", "instance.lock"}
			originals := make(map[string][]byte, len(files))
			for _, name := range files {
				originals[name] = readUpdateRecoveryTestFile(t, filepath.Join(profile, name))
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stage := func(ctx context.Context, _ releaseupdate.Result, stageDir string) (string, error) {
				if outcome == "cancelled" {
					cancel()
					return "", ctx.Err()
				}
				// Обе блокировки должны оставаться занятыми во время подготовки.
				if lock, err := instance.Acquire(profile); !errors.Is(err, instance.ErrInUse) {
					_ = lock.Close()
					t.Fatalf("профиль можно открыть во время подготовки: %v", err)
				}
				if lock, err := lockPortableInstall(filepath.Dir(install), filepath.Base(install)); !errors.Is(err, instance.ErrInUse) {
					_ = lock.Close()
					t.Fatalf("установка не закреплена: %v", err)
				}
				version := release.Version
				if outcome == "wrong-version" {
					version = Version
				}
				verifyExit := 0
				if outcome == "failed-verification" {
					verifyExit = 17
				}
				binary := fmt.Sprintf(`#!/bin/sh
set -eu
case "$1" in
version) printf 'Foliowake %%s\n' '%s' ;;
verify)
  test "$2" = --data
  test -s "$3/catalog.sqlite"
  test ! -e "$3/imports"
  test ! -e "$3/.libreshelf-portable.json"
  grep -q '"watch_interval_seconds": 0' "$3/settings.json"
  if grep -q '"maintain_inpx": true' "$3/settings.json"; then exit 18; fi
  printf '\nchanges only in temporary verification data\n' >> "$3/settings.json"
  exit %d ;;
*) exit 19 ;;
esac
`, version, verifyExit)
				candidate := filepath.Join(stageDir, "candidate")
				writePortableActivationFixture(t, candidate, version, binary)
				if outcome == "late-custom-file" {
					if err := os.WriteFile(filepath.Join(install, "fullchain.pem"), []byte("external TLS configuration"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return candidate, nil
			}

			result, err := activatePortableUpdate(ctx, install, profile, Version, release, stage)
			for name, data := range originals {
				if got := readUpdateRecoveryTestFile(t, filepath.Join(profile, name)); !bytes.Equal(got, data) {
					t.Fatalf("исходный профиль изменился: %s", name)
				}
			}
			if outcome != "success" {
				if err == nil || result != (PortableUpdateResult{}) || !bytes.Equal(readUpdateRecoveryTestFile(t, filepath.Join(install, "foliowake")), previousBinary) {
					t.Fatalf("неудачная подготовка сменила установку: %+v %v", result, err)
				}
				if outcome == "cancelled" && !errors.Is(err, context.Canceled) {
					t.Fatalf("потеряна ошибка отмены: %v", err)
				}
				if outcome == "late-custom-file" {
					path := filepath.Join(install, "fullchain.pem")
					if !strings.Contains(err.Error(), "fullchain.pem") || string(readUpdateRecoveryTestFile(t, path)) != "external TLS configuration" {
						t.Fatalf("новый файл изменился или пропал при переключении: %v", err)
					}
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				}
				entries, globErr := filepath.Glob(filepath.Join(filepath.Dir(install), ".foliowake-update-*"))
				if globErr != nil || len(entries) != 1 || !strings.HasPrefix(filepath.Base(entries[0]), ".foliowake-update-lock-") {
					t.Fatalf("после сбоя остались данные подготовки: %v %v", entries, globErr)
				}
				return
			}
			if err != nil || result.PreviousInstall == "" || result.RecoveryProfile == "" {
				t.Fatalf("обновление не опубликовано: %+v %v", result, err)
			}
			if !bytes.Contains(readUpdateRecoveryTestFile(t, filepath.Join(install, "foliowake")), []byte(release.Version)) ||
				!bytes.Equal(readUpdateRecoveryTestFile(t, filepath.Join(result.PreviousInstall, "foliowake")), previousBinary) {
				t.Fatal("неверные версии по текущему и резервному путям")
			}
			for _, name := range files[1 : len(files)-1] {
				if got := readUpdateRecoveryTestFile(t, filepath.Join(result.RecoveryProfile, name)); !bytes.Equal(got, originals[name]) {
					t.Fatalf("снимок изменился при проверке выпуска: %s", name)
				}
			}
			dirs, err := os.ReadDir(filepath.Dir(result.RecoveryProfile))
			if err != nil || len(dirs) != 2 {
				t.Fatalf("сохранены лишние файлы подготовки: %v %v", dirs, err)
			}
		})
	}
}

func TestPortableActivationRejectsOccupiedAndOverlappingRootsBeforeStage(t *testing.T) {
	profile, install := portableActivationFixture(t)
	release := portableActivationRelease()
	neverStage := func(context.Context, releaseupdate.Result, string) (string, error) {
		t.Fatal("небезопасная установка дошла до загрузки")
		return "", nil
	}
	owner, err := instance.Acquire(profile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := activatePortableUpdate(t.Context(), install, profile, Version, release, neverStage); !errors.Is(err, instance.ErrInUse) {
		t.Fatalf("занятый профиль принят: %v", err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	admin, err := lockPortableInstall(filepath.Dir(install), filepath.Base(install))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := activatePortableUpdate(t.Context(), install, profile, Version, release, neverStage); !errors.Is(err, instance.ErrInUse) {
		t.Fatalf("занятая установка принята: %v", err)
	}
	for _, profile := range []string{install, filepath.Dir(install)} {
		if _, err := activatePortableUpdate(t.Context(), install, profile, Version, release, neverStage); err == nil || !strings.Contains(err.Error(), "совпадать с установкой или содержать её") {
			t.Fatalf("пересекающиеся каталоги приняты: %v", err)
		}
	}
}

func TestPortableActivationRejectsOverlappingOrRelativeSources(t *testing.T) {
	profile, install := portableActivationFixture(t)
	parent := filepath.Dir(install)
	books := filepath.Join(install, "docs", "books")
	if err := os.MkdirAll(books, 0700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	index := filepath.Join(books, "collection.inpx")
	if err := os.WriteFile(index, []byte("synthetic index"), 0600); err != nil {
		t.Fatal(err)
	}
	archiveAlias := filepath.Join(outside, "archive-alias")
	insideAlias := filepath.Join(install, "docs", "external-books")
	indexAlias := filepath.Join(outside, "index-alias.inpx")
	ancestorAlias := filepath.Join(outside, "parent-alias")
	for alias, target := range map[string]string{archiveAlias: books, insideAlias: outside, indexAlias: index, ancestorAlias: parent} {
		if err := os.Symlink(target, alias); err != nil {
			t.Fatal(err)
		}
	}
	settings, err := config.Open(filepath.Join(profile, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	const inside = "использует каталог установки"
	const overlap = "охватывает каталог установки"
	for _, tc := range []struct {
		name      string
		kind      string
		path      string
		archive   string
		failure   string
		recursive bool
		disabled  bool
	}{
		{name: "files-inside", kind: "files", path: books, failure: inside},
		{name: "files-inside-link", kind: "files", path: insideAlias, failure: inside},
		{name: "files-nonrecursive-parent", kind: "files", path: parent},
		{name: "files-recursive-parent", kind: "files", path: parent, recursive: true, failure: overlap},
		{name: "files-recursive-parent-link", kind: "files", path: ancestorAlias, recursive: true, failure: overlap},
		{name: "files-relative", kind: "files", path: "books", failure: "относительный путь"},
		{name: "inpx-index-link", kind: "inpx", path: indexAlias, failure: inside},
		{name: "inpx-archives-link", kind: "inpx", path: filepath.Join(outside, "external.inpx"), archive: archiveAlias, failure: inside},
		{name: "inpx-offline-archives-link", kind: "inpx", path: filepath.Join(outside, "external.inpx"), archive: filepath.Join(archiveAlias, "unmounted"), failure: inside},
		{name: "inpx-archive-parent", kind: "inpx", path: filepath.Join(outside, "external.inpx"), archive: ancestorAlias, failure: overlap},
		{name: "inpx-implicit-archive-parent", kind: "inpx", path: filepath.Join(parent, "external.inpx"), failure: overlap},
		{name: "inpx-explicit-external-root", kind: "inpx", path: filepath.Join(parent, "external.inpx"), archive: outside},
		{name: "inpx-relative-path", kind: "inpx", path: "collection.inpx", failure: "относительный путь"},
		{name: "inpx-relative-root", kind: "inpx", path: filepath.Join(outside, "external.inpx"), archive: "archives", failure: "относительный каталог архивов"},
		{name: "disabled", kind: "files", path: books, disabled: true},
		{name: "disabled-relative", kind: "files", path: "books", disabled: true},
		{name: "offline-sibling", kind: "files", path: install + "-copy", recursive: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := settings.Update(func(c *config.Config) error {
				c.Sources = []source.Definition{{ID: "sample", Kind: tc.kind, Enabled: !tc.disabled, Path: tc.path, ArchiveRoot: tc.archive, Recursive: tc.recursive}}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			stageReached := errors.New("начало подготовки")
			_, err := activatePortableUpdate(t.Context(), install, profile, Version, portableActivationRelease(), func(context.Context, releaseupdate.Result, string) (string, error) {
				return "", stageReached
			})
			if tc.failure == "" {
				if !errors.Is(err, stageReached) {
					t.Fatalf("внешний источник заблокирован: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "sample") || !strings.Contains(err.Error(), tc.failure) {
				t.Fatalf("путь источника принят перед скачиванием: %v", err)
			}
		})
	}
}

func TestPortableActivationRejectsCustomInstallEntries(t *testing.T) {
	for _, name := range []string{"fullchain.pem", "start-server.sh", "local-settings", "docs", ""} {
		label := name
		if label == "" {
			label = "stock-package"
		}
		t.Run(label, func(t *testing.T) {
			profile, install := portableActivationFixture(t)
			if err := os.WriteFile(filepath.Join(install, ".DS_Store"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(install, name)
			var setupErr error
			switch name {
			case "":
				setupErr = os.Mkdir(filepath.Join(install, "docs"), 0700)
			case "local-settings":
				setupErr = os.Mkdir(path, 0700)
			case "docs":
				setupErr = os.Symlink(t.TempDir(), path)
			default:
				setupErr = os.WriteFile(path, []byte("custom configuration"), 0600)
			}
			if setupErr != nil {
				t.Fatal(setupErr)
			}
			stageReached := errors.New("начало подготовки")
			_, err := activatePortableUpdate(t.Context(), install, profile, Version, portableActivationRelease(), func(context.Context, releaseupdate.Result, string) (string, error) {
				return "", stageReached
			})
			if name == "" {
				if !errors.Is(err, stageReached) {
					t.Fatalf("штатный пакет заблокирован: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "нестандартный файл или папка") || !strings.Contains(err.Error(), name) {
				t.Fatalf("пакет с отдельными данными принят: %v", err)
			}
			if _, err := os.Lstat(path); err != nil {
				t.Fatalf("путь изменён до скачивания: %v", err)
			}
		})
	}
}

func TestPortableActivationRollsBackIfSyncFailsAfterSwap(t *testing.T) {
	_, current := portableActivationFixture(t)
	previous := filepath.Join(filepath.Dir(current), "prepared")
	writePortableActivationFixture(t, previous, "2.0.0", "candidate")
	old := readUpdateRecoveryTestFile(t, filepath.Join(current, "foliowake"))
	failure := errors.New("диск не подтвердил переключение")
	calls := 0
	swapped, attempted, err := exchangePortableInstall(t.Context(), previous, current, func() error {
		calls++
		if calls == 1 {
			if got := readUpdateRecoveryTestFile(t, filepath.Join(current, "foliowake")); string(got) != "candidate" {
				t.Fatal("обмен не состоялся до синхронизации")
			}
			return failure
		}
		return nil
	})
	if swapped || !attempted || !errors.Is(err, failure) || calls != 2 ||
		!bytes.Equal(readUpdateRecoveryTestFile(t, filepath.Join(current, "foliowake")), old) {
		t.Fatalf("не восстановлена предыдущая версия: %t %t %v, %d", swapped, attempted, err, calls)
	}
}

func portableActivationFixture(t *testing.T) (profile, install string) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("требуется обмен каталогами и исполняемый shell-скрипт")
	}
	profile = updateRecoveryFixture(t)
	install = filepath.Join(t.TempDir(), "installed")
	writePortableActivationFixture(t, install, Version, "original binary")
	settings, err := config.Open(filepath.Join(profile, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Update(func(c *config.Config) error {
		c.Indexing.WatchIntervalSeconds = 60
		c.Sources = []source.Definition{{ID: "fixture", Kind: "files", Path: profile, Enabled: true, MaintainINPX: true}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(profile, "imports"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "imports", "book.zip"), []byte("исходные байты книги"), 0600); err != nil {
		t.Fatal(err)
	}
	return profile, install
}

func TestPortableUpdatePublishesBesideInstall(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("требуется публикация без перезаписи")
	}
	parent := t.TempDir()
	current, target := filepath.Join(parent, "existing"), filepath.Join(parent, "updated")
	staged := filepath.Join(parent, ".prepared")
	recovery := filepath.Join(parent, "recovery-profile")
	for dir, contents := range map[string]string{current: "previous", target: "unrelated", staged: "candidate", recovery: "snapshot"} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "marker"), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if result, err := publishPortableUpdateBesideInstall(t.Context(), staged, target, current, recovery); err == nil || result != (PortableUpdateResult{}) {
		t.Fatalf("существующий каталог принят: %+v %v", result, err)
	}
	if got := string(readUpdateRecoveryTestFile(t, filepath.Join(target, "marker"))); got != "unrelated" {
		t.Fatalf("существующий каталог перезаписан: %q", got)
	}
	target = filepath.Join(parent, "new")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := publishPortableUpdateBesideInstall(cancelled, staged, target, current, recovery); !errors.Is(err, context.Canceled) {
		t.Fatalf("отменённое обновление принято: %v", err)
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("отменённое обновление опубликовано: %v", err)
	}
	result, err := publishPortableUpdateBesideInstall(t.Context(), staged, target, current, recovery)
	if expected := (PortableUpdateResult{Install: target, PreviousInstall: current, RecoveryProfile: recovery}); err != nil || result != expected {
		t.Fatalf("неверные пути публикации: %+v %v", result, err)
	}
	for dir, contents := range map[string]string{result.Install: "candidate", result.PreviousInstall: "previous", result.RecoveryProfile: "snapshot"} {
		if got := string(readUpdateRecoveryTestFile(t, filepath.Join(dir, "marker"))); got != contents {
			t.Fatalf("изменились данные %s: %q", dir, got)
		}
	}
	conflict := filepath.Join(parent, "race")
	start := make(chan struct{})
	finished := make(chan error, 2)
	for _, dir := range []string{"first candidate", "second candidate"} {
		staged := filepath.Join(parent, dir)
		if err := os.Mkdir(staged, 0700); err != nil {
			t.Fatal(err)
		}
		go func() {
			<-start
			_, err := publishPortableUpdateBesideInstall(t.Context(), staged, conflict, current, recovery)
			finished <- err
		}()
	}
	close(start)
	first, second := <-finished, <-finished
	if (first == nil) == (second == nil) {
		t.Fatalf("гонка публикаций должна иметь одного победителя: %v, %v", first, second)
	}
}

func writePortableActivationFixture(t *testing.T, directory, version, binary string) {
	t.Helper()
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, PortableUpdateExecutableName()), []byte(binary), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "BUILD-INFO.txt"), []byte("Foliowake "+version+" · "+runtime.GOOS+"-"+runtime.GOARCH+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

func portableActivationRelease() releaseupdate.Result {
	return releaseupdate.Result{Version: "2.0.0", Newer: true, Package: &releaseupdate.Package{}}
}
