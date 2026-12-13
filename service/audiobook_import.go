package service

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"libreshelf/format"
	"libreshelf/format/audio"
	"libreshelf/source"
)

// ImportAudiobookFolder возвращает предпросмотр и публикует только подтверждённый порядок.
func (a *App) ImportAudiobookFolder(ctx context.Context, directory, title, playlist, confirmation string) (audio.FolderPlan, *ImportedBook, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return audio.FolderPlan{}, nil, err
	}
	defer root.Close()
	return a.importAudiobookRoot(ctx, root, title, playlist, confirmation)
}

// ImportSourceAudiobookFolder работает внутри уже подключённого файлового источника.
func (a *App) ImportSourceAudiobookFolder(ctx context.Context, sourceID, folder, title, playlist, confirmation string) (audio.FolderPlan, *ImportedBook, error) {
	def, err := a.FindSource(sourceID)
	if err != nil || def.Kind != "files" || !def.Enabled {
		return audio.FolderPlan{}, nil, errors.New("выберите включённый файловый источник")
	}
	if folder == "" {
		folder = "."
	}
	local := filepath.FromSlash(folder)
	if !fs.ValidPath(folder) || !filepath.IsLocal(local) || strings.ContainsAny(folder, "\\\r\n\x00") {
		return audio.FolderPlan{}, nil, errors.New("укажите относительный путь внутри источника")
	}
	sourceRoot, err := os.OpenRoot(def.Path)
	if err != nil {
		return audio.FolderPlan{}, nil, err
	}
	defer sourceRoot.Close()
	root, err := sourceRoot.OpenRoot(local)
	if err != nil {
		return audio.FolderPlan{}, nil, err
	}
	defer root.Close()
	return a.importAudiobookRoot(ctx, root, title, playlist, confirmation)
}

func (a *App) importAudiobookRoot(ctx context.Context, root *os.Root, title, playlist, confirmation string) (audio.FolderPlan, *ImportedBook, error) {
	if !a.audiobookFolder.TryLock() {
		return audio.FolderPlan{}, nil, errors.New("дождитесь окончания текущей проверки или импорта папки MP3")
	}
	defer a.audiobookFolder.Unlock()
	limit := int64(a.Config().Storage.MaxBookMB) << 20
	plan, err := audio.PlanFolder(ctx, root, title, playlist, limit)
	if err != nil {
		return plan, nil, err
	}
	if confirmation != "" && confirmation != plan.Confirmation {
		return plan, nil, errors.New("состав или порядок папки изменился. Повторите предпросмотр")
	}
	if err := checkAudiobookFolderSize(ctx, root, plan, limit, managedZIPLimit); err != nil {
		return audio.FolderPlan{}, nil, err
	}
	if confirmation == "" {
		return plan, nil, nil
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

func checkAudiobookFolderSize(ctx context.Context, root *os.Root, plan audio.FolderPlan, fileLimit, zipLimit int64) error {
	size, err := audio.FolderArchiveSize(plan)
	if err != nil {
		return err
	}
	if size > fileLimit {
		return fmt.Errorf("%w: размер сборника MP3", format.ErrLimit)
	}
	// Deflate может записать литерал в 9 бит; отдельно оставляем запас для заголовков блоков и ZIP.
	if size+(size+7)/8+size/1024+2048 < zipLimit {
		return nil
	}
	budget := audiobookZIPBudget(zipLimit - 1)
	archive := zip.NewWriter(&budget)
	// Значение хэша не меняет длину имени, а автор у сборника MP3 отсутствует.
	member := managedMemberName("", plan.Title, strings.Repeat("0", 24), "audiobook")
	entry, err := managedZIPEntry(archive, member)
	if err == nil {
		err = errors.Join(audio.WriteFolder(ctx, root, plan, entry, fileLimit), archive.Close())
	}
	if errors.Is(err, source.ErrLimitExceeded) {
		return fmt.Errorf("сборник MP3 не помещается в локальный ZIP: %w", source.ErrLimitExceeded)
	}
	return err
}

type audiobookZIPBudget int64

func (b *audiobookZIPBudget) Write(p []byte) (int, error) {
	n := audiobookZIPBudget(len(p))
	if n > *b {
		return 0, source.ErrLimitExceeded
	}
	*b -= n
	return len(p), nil
}
