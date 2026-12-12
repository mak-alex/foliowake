package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// BackupToFile публикует целую копию в новом файле после успешной записи.
func (a *App) BackupToFile(ctx context.Context, output string) (BackupSummary, error) {
	if strings.TrimSpace(output) == "" {
		return BackupSummary{}, errors.New("укажите новый файл резервной копии")
	}
	file, err := os.CreateTemp(filepath.Dir(output), ".libreshelf-backup-*")
	if err != nil {
		return BackupSummary{}, err
	}
	defer os.Remove(file.Name())
	summary, err := a.WriteBackup(ctx, file)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return BackupSummary{}, err
	}
	if err := ctx.Err(); err != nil {
		return BackupSummary{}, err
	}
	if err := os.Link(file.Name(), output); err != nil {
		if errors.Is(err, os.ErrExist) {
			return BackupSummary{}, fmt.Errorf("файл резервной копии уже существует: %w", err)
		}
		return BackupSummary{}, err
	}
	return summary, nil
}
