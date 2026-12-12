package service

import (
	"context"
	"errors"
	"fmt"
	"go/version"
	"path/filepath"
	"runtime"
	"strings"

	"libreshelf/internal/releaseupdate"
)

type PortablePreparationProgress = releaseupdate.StageProgress

// DesktopPortableInstall определяет корневой каталог по исполняемому файлу окна.
func DesktopPortableInstall(executable string) (string, error) {
	executable, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(executable)
	switch runtime.GOOS {
	case "darwin":
		if !strings.HasSuffix(filepath.ToSlash(executable), "/Foliowake.app/Contents/MacOS/Foliowake") {
			return "", errors.New("приложение запущено вне переносимого пакета")
		}
		dir = filepath.Dir(filepath.Dir(filepath.Dir(dir)))
	case "linux":
		if filepath.Base(executable) != "foliowake-desktop" {
			return "", errors.New("приложение запущено вне переносимого пакета")
		}
	case "windows":
		if !strings.EqualFold(filepath.Base(executable), "Foliowake.exe") {
			return "", errors.New("приложение запущено вне переносимого пакета")
		}
	default:
		return "", errors.New("для этой системы нет переносимой установки")
	}
	return dir, validatePortableInstall(dir, Version)
}

// PreparePortableUpdate сохраняет проверенный выпуск рядом с установкой.
func PreparePortableUpdate(ctx context.Context, installDir, profileDir, expected string, progress func(PortablePreparationProgress)) (string, error) {
	if len(expected) > 62 || !version.IsValid("go"+expected) || version.Compare("go"+expected, "go"+Version) <= 0 {
		return "", errors.New("проверьте наличие нового стабильного выпуска")
	}
	return preparePortableUpdate(ctx, installDir, profileDir, func(ctx context.Context, workspace string) (string, error) {
		release, err := requestedPortableRelease(ctx, expected)
		if err != nil {
			return "", err
		}
		return releaseupdate.StageVerifiedWithProgress(ctx, release, workspace, progress)
	})
}

func requestedPortableRelease(ctx context.Context, expected string) (releaseupdate.Result, error) {
	release, err := releaseupdate.Check(ctx, Version)
	if err != nil {
		return release, err
	}
	if !release.Newer || release.Version != expected {
		return release, errors.New("стабильный выпуск изменился, повторите проверку обновлений")
	}
	if release.Package == nil {
		return release, errors.New("нет совместимого переносимого пакета")
	}
	return release, nil
}

func preparePortableUpdate(ctx context.Context, installDir, profileDir string, stage func(context.Context, string) (string, error)) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	layout, err := inspectPortableUpdateLayout(installDir, profileDir, Version)
	if err != nil {
		return "", err
	}
	parent := filepath.Dir(layout.installDir)
	lock, err := lockPortableInstall(parent, filepath.Base(layout.installDir))
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err := sameUpdateDirectory(layout.installInfo, layout.installDir); err != nil {
		return "", err
	}
	workspace, finish, err := makePortableUpdateWorkspace(parent, ".foliowake-prepared-")
	if err != nil {
		return "", fmt.Errorf("рабочая папка обновления: %w", err)
	}
	defer finish(false)
	path, err := stage(ctx, workspace)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := sameUpdateDirectory(layout.installInfo, layout.installDir); err != nil {
		return "", err
	}
	prepared := filepath.Dir(path)
	if filepath.Dir(prepared) != workspace {
		return "", errors.New("выпуск подготовлен вне рабочей папки")
	}
	target := filepath.Join(parent, strings.TrimPrefix(filepath.Base(workspace), "."))
	if err := publishUpdateDirectory(prepared, target); err != nil {
		return "", fmt.Errorf("публикация подготовленного выпуска: %w", err)
	}
	return filepath.Join(target, filepath.Base(path)), nil
}
