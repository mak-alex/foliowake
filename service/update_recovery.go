package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"libreshelf/catalog"
	"libreshelf/instance"
	"libreshelf/source"
)

// UpdateRecoveryParent проверяет место подготовки выпуска до записи файлов.
func UpdateRecoveryParent(profilePath, directory string) (string, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return "", errors.New("подготовка снимка обновления доступна на macOS и Linux")
	}
	if strings.TrimSpace(profilePath) == "" || strings.TrimSpace(directory) == "" {
		return "", errors.New("укажите закрытый профиль и новый каталог снимка")
	}
	profile, err := os.Stat(profilePath)
	if err != nil {
		return "", err
	}
	if !profile.IsDir() {
		return "", errors.New("профиль должен быть каталогом")
	}
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", err
	}
	return parent, checkUpdateRecoveryParent(profile, parent)
}

func checkUpdateRecoveryParent(profile os.FileInfo, parent string) error {
	for ancestor := parent; ; ancestor = filepath.Dir(ancestor) {
		info, err := os.Stat(ancestor)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("место подготовки снимка должно быть каталогом")
		}
		if os.SameFile(info, profile) {
			return errors.New("каталог снимка должен находиться вне профиля")
		}
		if ancestor == filepath.Dir(ancestor) {
			return nil
		}
	}
}

// PrepareUpdateRecovery публикует независимый снимок закрытого профиля.
func PrepareUpdateRecovery(ctx context.Context, profilePath, output string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(output) == "" {
		return errors.New("укажите новый каталог снимка")
	}
	parent, err := UpdateRecoveryParent(profilePath, filepath.Dir(output))
	if err != nil {
		return err
	}
	output = filepath.Join(parent, filepath.Base(output))
	if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return os.ErrExist
		}
		return err
	}
	return withUpdateProfile(profilePath, func(profile *os.Root) error {
		return prepareUpdateRecovery(ctx, profile, output)
	})
}

// withUpdateProfile удерживает исходный профиль до окончания каждой операции обновления.
func withUpdateProfile(path string, fn func(*os.Root) error) error {
	profile, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer profile.Close()
	owner, err := instance.AcquireExisting(profile)
	if err != nil {
		return err
	}
	defer owner.Close()
	for _, name := range []string{"catalog.sqlite", "settings.json"} {
		info, err := profile.Lstat(name)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("файл профиля %s должен быть обычным файлом", name)
		}
	}
	if _, err := profile.Lstat("catalog.sqlite-journal"); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return errors.New("в профиле остался журнал SQLite, откройте и закройте его штатно")
		}
		return err
	}
	return fn(profile)
}

func prepareUpdateRecovery(ctx context.Context, profile *os.Root, output string) error {
	parent := filepath.Dir(output)
	profileInfo, err := profile.Stat(".")
	if err != nil {
		return err
	}
	if err := checkUpdateRecoveryParent(profileInfo, parent); err != nil {
		return err
	}
	workspace, err := os.MkdirTemp(parent, ".foliowake-recovery-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workspace)
	stage := filepath.Join(workspace, "profile")
	if err := os.Mkdir(stage, 0700); err != nil {
		return err
	}
	input := filepath.Join(workspace, "sqlite-input")
	if err := os.Mkdir(input, 0700); err != nil {
		return err
	}
	// Читаем SQLite из отдельной копии, чтобы SQLite не открывала SHM исходного профиля.
	for _, name := range []string{"catalog.sqlite", "catalog.sqlite-wal"} {
		err := copyUpdateRecoveryFile(ctx, profile, name, filepath.Join(input, name))
		if err != nil && !(name == "catalog.sqlite-wal" && errors.Is(err, os.ErrNotExist)) {
			return err
		}
	}
	db, err := catalog.OpenSnapshotSource(ctx, filepath.Join(input, "catalog.sqlite"))
	if err != nil {
		return err
	}
	database := filepath.Join(stage, "catalog.sqlite")
	if err := errors.Join(db.CopySnapshot(ctx, database), db.Close()); err != nil {
		return err
	}
	if err := syncUpdateRecoveryPath(database); err != nil {
		return err
	}
	if err := os.RemoveAll(input); err != nil {
		return err
	}
	directories := []string{stage}
	remaining := 250000
	err = fs.WalkDir(profile.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		remaining--
		if remaining < 0 {
			return errors.New("профиль содержит слишком много файлов для снимка обновления")
		}
		switch name {
		case ".", "catalog.sqlite", "catalog.sqlite-wal", "catalog.sqlite-shm", "catalog.sqlite-journal", "instance.lock":
			return nil
		}
		path := filepath.Join(stage, filepath.FromSlash(name))
		if entry.IsDir() {
			directories = append(directories, path)
			return os.Mkdir(path, 0700)
		}
		return copyUpdateRecoveryFile(ctx, profile, name, path)
	})
	if err != nil {
		return err
	}
	for i := len(directories) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := syncUpdateRecoveryPath(directories[i]); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	current, err := os.Stat(profile.Name())
	if err != nil {
		return err
	}
	if !os.SameFile(profileInfo, current) {
		return errors.New("каталог исходного профиля переместился во время создания снимка")
	}
	if err := publishBackupProfile(stage, output); err != nil {
		return err
	}
	if err := syncUpdateRecoveryPath(parent); err != nil {
		return fmt.Errorf("снимок опубликован в %s, ошибка синхронизации каталога: %w", output, err)
	}
	return nil
}

func copyUpdateRecoveryFile(ctx context.Context, profile *os.Root, name, output string) error {
	info, err := profile.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("неподдерживаемый файл профиля %q", name)
	}
	input, err := profile.Open(name)
	if err != nil {
		return err
	}
	defer input.Close()
	opened, err := input.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) {
		return fmt.Errorf("файл профиля изменился: %q", name)
	}
	file, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600|info.Mode()&0100)
	if err != nil {
		return err
	}
	n, err := io.Copy(file, source.LimitReadCloser(ctx, input, info.Size()))
	if err == nil && n != info.Size() {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}

func syncUpdateRecoveryPath(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}
