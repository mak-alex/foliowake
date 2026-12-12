//go:build windows

package instance

import (
	"os"

	"golang.org/x/sys/windows"
)

func acquireFile(file *os.File) error {
	var position windows.Overlapped
	err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &position)
	if err == windows.ERROR_LOCK_VIOLATION {
		return ErrInUse
	}
	return err
}

func releaseFile(file *os.File) error {
	var position windows.Overlapped
	return windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, &position)
}
