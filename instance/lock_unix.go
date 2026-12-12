//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris || illumos

package instance

import (
	"os"

	"golang.org/x/sys/unix"
)

func acquireFile(file *os.File) error {
	for {
		err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == unix.EINTR {
			continue
		}
		if err == unix.EWOULDBLOCK || err == unix.EAGAIN {
			return ErrInUse
		}
		return err
	}
}

func releaseFile(file *os.File) error {
	for {
		err := unix.Flock(int(file.Fd()), unix.LOCK_UN)
		if err != unix.EINTR {
			return err
		}
	}
}
