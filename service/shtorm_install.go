package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"libreshelf/jobs"
	"libreshelf/narration"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

const ShtormInstallJobKind = "narration-install"

// Размер одной модели, словарей и карточки из ASSET_SIZES в install-shtorm.py.
const shtormModelDownloadBytes = 238897008

var (
	ErrShtormInstallUnavailable = errors.New("установщик серверных голосов недоступен")
	ErrShtormInstallBusy        = errors.New("установка серверного голоса уже выполняется")
	ErrShtormInstallModel       = errors.New("выберите Shtorm Slow Q8 или Fast Q8")
)

type ShtormInstallStatus struct {
	State         string         `json:"state"`
	Installed     []string       `json:"installed"`
	DownloadBytes int64          `json:"download_bytes"`
	Job           *jobs.Snapshot `json:"job,omitempty"`
}

type shtormInstaller struct {
	state, script, python string
}

func discoverShtormInstaller() shtormInstaller {
	if runtime.GOOS != "linux" {
		return shtormInstaller{state: "unsupported"}
	}
	if os.Getenv("LIBRESHELF_NARRATION_DIR") != "" {
		return shtormInstaller{state: "custom_directory"}
	}
	executable, err := os.Executable()
	if err != nil {
		return shtormInstaller{state: "missing_installer"}
	}
	dir := filepath.Dir(executable)
	root := filepath.Dir(dir)
	script := filepath.Join(root, "scripts", "install-shtorm.py")
	if filepath.Base(dir) != "bin" {
		return shtormInstaller{state: "missing_installer"}
	}
	for _, name := range []string{script, filepath.Join(root, "narration", "shtorm.py")} {
		info, err := os.Stat(name)
		if err != nil || !info.Mode().IsRegular() {
			return shtormInstaller{state: "missing_installer"}
		}
	}
	for _, candidate := range []string{"python3.9", "python3", "/var/packages/Python3.9/target/usr/local/bin/python3.9", "/var/packages/Python3.9/target/bin/python3.9"} {
		python, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err = exec.CommandContext(ctx, python, "-I", "-c", "import sys, venv, ensurepip; assert sys.version_info >= (3, 9)").Run()
		cancel()
		if err == nil {
			return shtormInstaller{state: "ready", script: script, python: python}
		}
	}
	return shtormInstaller{state: "missing_python"}
}

func (a *App) currentShtormInstaller() shtormInstaller {
	if a.shtormInstaller != nil {
		return *a.shtormInstaller
	}
	return discoverShtormInstaller()
}

func (a *App) ShtormInstallStatus() ShtormInstallStatus {
	a.shtormInstallMu.Lock()
	defer a.shtormInstallMu.Unlock()
	status := ShtormInstallStatus{State: "ready", Installed: []string{}, DownloadBytes: shtormModelDownloadBytes}
	if job, err := a.Jobs.Get(a.shtormInstallJob); err == nil {
		status.Job = &job
	}
	if status.Job == nil || !shtormJobActive(*status.Job) {
		status.State = a.currentShtormInstaller().state
	}
	voices := a.Narration.Voices()
	for _, mode := range []string{"slow", "fast"} {
		if slices.ContainsFunc(voices, func(voice narration.Voice) bool {
			return strings.HasPrefix(voice.ID, "shtorm-"+mode+"-q8:")
		}) {
			status.Installed = append(status.Installed, mode)
		}
	}
	return status
}

func (a *App) InstallShtorm(mode string) (jobs.Snapshot, error) {
	if mode != "slow" && mode != "fast" {
		return jobs.Snapshot{}, ErrShtormInstallModel
	}
	a.shtormInstallMu.Lock()
	defer a.shtormInstallMu.Unlock()
	if job, err := a.Jobs.Get(a.shtormInstallJob); err == nil && shtormJobActive(job) {
		return jobs.Snapshot{}, ErrShtormInstallBusy
	}
	installer := a.currentShtormInstaller()
	if installer.state != "ready" {
		return jobs.Snapshot{}, ErrShtormInstallUnavailable
	}
	title := "Shtorm Slow Q8"
	if mode == "fast" {
		title = "Shtorm Fast Q8"
	}
	job, err := a.Jobs.Submit(ShtormInstallJobKind, title, "", func(ctx context.Context, p *jobs.Progress) error {
		return a.runShtormInstall(ctx, p, installer, mode)
	})
	if err == nil {
		a.shtormInstallJob = job.ID
	}
	return job, err
}

func shtormJobActive(job jobs.Snapshot) bool {
	return job.State == "running" || job.State == "queued" || job.State == "paused"
}

func (a *App) CancelShtormInstall() (jobs.Snapshot, error) {
	a.shtormInstallMu.Lock()
	defer a.shtormInstallMu.Unlock()
	job, err := a.Jobs.Get(a.shtormInstallJob)
	if err != nil {
		return job, err
	}
	if err = a.Jobs.Control(job.ID, "cancel"); err != nil {
		return job, err
	}
	return a.Jobs.Get(job.ID)
}

func (a *App) runShtormInstall(ctx context.Context, p *jobs.Progress, installer shtormInstaller, mode string) error {
	assets := filepath.Join(a.DataDir, "narration", "assets")
	cmd := exec.CommandContext(ctx, installer.python, "-I", installer.script, a.DataDir, "--assets", assets, "--model", mode, "--progress-json")
	configureShtormProcess(cmd)
	cmd.WaitDelay = 5 * time.Second
	output, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return errors.New("не удалось запустить установщик Shtorm")
	}
	phase := "runtime"
	p.Report(phase, 0, 0, "")
	scanner := bufio.NewScanner(output)
	for scanner.Scan() {
		var update struct {
			Phase     string `json:"phase"`
			Processed int64  `json:"processed"`
			Total     int64  `json:"total"`
			Filename  string `json:"filename"`
		}
		if json.Unmarshal(scanner.Bytes(), &update) != nil {
			continue
		}
		switch update.Phase {
		case "runtime", "verify":
			phase = update.Phase
			p.Report(phase, 0, 0, "")
		case "space":
			if update.Processed < 0 || update.Total < 0 {
				continue
			}
			phase = "space"
			p.Report(phase, update.Processed, update.Total, "")
		case "download":
			if update.Processed < 0 || update.Total < 0 || !slices.Contains([]string{"config.json", "tokenizer.json", "model.q8.gguf", "default-voice.safetensors", "README.md", "accents.json.gz", "yo_words.json.gz", "omographs.json.gz"}, update.Filename) {
				continue
			}
			phase = "download"
			p.Report(phase, update.Processed, update.Total, update.Filename)
		case "done":
			phase = "done"
			p.Report(phase, 1, 1, "")
		}
	}
	if scanner.Err() != nil {
		_ = cmd.Cancel()
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		switch exit.ExitCode() {
		case 75:
			return ErrShtormInstallBusy
		case 76:
			return errors.New("недостаточно свободного места для загрузки модели Shtorm")
		}
	}
	if err != nil || scanner.Err() != nil || phase != "done" {
		switch phase {
		case "runtime":
			return errors.New("не удалось подготовить Python и среду Phonon")
		case "download":
			return errors.New("не удалось загрузить или проверить файлы Shtorm")
		default:
			return errors.New("не удалось проверить синтез Shtorm")
		}
	}
	if !slices.ContainsFunc(a.Narration.Voices(), func(voice narration.Voice) bool { return strings.HasPrefix(voice.ID, "shtorm-"+mode+"-q8:") }) {
		return errors.New("установленный голос не появился в списке серверных голосов")
	}
	return nil
}
