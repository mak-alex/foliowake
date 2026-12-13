package service

import (
	"context"
	"errors"
	"io"
	"libreshelf/format/audio"
	"os"
	"path/filepath"
)

// ImportAudiobookFolder возвращает предпросмотр и публикует только подтверждённый порядок.
func (a *App) ImportAudiobookFolder(ctx context.Context, directory, title, playlist, confirmation string) (audio.FolderPlan, *ImportedBook, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return audio.FolderPlan{}, nil, err
	}
	defer root.Close()
	limit := int64(a.Config().Storage.MaxBookMB) << 20
	plan, err := audio.PlanFolder(ctx, root, title, playlist, limit)
	if err != nil || confirmation == "" {
		return plan, nil, err
	}
	if confirmation != plan.Confirmation {
		return plan, nil, errors.New("состав или порядок папки изменился. Повторите предпросмотр")
	}
	dir := filepath.Join(a.DataDir, "imports")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return plan, nil, err
	}
	file, err := os.CreateTemp(dir, ".audiobook-*")
	if err != nil {
		return plan, nil, err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := audio.WriteFolder(ctx, root, plan, file, limit); err != nil {
		return plan, nil, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return plan, nil, err
	}
	book, err := a.ImportBook(ctx, plan.Title+".audiobook", file)
	if err != nil {
		return plan, nil, err
	}
	return plan, &book, nil
}
