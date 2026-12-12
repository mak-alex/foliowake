package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type portableUpdateLayout struct {
	installDir, profileDir   string
	installInfo, profileInfo os.FileInfo
	profileEntry             string
}

// CheckPortableUpdateSettingsPath проверяет, что новый выпуск откроет те же настройки.
func CheckPortableUpdateSettingsPath(profileDir, settingsPath string) error {
	if settingsPath == "" {
		return nil
	}
	absolute, err := filepath.Abs(settingsPath)
	if err != nil {
		return err
	}
	standard := filepath.Join(profileDir, "settings.json")
	if absolute == standard {
		return nil
	}
	if runtime.GOOS == "windows" && strings.EqualFold(absolute, standard) {
		actual, actualErr := os.Lstat(absolute)
		expected, expectedErr := os.Lstat(standard)
		if actualErr == nil && expectedErr == nil && actual.Mode().IsRegular() &&
			expected.Mode().IsRegular() && os.SameFile(actual, expected) {
			return nil
		}
	}
	return errors.New("отдельный файл настроек нельзя включить в снимок профиля")
}

// CheckPortableUpdateLayout сверяет пакет и открытый профиль перед предложением установки.
func (a *App) CheckPortableUpdateLayout(installDir string) error {
	if err := CheckPortableUpdateSettingsPath(a.DataDir, a.Settings.Path()); err != nil {
		return err
	}
	layout, err := inspectPortableUpdateLayout(installDir, a.DataDir, Version)
	if err != nil {
		return err
	}
	return layout.preflight(a.ctx)
}

func inspectPortableUpdateLayout(installDir, profileDir, installedVersion string) (layout portableUpdateLayout, err error) {
	layout.installDir, err = realUpdateDirectory(installDir)
	if err != nil {
		return layout, err
	}
	layout.profileDir, err = realUpdateDirectory(profileDir)
	if err != nil {
		return layout, err
	}
	layout.installInfo, err = os.Stat(layout.installDir)
	if err != nil {
		return layout, err
	}
	layout.profileInfo, err = os.Stat(layout.profileDir)
	if err != nil {
		return layout, err
	}
	if !layout.installInfo.IsDir() || !layout.profileInfo.IsDir() {
		return layout, errors.New("установка и профиль должны быть каталогами")
	}
	if checkUpdateRecoveryParent(layout.profileInfo, layout.installDir) != nil {
		return layout, errors.New("профиль не должен совпадать с установкой или содержать её")
	}
	if updateSourceHasAncestor(layout.profileDir, layout.installInfo) {
		relative, err := filepath.Rel(layout.installDir, layout.profileDir)
		if err != nil || relative == "." || !filepath.IsLocal(relative) {
			return layout, errors.New("не удалось однозначно определить папку вложенного профиля")
		}
		layout.profileEntry, _, _ = strings.Cut(relative, string(filepath.Separator))
	} else {
		absolute, err := filepath.Abs(profileDir)
		if err != nil {
			return layout, err
		}
		if updateSourceHasAncestor(absolute, layout.installInfo) {
			return layout, errors.New("путь профиля выходит из каталога установки через ссылку")
		}
	}
	return layout, validatePortableInstall(layout.installDir, installedVersion)
}

func (layout portableUpdateLayout) preflight(ctx context.Context) error {
	profile, err := os.OpenRoot(layout.profileDir)
	if err != nil {
		return err
	}
	defer profile.Close()
	return layout.checkSetup(ctx, profile)
}

func (layout portableUpdateLayout) checkSetup(ctx context.Context, profile *os.Root) error {
	profileInfo, err := profile.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(profileInfo, layout.profileInfo) {
		return errors.New("каталог профиля переместился во время подготовки обновления")
	}
	if err := checkPortableUpdateSources(ctx, profile, layout); err != nil {
		return err
	}
	return checkPortableInstallEntries(layout.installDir, layout.profileEntry)
}

func (layout portableUpdateLayout) allowsSource(path string) bool {
	if !updateSourceInsideInstall(path, layout.installInfo) {
		return true
	}
	if layout.profileEntry == "" {
		return false
	}
	// Отсутствующий файл может появиться в профиле позже, но висячая ссылка не подтверждает его путь.
	for ancestor := filepath.Clean(path); ; ancestor = filepath.Dir(ancestor) {
		resolved, err := filepath.EvalSymlinks(ancestor)
		if err == nil {
			return updateSourceHasAncestor(resolved, layout.profileInfo)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return false
		}
		if _, err := os.Lstat(ancestor); !errors.Is(err, os.ErrNotExist) || ancestor == filepath.Dir(ancestor) {
			return false
		}
	}
}
