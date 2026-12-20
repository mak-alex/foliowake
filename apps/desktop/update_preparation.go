package main

import (
	"context"
	"errors"
	"go/version"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"libreshelf/service"
)

type desktopUpdateState struct {
	service.PortablePreparationProgress
	Version    string `json:"version,omitempty"`
	Error      string `json:"error,omitempty"`
	ErrorCode  string `json:"error_code,omitempty"`
	CanInstall bool   `json:"can_install,omitempty"`
}

type desktopUpdate struct {
	ctx         context.Context
	prepare     func(context.Context, string, func(service.PortablePreparationProgress)) (string, error)
	reveal      func(string)
	install     func(string, string) (*os.File, error)
	quit        func()
	profile     string
	readyTicket string
	windowShown chan struct{}

	mu          sync.Mutex
	state       desktopUpdateState
	path        string
	cancel      context.CancelFunc
	done        chan struct{}
	installPipe *os.File
}

func newDesktopUpdate(ctx context.Context, profile, config, apk, readyTicket string, listenAddress func() string, checkLayout func(string) error) *desktopUpdate {
	update := &desktopUpdate{ctx: ctx, reveal: mygo.Shell.ShowItemInFolder, quit: mygo.App.Quit, profile: profile,
		readyTicket: readyTicket, windowShown: make(chan struct{})}
	executable, err := os.Executable()
	if err == nil {
		executable, err = filepath.EvalSymlinks(executable)
	}
	if err == nil {
		var install string
		install, err = service.DesktopPortableInstall(executable)
		if err == nil {
			update.state.Phase = "idle"
			update.prepare = func(ctx context.Context, version string, progress func(service.PortablePreparationProgress)) (string, error) {
				return service.PreparePortableUpdate(ctx, install, profile, version, progress)
			}
			original, pathErr := os.Stat(executable)
			apkPath, apkErr := filepath.Abs(apk)
			workingDir, _ := os.Getwd()
			if pathErr == nil && apkErr == nil && service.CheckPortableUpdateSettingsPath(profile, config) == nil {
				update.state.CanInstall = true
				update.install = func(path, version string) (*os.File, error) {
					current, err := os.Lstat(executable)
					if err != nil || !os.SameFile(original, current) {
						return nil, errors.New("исполняемый файл текущей установки переместился")
					}
					if err := checkLayout(install); err != nil {
						return nil, err
					}
					plan := desktopInstallRequest{Profile: profile, Prepared: path, Version: version, MobileListen: listenAddress(), APK: apkPath, WorkingDir: workingDir}
					return startDesktopInstallWorker(executable, install, plan)
				}
				report := readDesktopInstallReport(profile)
				if dir := filepath.Dir(report.Prepared); report.Install == "" && (report.Pending || report.Error != "") &&
					filepath.Dir(dir) == filepath.Dir(install) && strings.HasPrefix(filepath.Base(dir), "foliowake-prepared-") {
					if info, statErr := os.Lstat(report.Prepared); statErr == nil && info.IsDir() {
						update.path = report.Prepared
						update.state.Phase = "ready"
						update.state.Version = report.Version
						update.state.Error = report.Error
						update.state.ErrorCode = report.ErrorCode
					}
				}
			}
			return update
		}
	}
	update.state.Phase = "unavailable"
	return update
}

func (u *desktopUpdate) Status() desktopUpdateState {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.installPipe != nil {
		report := readDesktopInstallReport(u.profile)
		if report.Version == u.state.Version && !report.Pending && report.Error != "" {
			u.installPipe.Close()
			u.installPipe = nil
			u.state.Phase = "ready"
			u.state.Error = report.Error
			u.state.ErrorCode = report.ErrorCode
		}
	}
	return u.state
}

func (u *desktopUpdate) Prepare(version string) (desktopUpdateState, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.prepare == nil {
		return u.state, errors.New("для этой установки используйте её штатный способ обновления")
	}
	if err := u.ctx.Err(); err != nil {
		return u.state, err
	}
	if u.done != nil || u.installPipe != nil || u.state.Phase == "ready" && u.state.Version == version && u.state.Error == "" {
		return u.state, nil
	}
	ctx, cancel := context.WithCancel(u.ctx)
	u.cancel = cancel
	u.done = make(chan struct{})
	u.path = ""
	u.state = desktopUpdateState{Version: version, CanInstall: u.install != nil}
	u.state.Phase = "checking"
	go func() {
		defer cancel()
		path, err := u.prepare(ctx, version, func(progress service.PortablePreparationProgress) {
			u.mu.Lock()
			defer u.mu.Unlock()
			u.state.PortablePreparationProgress = progress
		})
		u.mu.Lock()
		defer u.mu.Unlock()
		failedPhase := u.state.Phase
		u.state.PortablePreparationProgress = service.PortablePreparationProgress{Phase: "ready"}
		switch {
		case errors.Is(err, context.Canceled):
			u.state.Phase = "canceled"
		case err != nil:
			u.state.Phase = "error"
			u.state.Error = err.Error()
			u.state.ErrorCode = failedPhase
		default:
			u.path = path
		}
		close(u.done)
		u.done = nil
		u.cancel = nil
	}()
	return u.state, nil
}

func (u *desktopUpdate) Install() (desktopUpdateState, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if err := u.ctx.Err(); err != nil {
		return u.state, err
	}
	if u.installPipe != nil {
		return u.state, nil
	}
	if u.install == nil || u.state.Phase != "ready" || u.path == "" {
		return u.state, errors.New("сначала подготовьте переносимый пакет для этой установки")
	}
	report := desktopInstallReport{Version: u.state.Version, Prepared: u.path, Pending: true}
	if err := writeDesktopInstallReport(u.profile, report); err != nil {
		return u.state, err
	}
	pipe, err := u.install(u.path, u.state.Version)
	if err != nil {
		report.Pending = false
		report.Error = err.Error()
		report.ErrorCode = "handoff"
		return u.state, errors.Join(err, writeDesktopInstallReport(u.profile, report))
	}
	// Дескриптор остаётся у процесса даже после закрытия окон.
	u.installPipe = pipe
	u.state.Phase = "installing"
	u.quit()
	return u.state, nil
}

func (u *desktopUpdate) Outcome() desktopInstallReport {
	report := readDesktopInstallReport(u.profile)
	if u.readyTicket != "" {
		ctx, cancel := context.WithTimeout(u.ctx, 5*time.Second)
		defer cancel()
		select {
		case <-ctx.Done():
			return desktopInstallReport{}
		case <-u.windowShown:
		}
		_ = acknowledgeDesktopLaunch(u.profile, u.readyTicket)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for report.Pending && report.Version == service.Version {
			select {
			case <-ctx.Done():
				return desktopInstallReport{}
			case <-ticker.C:
				report = readDesktopInstallReport(u.profile)
			}
		}
	}
	if version.Compare("go"+report.Version, "go"+service.Version) < 0 {
		return desktopInstallReport{}
	}
	report.Prepared = ""
	return report
}

func (u *desktopUpdate) Cancel() desktopUpdateState {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cancel != nil {
		u.cancel()
	}
	return u.state
}

func (u *desktopUpdate) Reveal() (desktopUpdateState, error) {
	u.mu.Lock()
	path := u.path
	u.mu.Unlock()
	if path == "" {
		return u.Status(), errors.New("пакет ещё не подготовлен")
	}
	for _, directory := range []string{path, filepath.Dir(path)} {
		info, err := os.Lstat(directory)
		if err != nil || !info.IsDir() {
			u.mu.Lock()
			defer u.mu.Unlock()
			if u.path == path {
				u.path = ""
				u.state.Phase = "error"
				u.state.Error = "папка подготовленного выпуска переместилась или недоступна"
				u.state.ErrorCode = "prepared_missing"
			}
			return u.state, nil
		}
	}
	u.reveal(path)
	return u.Status(), nil
}

func (u *desktopUpdate) close() {
	u.mu.Lock()
	done := u.done
	if u.cancel != nil {
		u.cancel()
	}
	u.mu.Unlock()
	if done != nil {
		<-done
	}
}
