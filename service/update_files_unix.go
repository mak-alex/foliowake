//go:build !windows

package service

import (
	"errors"
	"os"
)

func makePortableUpdateWorkspace(parent, prefix string) (string, func(bool), error) {
	path, err := os.MkdirTemp(parent, prefix)
	if err != nil {
		return "", nil, err
	}
	return path, func(keep bool) {
		if !keep {
			_ = os.RemoveAll(path)
		}
	}, nil
}

func publishUpdateDirectory(stage, target string) error {
	return publishBackupProfile(stage, target)
}

func syncUpdateRecoveryPath(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}
