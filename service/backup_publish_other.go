//go:build !darwin && !linux

package service

import (
	"errors"
	"os"
)

func publishBackupProfile(stage, target string) error {
	return os.Rename(stage, target)
}

func exchangeBackupProfile(_, _ string) error {
	return errors.New("обмен профилями поддерживается на macOS и Linux")
}
