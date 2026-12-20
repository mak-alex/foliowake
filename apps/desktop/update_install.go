package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"libreshelf/instance"
	"libreshelf/service"
)

const desktopInstallWorkerArg = "--foliowake-install-worker"
const desktopInstallReportFile = ".desktop-update-result.json"
const desktopInstallInputLimit = 256 << 10

var errDesktopProfileBusy = errors.New("профиль остался занят, закройте другие экземпляры Foliowake")

type desktopInstallRequest struct {
	Profile, Prepared, Version    string
	MobileListen, APK, WorkingDir string
}

type desktopInstallReport struct {
	Version   string `json:"version"`
	Pending   bool   `json:"pending,omitempty"`
	Error     string `json:"error,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
	Install   string `json:"install,omitempty"`
	Previous  string `json:"previous,omitempty"`
	Recovery  string `json:"recovery,omitempty"`
	Prepared  string `json:"prepared,omitempty"`
}

func startDesktopInstallWorker(executable, install string, plan desktopInstallRequest) (*os.File, error) {
	cmd := exec.Command(executable, desktopInstallWorkerArg)
	cmd.Dir = filepath.Dir(install)
	return pipeDesktopInstallRequest(cmd, plan)
}

func pipeDesktopInstallRequest(cmd *exec.Cmd, plan desktopInstallRequest) (*os.File, error) {
	data, err := json.Marshal(plan)
	if err != nil || len(data)+1 >= desktopInstallInputLimit {
		return nil, errors.New("неверные параметры установки")
	}
	data = append(data, '\n')
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	cmd.Stdin = reader
	if err := cmd.Start(); err != nil {
		writer.Close()
		return nil, err
	}
	go func() { _ = cmd.Wait() }()
	written := make(chan error, 1)
	go func() {
		_, err := writer.Write(data)
		written <- err
	}()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case err = <-written:
	case <-timer.C:
		err = errors.New("процесс обновления не принял запрос")
	}
	if err != nil {
		writer.Close()
		_ = cmd.Process.Kill()
		return nil, err
	}
	return writer, nil
}

func runDesktopInstallWorker(ctx context.Context, input io.ReadCloser, executable string) error {
	defer input.Close()
	wait, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	plan, closed, err := readDesktopInstallRequest(wait, input)
	if err != nil {
		if filepath.IsAbs(plan.Profile) {
			return errors.Join(err, writeDesktopInstallReport(plan.Profile, desktopInstallReport{Version: plan.Version, Prepared: plan.Prepared, Error: err.Error(), ErrorCode: "handoff"}))
		}
		return err
	}
	if !closed || !filepath.IsAbs(plan.Profile) || !filepath.IsAbs(plan.Prepared) {
		return errors.New("неверный запрос установки")
	}
	install, err := service.DesktopPortableInstall(executable)
	if err == nil {
		err = waitForDesktopProfile(wait, plan.Profile)
	}
	if err != nil {
		code := "installation"
		if errors.Is(err, errDesktopProfileBusy) {
			code = "profile_busy"
		}
		return errors.Join(err, writeDesktopInstallReport(plan.Profile, desktopInstallReport{Version: plan.Version, Prepared: plan.Prepared, Error: err.Error(), ErrorCode: code}))
	}
	operation, stop := context.WithTimeout(ctx, 20*time.Minute)
	defer stop()
	return completeDesktopInstall(operation, install, plan, service.ActivatePreparedPortableUpdate, launchDesktopRelease)
}

// Конец pipe открывает работу с профилем только после завершения прежнего процесса.
func readDesktopInstallRequest(ctx context.Context, input io.ReadCloser) (desktopInstallRequest, bool, error) {
	type decoded struct {
		plan desktopInstallRequest
		err  error
	}
	header := make(chan decoded, 1)
	finished := make(chan error, 1)
	go func() {
		var plan desktopInstallRequest
		limited := &io.LimitedReader{R: input, N: desktopInstallInputLimit}
		decoder := json.NewDecoder(limited)
		decoder.DisallowUnknownFields()
		err := decoder.Decode(&plan)
		header <- decoded{plan, err}
		if err != nil {
			return
		}
		var extra json.RawMessage
		err = decoder.Decode(&extra)
		if !errors.Is(err, io.EOF) || limited.N == 0 {
			finished <- errors.New("неверное завершение запроса установки")
			return
		}
		finished <- nil
	}()
	select {
	case <-ctx.Done():
		_ = input.Close()
		return desktopInstallRequest{}, false, ctx.Err()
	case result := <-header:
		if result.err != nil {
			return desktopInstallRequest{}, false, result.err
		}
		select {
		case <-ctx.Done():
			_ = input.Close()
			return result.plan, false, errors.New("Foliowake не успел закрыться для обновления")
		case err := <-finished:
			return result.plan, err == nil, err
		}
	}
}

func waitForDesktopProfile(ctx context.Context, profile string) error {
	root, err := os.OpenRoot(profile)
	if err != nil {
		return err
	}
	defer root.Close()
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return errDesktopProfileBusy
		}
		lock, err := instance.AcquireExisting(root)
		if !errors.Is(err, instance.ErrInUse) {
			if err != nil {
				return err
			}
			return lock.Close()
		}
		select {
		case <-ctx.Done():
			return errDesktopProfileBusy
		case <-ticker.C:
		}
	}
}

func completeDesktopInstall(ctx context.Context, install string, plan desktopInstallRequest, activate func(context.Context, string, string, string, string) (service.PortableUpdateResult, error), launch func(string, desktopInstallRequest, string) (bool, error)) error {
	result, installErr := activate(ctx, install, plan.Profile, plan.Version, plan.Prepared)
	report := desktopInstallReport{Version: plan.Version, Prepared: plan.Prepared, Install: result.Install, Previous: result.PreviousInstall, Recovery: result.RecoveryProfile}
	if report.Previous == "" {
		report.Previous = install
	}
	if installErr == nil {
		report.Pending = true
		checkpointErr := writeDesktopInstallReport(plan.Profile, report)
		report.Pending = false
		started, err := launch(result.Install, plan, plan.Version)
		if err == nil {
			if reportErr := writeDesktopInstallReport(plan.Profile, report); reportErr != nil {
				return errors.Join(checkpointErr, reportErr)
			}
			return nil
		}
		report.ErrorCode = "launch"
		installErr = errors.Join(fmt.Errorf("не удалось подтвердить запуск новой версии: %w", err), checkpointErr)
		if started {
			report.Error = installErr.Error()
			return errors.Join(installErr, writeDesktopInstallReport(plan.Profile, report))
		}
	}
	report.Error = installErr.Error()
	if report.ErrorCode == "" {
		report.ErrorCode = "installation"
	}
	// При неизвестном результате обмена запускается только подтверждённая предыдущая версия.
	if _, err := service.DesktopPortableInstall(portableDesktopExecutable(report.Previous)); err != nil {
		report.Previous = result.PreviousInstall
		return errors.Join(installErr, writeDesktopInstallReport(plan.Profile, report))
	}
	if err := writeDesktopInstallReport(plan.Profile, report); err != nil {
		installErr = errors.Join(installErr, err)
	}
	if _, err := launch(report.Previous, plan, service.Version); err != nil {
		installErr = errors.Join(installErr, fmt.Errorf("прежний выпуск не запустился: %w", err))
		report.Error = installErr.Error()
		report.ErrorCode = "previous_launch"
		installErr = errors.Join(installErr, writeDesktopInstallReport(plan.Profile, report))
	}
	return installErr
}

func portableDesktopExecutable(install string) string {
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(install, "Foliowake.app", "Contents", "MacOS", "Foliowake")
	case "windows":
		return filepath.Join(install, "Foliowake.exe")
	default:
		return filepath.Join(install, "foliowake-desktop")
	}
}

func launchDesktopRelease(install string, plan desktopInstallRequest, version string) (bool, error) {
	if !filepath.IsAbs(install) {
		return false, errors.New("каталог выпуска недоступен")
	}
	executable := portableDesktopExecutable(install)
	info, err := os.Lstat(executable)
	if err != nil || !info.Mode().IsRegular() {
		return false, errors.New("исполняемый файл выпуска недоступен")
	}
	root, err := os.OpenRoot(plan.Profile)
	if err != nil {
		return false, err
	}
	defer root.Close()
	ticket := rand.Text()
	name := desktopLaunchMarker(ticket)
	marker, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false, err
	}
	defer root.Remove(name)
	if err := marker.Close(); err != nil {
		return false, err
	}
	args := []string{"--data-dir", plan.Profile, "--mobile-listen", plan.MobileListen, "--foliowake-install-ready", ticket}
	if plan.APK != "" {
		args = append(args, "--apk", plan.APK)
	}
	command := exec.Command(executable, args...)
	command.Dir = filepath.Dir(install)
	if info, err := os.Stat(plan.WorkingDir); err == nil && info.IsDir() {
		command.Dir = plan.WorkingDir
	}
	if err := command.Start(); err != nil {
		return false, err
	}
	exited := make(chan error, 1)
	go func() { exited <- command.Wait() }()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	return true, waitDesktopLaunch(ctx, root, name, version, exited)
}

func desktopLaunchMarker(ticket string) string { return ".desktop-update-ready-" + ticket }

func validDesktopLaunchTicket(ticket string) bool {
	return len(ticket) >= 26 && len(ticket) <= 48 && strings.Trim(ticket, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == ""
}

func acknowledgeDesktopLaunch(profile, ticket string) error {
	if !validDesktopLaunchTicket(ticket) {
		return errors.New("неверный идентификатор запуска обновления")
	}
	root, err := os.OpenRoot(profile)
	if err != nil {
		return err
	}
	defer root.Close()
	file, err := root.OpenFile(desktopLaunchMarker(ticket), os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	_, err = io.WriteString(file, service.Version)
	return errors.Join(err, file.Close())
}

func waitDesktopLaunch(ctx context.Context, profile *os.Root, marker, version string, exited <-chan error) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-exited:
			return errors.Join(errors.New("процесс завершился до появления рабочего окна"), err)
		case <-ctx.Done():
			return errors.New("рабочее окно не подтвердило запуск")
		case <-ticker.C:
			file, err := profile.Open(marker)
			if err != nil {
				continue
			}
			value, err := io.ReadAll(io.LimitReader(file, 64))
			file.Close()
			if err == nil && string(value) == version {
				select {
				case err := <-exited:
					return errors.Join(errors.New("процесс завершился при открытии рабочего окна"), err)
				default:
					return nil
				}
			}
		}
	}
}

func writeDesktopInstallReport(profile string, result desktopInstallReport) error {
	root, err := os.OpenRoot(profile)
	if err != nil {
		return err
	}
	defer root.Close()
	name := ".desktop-update-" + rand.Text()
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(name)
	encodeErr := json.NewEncoder(file).Encode(result)
	if err := errors.Join(encodeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	return root.Rename(name, desktopInstallReportFile)
}

func readDesktopInstallReport(profile string) desktopInstallReport {
	root, err := os.OpenRoot(profile)
	if err != nil {
		return desktopInstallReport{}
	}
	defer root.Close()
	info, err := root.Lstat(desktopInstallReportFile)
	if err != nil || !info.Mode().IsRegular() || info.Size() > desktopInstallInputLimit {
		return desktopInstallReport{}
	}
	file, err := root.Open(desktopInstallReportFile)
	if err != nil {
		return desktopInstallReport{}
	}
	defer file.Close()
	var report desktopInstallReport
	if err := json.NewDecoder(io.LimitReader(file, desktopInstallInputLimit)).Decode(&report); err != nil {
		return desktopInstallReport{}
	}
	report.Error = strings.TrimSpace(report.Error)
	return report
}
