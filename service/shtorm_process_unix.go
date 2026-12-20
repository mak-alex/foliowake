//go:build unix

package service

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func configureShtormProcess(cmd *exec.Cmd) {
	// Установщик запускает pip и пробный синтез дочерними процессами.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
