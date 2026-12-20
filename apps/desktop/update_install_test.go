package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"libreshelf/instance"
	"libreshelf/service"
)

func TestDesktopInstallRequiresParentExit(t *testing.T) {
	plan := desktopInstallRequest{Profile: t.TempDir(), Version: "1.2.3"}
	for _, closeParent := range []bool{false, true} {
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := json.NewEncoder(writer).Encode(plan); err != nil {
			t.Fatal(err)
		}
		if closeParent {
			writer.Close()
		}
		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
		got, exited, err := readDesktopInstallRequest(ctx, reader)
		cancel()
		reader.Close()
		writer.Close()
		if got != plan || exited != closeParent || (err == nil) != closeParent {
			t.Fatalf("неверный handoff: %+v, выход %v, ошибка %v", got, exited, err)
		}
	}
}

func TestDesktopInstallWaitsForProfile(t *testing.T) {
	dir := t.TempDir()
	lock, err := instance.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Millisecond)
	if err := waitForDesktopProfile(ctx, dir); !errors.Is(err, errDesktopProfileBusy) || !strings.Contains(err.Error(), "профиль остался занят") {
		t.Fatalf("занятый профиль принят: %v", err)
	}
	cancel()
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if err := waitForDesktopProfile(t.Context(), dir); err != nil {
		t.Fatalf("профиль не принят после завершения Foliowake: %v", err)
	}
}

func TestDesktopInstallHandoffAcrossProcesses(t *testing.T) {
	const child = "FOLIOWAKE_TEST_INSTALL_HANDOFF_CHILD"
	if os.Getenv(child) == "1" {
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		plan, closed, err := readDesktopInstallRequest(ctx, os.Stdin)
		if err != nil || !closed {
			t.Fatalf("дочерний процесс не получил подтверждение выхода: %v", err)
		}
		if err := os.WriteFile(filepath.Join(plan.Profile, "pipe-closed"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := waitForDesktopProfile(ctx, plan.Profile); err != nil {
			t.Fatal(err)
		}
		ready := filepath.Join(plan.Profile, "worker-ready")
		if err := os.WriteFile(ready+".tmp", []byte(plan.Version), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(ready+".tmp", ready); err != nil {
			t.Fatal(err)
		}
		return
	}
	profile, err := filepath.Abs(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lock, err := instance.Acquire(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run", "^TestDesktopInstallHandoffAcrossProcesses$")
	cmd.Env = append(os.Environ(), child+"=1")
	plan := desktopInstallRequest{Profile: profile, Version: "1.2.3"}
	lease, err := pipeDesktopInstallRequest(cmd, plan)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if _, err := os.Stat(filepath.Join(profile, "pipe-closed")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("дочерний процесс начал установку до выхода: %v", err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	waitForFile := func(name string) []byte {
		t.Helper()
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			body, err := os.ReadFile(filepath.Join(profile, name))
			if err == nil {
				return body
			}
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			select {
			case <-ctx.Done():
				t.Fatalf("дочерний процесс не создал %s", name)
			case <-ticker.C:
			}
		}
	}
	waitForFile("pipe-closed")
	if _, err := os.Stat(filepath.Join(profile, "worker-ready")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("дочерний процесс начал установку до освобождения профиля: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if got := string(waitForFile("worker-ready")); got != plan.Version {
		t.Fatalf("подтверждённая версия потеряна: %s", got)
	}
}

func TestDesktopInstallRecordsFailureAndRestartsPreviousRelease(t *testing.T) {
	for _, failedLaunch := range []bool{false, true} {
		profile := t.TempDir()
		previous := t.TempDir()
		currentExe := portableDesktopExecutable(previous)
		if err := os.MkdirAll(filepath.Dir(currentExe), 0700); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{currentExe, filepath.Join(previous, service.PortableUpdateExecutableName())} {
			if err := os.WriteFile(path, []byte("portable binary"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		info := "Foliowake " + service.Version + " · " + runtime.GOOS + "-" + runtime.GOARCH + "\n"
		if err := os.WriteFile(filepath.Join(previous, "BUILD-INFO.txt"), []byte(info), 0600); err != nil {
			t.Fatal(err)
		}
		newDir, recovery := t.TempDir(), t.TempDir()
		plan := desktopInstallRequest{Profile: profile, Prepared: t.TempDir(), Version: "1.2.3", MobileListen: "127.0.0.1:7410", APK: filepath.Join(profile, "app.apk")}
		problem := errors.New("проверка не прошла")
		activate := func(_ context.Context, install, profile, version, prepared string) (service.PortableUpdateResult, error) {
			if install != previous || profile != plan.Profile || version != plan.Version || prepared != plan.Prepared {
				t.Fatalf("потеря параметров установки: %s, %s, %s, %s", install, profile, version, prepared)
			}
			if !failedLaunch {
				return service.PortableUpdateResult{}, problem
			}
			return service.PortableUpdateResult{Install: newDir, PreviousInstall: previous, RecoveryProfile: recovery}, nil
		}
		var selected []string
		err := completeDesktopInstall(t.Context(), previous, plan, activate, func(dir string, args desktopInstallRequest, expected string) (bool, error) {
			if args != plan {
				t.Fatalf("параметры запуска потеряны: %+v", args)
			}
			selected = append(selected, dir)
			if dir != previous {
				return false, problem
			}
			if report := readDesktopInstallReport(profile); report.Error == "" || report.Previous != previous {
				t.Fatalf("при запуске прежней версии отчёт отсутствует: %+v", report)
			}
			return true, nil
		})
		expected := []string{previous}
		expectedCode := "installation"
		if failedLaunch {
			expected = []string{newDir, previous}
			expectedCode = "launch"
		}
		if !errors.Is(err, problem) || !slices.Equal(selected, expected) {
			t.Fatalf("выбор версии: %v (%v)", selected, err)
		}
		if report := readDesktopInstallReport(profile); report.Version != plan.Version || report.Prepared != plan.Prepared || report.ErrorCode != expectedCode ||
			(failedLaunch && (report.Install != newDir || report.Recovery != recovery)) {
			t.Fatalf("неполный отчёт: %+v", report)
		}
	}
}

func TestDesktopInstallSuccessfulPublishLaunchesNewRelease(t *testing.T) {
	plan := desktopInstallRequest{Profile: t.TempDir(), Prepared: t.TempDir(), Version: "1.2.3"}
	previous, next := t.TempDir(), t.TempDir()
	result := service.PortableUpdateResult{Install: next, PreviousInstall: previous, RecoveryProfile: t.TempDir()}
	err := completeDesktopInstall(t.Context(), previous, plan, func(context.Context, string, string, string, string) (service.PortableUpdateResult, error) {
		return result, nil
	}, func(path string, args desktopInstallRequest, expected string) (bool, error) {
		if path != next || args != plan || expected != plan.Version {
			t.Fatalf("запущена неверная сборка: %s, %+v", path, args)
		}
		report := readDesktopInstallReport(plan.Profile)
		if !report.Pending || report.Install != next || report.Recovery != result.RecoveryProfile || report.Previous != previous {
			t.Fatalf("перед запуском нет путей восстановления: %+v", report)
		}
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if report := readDesktopInstallReport(plan.Profile); report.Pending || report.Install != next || report.Recovery != result.RecoveryProfile || report.Previous != previous || report.Error != "" || report.ErrorCode != "" {
		t.Fatalf("неполный отчёт после подтверждения: %+v", report)
	}
}

func TestDesktopInstallDoesNotOpenPreviousProfileAfterUnconfirmedStartup(t *testing.T) {
	profile := t.TempDir()
	plan := desktopInstallRequest{Profile: profile, Version: "1.2.3"}
	result := service.PortableUpdateResult{Install: t.TempDir(), PreviousInstall: t.TempDir(), RecoveryProfile: t.TempDir()}
	crash := errors.New("ошибка инициализации окна")
	err := completeDesktopInstall(t.Context(), result.PreviousInstall, plan, func(context.Context, string, string, string, string) (service.PortableUpdateResult, error) {
		return result, nil
	}, func(path string, _ desktopInstallRequest, _ string) (bool, error) {
		if path != result.Install {
			t.Fatal("предыдущая сборка открывает потенциально обновлённый профиль")
		}
		return true, crash
	})
	report := readDesktopInstallReport(profile)
	if !errors.Is(err, crash) || !strings.Contains(report.Error, crash.Error()) || report.Recovery != result.RecoveryProfile || report.ErrorCode != "launch" {
		t.Fatalf("неверный результат сбоя запуска: %+v (%v)", report, err)
	}
}

func TestDesktopLaunchRequiresMatchingWindowAcknowledgment(t *testing.T) {
	profile := t.TempDir()
	root, err := os.OpenRoot(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	ticket := strings.Repeat("A", 26)
	name := desktopLaunchMarker(ticket)
	if err := root.WriteFile(name, []byte("wrong"), 0600); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 160*time.Millisecond)
	if err := waitDesktopLaunch(ctx, root, name, service.Version, exited); err == nil {
		t.Fatal("чужой ответ принят")
	}
	cancel()
	if err := acknowledgeDesktopLaunch(profile, ticket); err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := waitDesktopLaunch(ctx, root, name, service.Version, exited); err != nil {
		t.Fatalf("исходный процесс не получил готовность: %v", err)
	}
}

func TestDesktopLaunchDetectsProcessExitAndWaitsForWindow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("фикстура запуска использует shell")
	}
	profile, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	installation := t.TempDir()
	executable := portableDesktopExecutable(installation)
	if err := os.MkdirAll(filepath.Dir(executable), 0700); err != nil {
		t.Fatal(err)
	}
	plan := desktopInstallRequest{Profile: profile, WorkingDir: profile, MobileListen: "127.0.0.1:7420"}
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nexit 5\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if started, err := launchDesktopRelease(installation, plan, service.Version); !started || err == nil ||
		!strings.Contains(err.Error(), "до появления рабочего окна") {
		t.Fatalf("выход дочерней программы принят за запуск: %v (%v)", started, err)
	}
	script := `#!/bin/sh
set -eu
test "$1" = "--data-dir"
test "$PWD" = "$2"
test "$3" = "--mobile-listen"
test "$4" = "127.0.0.1:7420"
test "$5" = "--foliowake-install-ready"
printf '%s' '` + service.Version + `' > "$2/.desktop-update-ready-$6"
sleep 1
`
	if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if started, err := launchDesktopRelease(installation, plan, service.Version); !started || err != nil {
		t.Fatalf("не получено подтверждение из дочернего процесса: %v (%v)", started, err)
	}
}

func TestDesktopInstallReportWithoutErrorCodeRemainsReadable(t *testing.T) {
	profile := t.TempDir()
	if err := os.WriteFile(filepath.Join(profile, desktopInstallReportFile), []byte(`{"version":"1.2.3","error":"старый отчёт"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if report := readDesktopInstallReport(profile); report.Version != "1.2.3" || report.ErrorCode != "" || report.Error != "старый отчёт" {
		t.Fatalf("старый отчёт не прочитан: %+v", report)
	}
}
