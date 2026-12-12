//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd && !solaris && !illumos && !windows

package instance

import (
	"errors"
	"os"
)

func acquireFile(*os.File) error {
	return errors.New("системная блокировка каталога не поддерживается на этой платформе")
}

func releaseFile(*os.File) error { return nil }
