package service

import (
	"context"
	"errors"
	"libreshelf/jobs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestShtormInstallationJobs(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("для синтетического установщика нужен Python")
	}
	t.Setenv("LIBRESHELF_NARRATION_DIR", "")
	app, err := New(t.Context(), Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.shtormInstaller = &shtormInstaller{state: "missing_python"}
	if status := app.ShtormInstallStatus(); status.State != "missing_python" {
		t.Fatal(status)
	}
	if _, err := app.InstallShtorm("slow"); !errors.Is(err, ErrShtormInstallUnavailable) {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "fixture.py")
	program := `import argparse,json,os,subprocess,sys,time
from pathlib import Path
p=argparse.ArgumentParser()
p.add_argument("profile", type=Path)
p.add_argument("--assets", type=Path)
p.add_argument("--model", choices=("slow","fast"))
p.add_argument("--progress-json", action="store_true")
a=p.parse_args()
assert a.assets==a.profile/"narration"/"assets" and a.progress_json
def report(phase, processed=0, total=0, filename=""):
    print(json.dumps({"phase":phase,"processed":processed,"total":total,"filename":filename}),flush=True)
if (a.profile/"space-test").exists():
    report("space",100,238897008)
    sys.exit(76)
report("runtime")
if (a.profile/"cancel-test").exists():
    subprocess.Popen([sys.executable,"-I","-c","import sys,time; from pathlib import Path; time.sleep(2); Path(sys.argv[1]).touch()",str(a.profile/"orphan-marker")])
    report("download",64,128,"model.q8.gguf")
    time.sleep(40)
report("download",64,128,"model.q8.gguf")
if (a.profile/"fail-test").exists():
    sys.exit(1)
report("verify")
model="shtorm-"+a.model+"-q8"
target=a.profile/"narration"/"providers"/(model+".json")
target.parent.mkdir(parents=True,exist_ok=True)
pending=target.with_suffix(".tmp")
pending.write_text(json.dumps({"command":sys.executable,"voices":[{"id":"default","label":"Test","language":"ru"}]}))
os.replace(pending,target)
report("done",1,1)
`
	if err := os.WriteFile(script, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	app.shtormInstaller = &shtormInstaller{state: "ready", python: python, script: script}
	if _, err := app.InstallShtorm("../fast"); !errors.Is(err, ErrShtormInstallModel) {
		t.Fatal(err)
	}
	wait := func(job jobs.Snapshot, expected string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		result, err := app.Jobs.Wait(ctx, job.ID)
		if err != nil || result.State != expected {
			t.Fatalf("задача %v, ошибка %v, ожидалось %s", result, err, expected)
		}
	}
	spaceFlag := filepath.Join(app.DataDir, "space-test")
	if err = os.WriteFile(spaceFlag, nil, 0600); err != nil {
		t.Fatal(err)
	}
	spaceJob, err := app.InstallShtorm("slow")
	if err != nil {
		t.Fatal(err)
	}
	wait(spaceJob, "failed")
	spaceStatus := app.ShtormInstallStatus()
	if spaceStatus.DownloadBytes != 238897008 || spaceStatus.Job.Phase != "space" || spaceStatus.Job.Total != 238897008 || spaceStatus.Job.Processed != 100 || spaceStatus.Job.Error != "недостаточно свободного места для загрузки модели Shtorm" {
		t.Fatal(spaceStatus)
	}
	if err = os.Remove(spaceFlag); err != nil {
		t.Fatal(err)
	}
	flag := filepath.Join(app.DataDir, "fail-test")
	if err = os.WriteFile(flag, nil, 0600); err != nil {
		t.Fatal(err)
	}
	job, err := app.InstallShtorm("slow")
	if err != nil {
		t.Fatal(err)
	}
	wait(job, "failed")
	if status := app.ShtormInstallStatus(); len(status.Installed) != 0 || status.Job == nil || status.Job.Phase != "download" {
		t.Fatal(status)
	}
	if err = os.Remove(flag); err != nil {
		t.Fatal(err)
	}
	job, err = app.InstallShtorm("slow")
	if err != nil {
		t.Fatal(err)
	}
	wait(job, "completed")
	if status := app.ShtormInstallStatus(); !slices.Equal(status.Installed, []string{"slow"}) {
		t.Fatal(status)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if err = os.WriteFile(filepath.Join(app.DataDir, "cancel-test"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	job, err = app.InstallShtorm("fast")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		status := app.ShtormInstallStatus()
		if status.Job != nil && status.Job.Phase == "download" && status.Job.Processed == 64 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("установщик не начал загрузку")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err = app.InstallShtorm("fast"); !errors.Is(err, ErrShtormInstallBusy) {
		t.Fatal(err)
	}
	if _, err = app.CancelShtormInstall(); err != nil {
		t.Fatal(err)
	}
	wait(job, "cancelled")
	time.Sleep(2200 * time.Millisecond)
	if _, err = os.Stat(filepath.Join(app.DataDir, "orphan-marker")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("дочерний процесс продолжил работу: %v", err)
	}
	if status := app.ShtormInstallStatus(); !slices.Equal(status.Installed, []string{"slow"}) {
		t.Fatal(status)
	}
}
