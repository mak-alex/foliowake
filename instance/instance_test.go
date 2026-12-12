//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris || illumos || windows

package instance

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestExclusiveOwnershipCloseAndReopen(t *testing.T) {
	dir := t.TempDir()
	first, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	before, err := os.Stat(filepath.Join(dir, lockName))
	if err != nil {
		t.Fatal(err)
	}
	assertInUse := func() {
		t.Helper()
		other, err := Acquire(dir)
		if other != nil {
			_ = other.Close()
		}
		if !errors.Is(err, ErrInUse) {
			t.Fatalf("второй владелец: %v", err)
		}
	}
	assertInUse()
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(filepath.Join(dir, lockName))
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("файл блокировки удалён или заменён после закрытия: %v", err)
	}
	second, err := Acquire(dir)
	if err != nil {
		t.Fatalf("повторное получение владения: %v", err)
	}
	t.Cleanup(func() { _ = second.Close() })
	if err := first.Close(); err != nil {
		t.Fatalf("повторное закрытие первого владельца: %v", err)
	}
	assertInUse()
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestProcessTerminationReleasesOwnership(t *testing.T) {
	const helperVariable = "LIBRESHELF_INSTANCE_HELPER_DIR"
	if dir := os.Getenv(helperVariable); dir != "" {
		lock, err := Acquire(dir)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(os.Stdout, "locked")
		_, _ = io.Copy(io.Discard, os.Stdin)
		runtime.KeepAlive(lock)
		os.Exit(0)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProcessTerminationReleasesOwnership$")
	command.Env = append(os.Environ(), helperVariable+"="+dir)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "locked\n" {
		t.Fatalf("дочерний процесс не получил владение: %q, %v", line, err)
	}
	other, err := Acquire(dir)
	if other != nil {
		_ = other.Close()
	}
	if !errors.Is(err, ErrInUse) {
		t.Fatalf("владение другого процесса не обнаружено: %v", err)
	}
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	err = command.Wait()
	waited = true
	var exitError *exec.ExitError
	if !errors.As(err, &exitError) {
		t.Fatalf("принудительное завершение процесса: %v; %s", err, stderr.String())
	}
	lock, err := Acquire(dir)
	if err != nil {
		t.Fatalf("владение не освобождено после завершения процесса: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
}
