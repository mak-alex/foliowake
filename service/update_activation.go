package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go/version"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"libreshelf/config"
	"libreshelf/instance"
	"libreshelf/internal/releaseupdate"
	"libreshelf/source"

	"golang.org/x/text/unicode/norm"
)

// PortableUpdateResult содержит сохранённые данные для возврата к прежней версии.
type PortableUpdateResult struct {
	Install         string
	PreviousInstall string
	RecoveryProfile string
}

// ActivatePortableUpdate проверяет и публикует новый переносимый выпуск.
func ActivatePortableUpdate(ctx context.Context, installDir, profileDir string, release releaseupdate.Result) (PortableUpdateResult, error) {
	return activatePortableUpdate(ctx, installDir, profileDir, Version, release, releaseupdate.StageVerified)
}

// ActivatePreparedPortableUpdate повторно проверяет готовый ZIP перед заменой установки.
func ActivatePreparedPortableUpdate(ctx context.Context, installDir, profileDir, expected, prepared string) (PortableUpdateResult, error) {
	release, err := requestedPortableRelease(ctx, expected)
	if err != nil {
		return PortableUpdateResult{}, err
	}
	prepared, err = realUpdateDirectory(prepared)
	if err != nil {
		return PortableUpdateResult{}, err
	}
	parent := filepath.Dir(prepared)
	if filepath.Dir(parent) != filepath.Dir(installDir) || !strings.HasPrefix(filepath.Base(parent), "foliowake-prepared-") ||
		filepath.Base(prepared) != strings.TrimSuffix(release.Package.Name, ".zip") {
		return PortableUpdateResult{}, errors.New("папка подготовленного выпуска изменилась")
	}
	archive := filepath.Join(parent, release.Package.Name)
	return activatePortableUpdate(ctx, installDir, profileDir, Version, release, func(ctx context.Context, release releaseupdate.Result, destination string) (string, error) {
		return releaseupdate.StageVerifiedArchive(ctx, release, destination, archive)
	})
}

func activatePortableUpdate(ctx context.Context, installDir, profileDir, installedVersion string, release releaseupdate.Result, stage func(context.Context, releaseupdate.Result, string) (string, error)) (result PortableUpdateResult, err error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return result, errors.New("установка переносимого обновления доступна на macOS, Linux и Windows")
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if !release.Newer || version.Compare("go"+release.Version, "go"+installedVersion) <= 0 || release.Package == nil {
		return result, errors.New("нет нового переносимого выпуска для установки")
	}
	installDir, err = realUpdateDirectory(installDir)
	if err != nil {
		return result, err
	}
	profileDir, err = realUpdateDirectory(profileDir)
	if err != nil {
		return result, err
	}
	installInfo, err := os.Stat(installDir)
	if err != nil {
		return result, err
	}
	profileInfo, err := os.Stat(profileDir)
	if err != nil {
		return result, err
	}
	if !installInfo.IsDir() || !profileInfo.IsDir() {
		return result, errors.New("установка и профиль должны быть каталогами")
	}
	if checkUpdateRecoveryParent(profileInfo, installDir) != nil || checkUpdateRecoveryParent(installInfo, profileDir) != nil {
		return result, errors.New("каталоги установки и профиля должны находиться отдельно друг от друга")
	}
	if err := validatePortableInstall(installDir, installedVersion); err != nil {
		return result, err
	}
	parent := filepath.Dir(installDir)
	admin, err := lockPortableInstall(parent, filepath.Base(installDir))
	if err != nil {
		return result, err
	}
	defer admin.Close()
	if err := sameUpdateDirectory(installInfo, installDir); err != nil {
		return result, err
	}

	err = withUpdateProfile(profileDir, func(profile *os.Root) error {
		locked, err := profile.Stat(".")
		if err != nil {
			return err
		}
		if !os.SameFile(profileInfo, locked) {
			return errors.New("каталог профиля переместился до получения блокировки")
		}
		checkSetup := func() error {
			if err := checkPortableUpdateSources(ctx, profile, installDir, installInfo); err != nil {
				return err
			}
			return checkPortableInstallEntries(installDir)
		}
		if err := checkSetup(); err != nil {
			return err
		}
		workspace, finish, err := makePortableUpdateWorkspace(parent, ".foliowake-update-")
		if err != nil {
			return err
		}
		keep := false
		defer func() { finish(keep) }()
		stageDir := filepath.Join(workspace, "stage")
		if err := os.Mkdir(stageDir, 0700); err != nil {
			return err
		}
		candidate, err := stage(ctx, release, stageDir)
		if err != nil {
			return err
		}
		previous := filepath.Join(workspace, "previous-install")
		if err := publishUpdateDirectory(candidate, previous); err != nil {
			return err
		}
		if err := os.RemoveAll(stageDir); err != nil {
			return err
		}
		recovery := filepath.Join(workspace, "recovery-profile")
		if err := prepareUpdateRecovery(ctx, profile, recovery); err != nil {
			return fmt.Errorf("снимок профиля: %w", err)
		}
		if err := verifyPortableCandidate(ctx, previous, recovery, release.Version); err != nil {
			return err
		}

		// После обмена прежняя версия занимает место подготовленного выпуска.
		if runtime.GOOS != "windows" {
			if err := syncPortableDirectories(ctx, previous); err != nil {
				return err
			}
		}
		if err := sameUpdateDirectory(installInfo, installDir); err != nil {
			return err
		}
		if err := sameUpdateDirectory(profileInfo, profile.Name()); err != nil {
			return err
		}
		if err := checkSetup(); err != nil {
			return err
		}
		if runtime.GOOS == "windows" {
			target := filepath.Join(parent, filepath.Base(candidate))
			result, err = publishPortableUpdateBesideInstall(ctx, previous, target, installDir, recovery)
			keep = err == nil
			return err
		}
		syncParents := func() error { return errors.Join(syncUpdateRecoveryPath(workspace), syncUpdateRecoveryPath(parent)) }
		if err := syncParents(); err != nil {
			return err
		}
		swapped, attempted, err := exchangePortableInstall(ctx, previous, installDir, syncParents)
		if attempted {
			keep = true
			result.RecoveryProfile = recovery
		}
		if swapped {
			result.Install = installDir
			result.PreviousInstall = previous
		}
		if err != nil && attempted {
			return fmt.Errorf("снимок профиля сохранён в %s: %w", recovery, err)
		}
		return err
	})
	return result, err
}

func publishPortableUpdateBesideInstall(ctx context.Context, staged, target, current, recovery string) (PortableUpdateResult, error) {
	if err := ctx.Err(); err != nil {
		return PortableUpdateResult{}, err
	}
	// Публикуем новую папку единственным переименованием, оставляя прежнюю доступной.
	if err := publishUpdateDirectory(staged, target); err != nil {
		return PortableUpdateResult{}, fmt.Errorf("публикация обновления в %s: %w", target, err)
	}
	return PortableUpdateResult{Install: target, PreviousInstall: current, RecoveryProfile: recovery}, nil
}

func checkPortableUpdateSources(ctx context.Context, profile *os.Root, installDir string, install os.FileInfo) error {
	settings, err := profile.Open("settings.json")
	if err != nil {
		return err
	}
	defer settings.Close()
	var inventory struct {
		Sources []source.Definition `json:"sources"`
	}
	if err := json.NewDecoder(settings).Decode(&inventory); err != nil {
		return fmt.Errorf("проверка путей источников: %w", err)
	}
	for _, def := range inventory.Sources {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !def.Enabled || (def.Kind != "files" && def.Kind != "inpx") || strings.TrimSpace(def.Path) == "" {
			continue
		}
		if !filepath.IsAbs(def.Path) {
			return fmt.Errorf("у источника %q относительный путь; укажите абсолютный путь к книгам или индексу вне пакета", def.ID)
		}

		var archiveRoot, treeRoot string
		if def.Kind == "inpx" {
			archiveRoot = def.ArchiveRoot
			if archiveRoot == "" {
				archiveRoot = filepath.Dir(def.Path)
			} else if !filepath.IsAbs(archiveRoot) {
				return fmt.Errorf("у источника %q относительный каталог архивов; укажите абсолютный путь к папке архивов вне пакета", def.ID)
			}
			treeRoot = archiveRoot
		} else if def.Recursive {
			treeRoot = def.Path
		}

		if updateSourceInsideInstall(def.Path, install) || updateSourceInsideInstall(archiveRoot, install) {
			return fmt.Errorf("источник %q использует каталог установки; файлы источника должны находиться вне пакета", def.ID)
		}
		if treeRoot != "" {
			if info, err := os.Stat(treeRoot); err == nil && info.IsDir() && updateSourceHasAncestor(installDir, info) {
				return fmt.Errorf("источник %q охватывает каталог установки; перенесите установку за пределы папки источника или укажите отдельную папку книг", def.ID)
			}
		}
	}
	return nil
}

func updateSourceInsideInstall(path string, install os.FileInfo) bool {
	if path == "" {
		return false
	}
	absolute := filepath.Clean(path)
	// Учитываем и путь, который исчезнет при обмене, и цель внешней ссылки.
	if updateSourceHasAncestor(absolute, install) {
		return true
	}
	for ancestor := absolute; ; ancestor = filepath.Dir(ancestor) {
		if resolved, err := filepath.EvalSymlinks(ancestor); err == nil {
			return resolved != ancestor && updateSourceHasAncestor(resolved, install)
		}
		if ancestor == filepath.Dir(ancestor) {
			return false
		}
	}
}

func updateSourceHasAncestor(path string, install os.FileInfo) bool {
	for ancestor := path; ; ancestor = filepath.Dir(ancestor) {
		if info, err := os.Stat(ancestor); err == nil && os.SameFile(info, install) {
			return true
		}
		if ancestor == filepath.Dir(ancestor) {
			return false
		}
	}
}

func realUpdateDirectory(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("укажите каталог переносимой установки и закрытый профиль")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

// PortableUpdateExecutableName возвращает имя CLI в переносимом выпуске.
func PortableUpdateExecutableName() string {
	if runtime.GOOS == "windows" {
		return "foliowake-cli.exe"
	}
	return "foliowake"
}

func validatePortableInstall(path, installedVersion string) error {
	if path == filepath.Dir(path) {
		return errors.New("укажите каталог распакованной переносимой установки")
	}
	name := PortableUpdateExecutableName()
	exe, err := os.Lstat(filepath.Join(path, name))
	if err != nil || !exe.Mode().IsRegular() || (runtime.GOOS != "windows" && exe.Mode().Perm()&0100 == 0) {
		return fmt.Errorf("в каталоге переносимой установки отсутствует исполняемый файл %s", name)
	}
	marker := filepath.Join(path, "BUILD-INFO.txt")
	info, err := os.Lstat(marker)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("в каталоге отсутствует BUILD-INFO.txt переносимой установки")
	}
	file, err := os.Open(marker)
	if err != nil {
		return err
	}
	defer file.Close()
	first, err := io.ReadAll(io.LimitReader(file, 128))
	if err != nil {
		return err
	}
	if !strings.HasPrefix(string(first), "Foliowake "+installedVersion+" · "+runtime.GOOS+"-") {
		return errors.New("BUILD-INFO.txt не соответствует запущенной переносимой версии")
	}
	return nil
}

func checkPortableInstallEntries(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	// Штатный состав верхнего уровня архива определяет build-releases.sh.
	for _, entry := range entries {
		var allowed bool
		switch entry.Name() {
		case "docs":
			allowed = entry.IsDir()
		case "Foliowake.app":
			allowed = runtime.GOOS == "darwin" && entry.IsDir()
		case "foliowake.png":
			allowed = runtime.GOOS == "linux" && entry.Type().IsRegular()
		case "foliowake-desktop":
			allowed = runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64") && entry.Type().IsRegular()
		case "start-foliowake":
			allowed = runtime.GOOS == "linux" && (runtime.GOARCH == "386" || runtime.GOARCH == "arm") && entry.Type().IsRegular()
		case "foliowake-cli.exe":
			allowed = runtime.GOOS == "windows" && entry.Type().IsRegular()
		case "Foliowake.exe":
			allowed = runtime.GOOS == "windows" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64") && entry.Type().IsRegular()
		case "Foliowake.cmd", "foliowake.ico":
			allowed = runtime.GOOS == "windows" && runtime.GOARCH == "386" && entry.Type().IsRegular()
		case "foliowake", "BUILD-INFO.txt", "START-HERE.txt", "CHANGELOG.md", "LICENSE", ".DS_Store":
			allowed = entry.Type().IsRegular()
		}
		if !allowed {
			return fmt.Errorf("в каталоге установки есть нестандартный файл или папка %q; перенесите их за пределы распакованного пакета", entry.Name())
		}
	}
	return nil
}

func lockPortableInstall(parent, name string) (*instance.Lock, error) {
	key := sha256.Sum256([]byte(norm.NFC.String(strings.ToLower(name))))
	path := filepath.Join(parent, fmt.Sprintf(".foliowake-update-lock-%x", key[:16]))
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("блокировка обновления должна находиться в отдельном каталоге")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, errors.New("каталог блокировки обновления изменился")
	}
	file, err := root.OpenFile("instance.lock", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		if err := file.Close(); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	return instance.AcquireExisting(root)
}

func sameUpdateDirectory(before os.FileInfo, path string) error {
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(before, current) {
		return fmt.Errorf("каталог переместился во время подготовки обновления: %s", path)
	}
	return nil
}

func verifyPortableCandidate(ctx context.Context, candidate, recovery, expected string) error {
	probe, err := os.MkdirTemp(filepath.Dir(recovery), ".verify-profile-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(probe)
	snapshot, err := os.OpenRoot(recovery)
	if err != nil {
		return err
	}
	defer snapshot.Close()
	for _, name := range []string{"catalog.sqlite", "settings.json"} {
		if err := copyUpdateRecoveryFile(ctx, snapshot, name, filepath.Join(probe, name)); err != nil {
			return err
		}
	}
	settings, err := config.Open(filepath.Join(probe, "settings.json"))
	if err != nil {
		return err
	}
	// Проверка каталога не должна запускать операции с оригиналами книг.
	if err := settings.Update(func(c *config.Config) error {
		c.Indexing.WatchIntervalSeconds = 0
		for i := range c.Sources {
			c.Sources[i].MaintainINPX = false
		}
		return nil
	}); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	exe := filepath.Join(candidate, PortableUpdateExecutableName())
	run := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir = probe
		cmd.WaitDelay = 5 * time.Second
		return cmd
	}
	versionCmd := run("version")
	var output portableVersionOutput
	versionCmd.Stdout = &output
	err = versionCmd.Run()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err != nil || strings.TrimSpace(string(output)) != "Foliowake "+expected {
		return errors.New("подготовленный исполняемый файл не подтвердил ожидаемую версию")
	}
	err = run("verify", "--data", probe).Run()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err != nil {
		return fmt.Errorf("новый выпуск не подтвердил целостность копии профиля: %w", err)
	}
	return nil
}

type portableVersionOutput []byte

func (output *portableVersionOutput) Write(data []byte) (int, error) {
	if len(data) > 128-len(*output) {
		return 0, errors.New("слишком длинный ответ проверки версии")
	}
	*output = append(*output, data...)
	return len(data), nil
}

func syncPortableDirectories(ctx context.Context, root string) error {
	var dirs []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			dirs = append(dirs, path)
		}
		return ctx.Err()
	})
	if err != nil {
		return err
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := syncUpdateRecoveryPath(dirs[i]); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func exchangePortableInstall(ctx context.Context, previous, current string, syncParents func() error) (swapped, attempted bool, err error) {
	if err := ctx.Err(); err != nil {
		return false, false, err
	}
	if err := exchangeBackupProfile(previous, current); err != nil {
		return false, false, fmt.Errorf("переключение переносимой установки: %w", err)
	}
	if err := errors.Join(syncParents(), ctx.Err()); err != nil {
		if rollback := exchangeBackupProfile(previous, current); rollback != nil {
			return true, true, errors.Join(err, fmt.Errorf("не удалось вернуть предыдущую установку из %s: %w", previous, rollback))
		}
		return false, true, errors.Join(err, syncParents())
	}
	return true, true, nil
}
