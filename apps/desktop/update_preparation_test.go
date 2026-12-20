package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"libreshelf/service"
)

func TestDesktopUpdateCancellationAndReadyFolder(t *testing.T) {
	started := make(chan struct{}, 1)
	finish := make(chan struct{})
	folder := filepath.Join(t.TempDir(), "prepared")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	var revealed string
	u := &desktopUpdate{
		ctx:    t.Context(),
		reveal: func(path string) { revealed = path },
		prepare: func(ctx context.Context, version string, progress func(service.PortablePreparationProgress)) (string, error) {
			if version != "1.0.0" {
				return "", errors.New("запрошена неверная версия")
			}
			progress(service.PortablePreparationProgress{Phase: "downloading", Downloaded: 3, Total: 8})
			started <- struct{}{}
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-finish:
				return folder, nil
			}
		},
	}
	defer u.close()
	if _, err := u.Reveal(); err == nil {
		t.Fatal("файловый менеджер получил путь до проверки")
	}
	start := func() <-chan struct{} {
		t.Helper()
		if state, err := u.Prepare("1.0.0"); err != nil || state.Phase != "checking" {
			t.Fatalf("начало подготовки: %+v (%v)", state, err)
		}
		<-started
		if state := u.Status(); state.Phase != "downloading" || state.Downloaded != 3 || state.Total != 8 {
			t.Fatalf("неверный ход загрузки: %+v", state)
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		return u.done
	}
	done := start()
	if state, err := u.Prepare("2.0.0"); err != nil || state.Version != "1.0.0" {
		t.Fatalf("вторая попытка перехватила подготовку: %+v (%v)", state, err)
	}
	u.Cancel()
	<-done
	if state := u.Status(); state.Phase != "canceled" {
		t.Fatalf("результат отмены: %+v", state)
	}
	done = start()
	close(finish)
	<-done
	if state := u.Status(); state.Phase != "ready" {
		t.Fatalf("повтор не подготовил пакет: %+v", state)
	}
	if _, err := u.Reveal(); err != nil || revealed != folder {
		t.Fatalf("не открылась проверенная папка: %q (%v)", revealed, err)
	}
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	if state, err := u.Reveal(); err != nil || state.Phase != "error" || state.Error == "" || state.ErrorCode != "prepared_missing" {
		t.Fatalf("не распознана исчезнувшая папка: %+v (%v)", state, err)
	}
}

func TestDesktopUpdateInstallRequiresReadyConfirmation(t *testing.T) {
	profile, prepared := t.TempDir(), t.TempDir()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	starts, quits := 0, 0
	u := &desktopUpdate{
		ctx: t.Context(), profile: profile, path: prepared, quit: func() { quits++ },
		install: func(path, version string) (*os.File, error) {
			if path != prepared || version != "1.0.0" {
				t.Fatalf("передан чужой пакет: %s (%s)", path, version)
			}
			starts++
			return writer, nil
		},
	}
	if _, err := u.Install(); err == nil || starts != 0 || quits != 0 {
		t.Fatal("попытка установки без проверенного пакета")
	}
	u.state.Phase, u.state.Version = "ready", "1.0.0"
	for range 2 {
		if state, err := u.Install(); err != nil || state.Phase != "installing" || starts != 1 || quits != 1 {
			t.Fatalf("передача установки: %+v (%v), запусков %d, выходов %d", state, err, starts, quits)
		}
	}
	u.close()
	if _, err := writer.Write([]byte{}); err != nil {
		t.Fatalf("дескриптор преждевременно закрыт: %v", err)
	}
	if report := u.Outcome(); !report.Pending || report.Version != "1.0.0" || report.Prepared != "" {
		t.Fatalf("неверный отчёт до завершения: %+v", report)
	}
	if err := writeDesktopInstallReport(profile, desktopInstallReport{Version: "1.0.0", Prepared: prepared, ErrorCode: "profile_busy", Error: "профиль занят"}); err != nil {
		t.Fatal(err)
	}
	if state := u.Status(); state.Phase != "ready" || state.ErrorCode != "profile_busy" || state.Error != "профиль занят" {
		t.Fatalf("причина не восстановлена из отчёта: %+v", state)
	}
}

func TestDesktopPreparationRetainsFailedPhaseAndDiagnostic(t *testing.T) {
	for _, phase := range []string{"checking", "downloading", "verifying", "unpacking"} {
		t.Run(phase, func(t *testing.T) {
			problem := errors.New("ошибка проверки")
			u := &desktopUpdate{ctx: t.Context(), prepare: func(_ context.Context, _ string, progress func(service.PortablePreparationProgress)) (string, error) {
				progress(service.PortablePreparationProgress{Phase: phase})
				return "", problem
			}}
			if _, err := u.Prepare("1.0.0"); err != nil {
				t.Fatal(err)
			}
			u.close()
			if state := u.Status(); state.Phase != "error" || state.ErrorCode != phase || state.Error != problem.Error() {
				t.Fatalf("неверный результат подготовки: %+v", state)
			}
		})
	}
}
