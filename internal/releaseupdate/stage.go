package releaseupdate

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const maxPortableArchiveEntries = 2048

type StageProgress struct {
	Phase      string `json:"phase"`
	Downloaded int64  `json:"downloaded,omitempty"`
	Total      int64  `json:"total,omitempty"`
}

// StageVerified распаковывает проверенный выпуск в новый каталог, не открывая профиль.
func StageVerified(ctx context.Context, release Result, directory string) (string, error) {
	return StageVerifiedWithProgress(ctx, release, directory, nil)
}

func StageVerifiedWithProgress(ctx context.Context, release Result, directory string, progress func(StageProgress)) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	return stagePortable(ctx, release, currentPackageTarget(), directory, func(ctx context.Context, release Result, directory string) (string, error) {
		return downloadPortable(ctx, release, directory, true, progress)
	}, progress)
}

// StageVerifiedArchive проверяет копию ZIP в закрытой рабочей папке перед распаковкой.
func StageVerifiedArchive(ctx context.Context, release Result, directory, archivePath string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	verify, err := provenanceVerifier(ctx, release.Version)
	if err != nil {
		return "", err
	}
	return stagePortable(ctx, release, currentPackageTarget(), directory, func(ctx context.Context, release Result, destination string) (string, error) {
		return storePreparedArchive(ctx, release.Package, archivePath, destination, verify)
	}, nil)
}

func storePreparedArchive(ctx context.Context, archive *Package, archivePath, destination string, verify func(context.Context, string) error) (string, error) {
	if archive.Size <= 0 || archive.Size > maxPortableArchiveBytes {
		return "", errors.New("недопустимый размер подготовленного архива")
	}
	info, err := os.Lstat(archivePath)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() != archive.Size {
		return "", errors.New("размер или тип подготовленного архива изменился")
	}
	file, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(info, opened) {
		return "", errors.New("подготовленный архив изменился")
	}
	return storeVerifiedArchive(ctx, file, archive, destination, verify, nil)
}

func stagePortable(ctx context.Context, release Result, target, directory string, download func(context.Context, Result, string) (string, error), progress func(StageProgress)) (string, error) {
	name, _ := portablePackage(release.Version, target)
	if _, valid := releaseVersion(release.Version); !valid || !release.Newer || target == "" || release.Package == nil || release.Package.Name != name {
		return "", errors.New("нет нового совместимого переносимого архива")
	}
	if directory == "" {
		return "", errors.New("укажите каталог для подготовки выпуска")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	directory, err := filepath.Abs(directory)
	if err != nil {
		return "", err
	}
	workspace, err := os.MkdirTemp(directory, "foliowake-staged-")
	if err != nil {
		return "", err
	}
	var published bool
	defer func() {
		if !published {
			_ = os.RemoveAll(workspace)
		}
	}()
	downloadDir := filepath.Join(workspace, ".download")
	if err := os.Mkdir(downloadDir, 0700); err != nil {
		return "", err
	}
	archive, err := download(ctx, release, downloadDir)
	if err != nil {
		return "", err
	}
	if err := os.Rename(archive, filepath.Join(workspace, name)); err != nil {
		return "", err
	}
	if err := os.RemoveAll(downloadDir); err != nil {
		return "", err
	}
	stem := strings.TrimSuffix(name, ".zip")
	preparing := filepath.Join(workspace, ".unpacking")
	if err := os.Mkdir(preparing, 0700); err != nil {
		return "", err
	}
	if progress != nil {
		progress(StageProgress{Phase: "unpacking"})
	}
	if err := unpackPortable(ctx, filepath.Join(workspace, name), preparing, stem, target); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	packageDir := filepath.Join(workspace, stem)
	if err := os.Rename(preparing, packageDir); err != nil {
		return "", err
	}
	published = true
	return packageDir, nil
}

func unpackPortable(ctx context.Context, filename, directory, stem, target string) error {
	archive, err := zip.OpenReader(filename)
	if err != nil {
		return err
	}
	defer archive.Close()
	if len(archive.File) > maxPortableArchiveEntries {
		return errors.New("слишком много файлов в переносимом архиве")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	seen := make(map[string]bool, len(archive.File))
	remaining := uint64(maxPortableArchiveBytes)
	for _, entry := range archive.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		mode := entry.Mode()
		name := strings.TrimSuffix(entry.Name, "/")
		if !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00") || seen[name] {
			return errors.New("недопустимый или повторяющийся путь в переносимом архиве")
		}
		seen[name] = true
		if name == stem && mode.Type() == os.ModeDir {
			continue
		}
		rel, ok := strings.CutPrefix(name, stem+"/")
		if !ok || !filepath.IsLocal(filepath.FromSlash(rel)) {
			return errors.New("файл не принадлежит ожидаемой папке выпуска")
		}
		if mode.Type() == os.ModeDir {
			if err := root.MkdirAll(filepath.FromSlash(rel), 0700); err != nil {
				return err
			}
			continue
		}
		if !mode.IsRegular() || strings.HasSuffix(entry.Name, "/") || entry.UncompressedSize64 > remaining {
			return errors.New("неподдерживаемый тип или размер файла в переносимом архиве")
		}
		remaining -= entry.UncompressedSize64
		if err := root.MkdirAll(filepath.FromSlash(path.Dir(rel)), 0700); err != nil {
			return err
		}
		if err := extractPortableFile(ctx, root, filepath.FromSlash(rel), entry); err != nil {
			return err
		}
	}
	required := []string{"START-HERE.txt", "BUILD-INFO.txt", "CHANGELOG.md"}
	switch target {
	case "darwin-arm64":
		required = append(required, "foliowake", "Foliowake.app/Contents/MacOS/Foliowake", "Foliowake.app/Contents/Info.plist")
	case "linux-amd64", "linux-arm64":
		required = append(required, "foliowake", "foliowake-desktop")
	case "linux-386", "linux-armv7":
		required = append(required, "foliowake", "start-foliowake")
	case "windows-amd64", "windows-arm64":
		required = append(required, "foliowake-cli.exe", "Foliowake.exe")
	case "windows-386":
		required = append(required, "foliowake-cli.exe", "Foliowake.cmd")
	default:
		return errors.New("неизвестная платформа переносимого выпуска")
	}
	for _, name := range required {
		info, err := root.Stat(filepath.FromSlash(name))
		if err != nil || !seen[stem+"/"+name] || !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("в переносимом выпуске отсутствует нужный файл %s", name)
		}
	}
	return nil
}

type stageReader struct {
	context.Context
	io.Reader
}

func (r stageReader) Read(p []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func extractPortableFile(ctx context.Context, root *os.Root, name string, entry *zip.File) error {
	input, err := entry.Open()
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600|entry.Mode()&0100)
	if err != nil {
		return err
	}
	expected := int64(entry.UncompressedSize64)
	written, err := io.Copy(output, io.LimitReader(stageReader{ctx, input}, expected+1))
	if err == nil && written != expected {
		err = errors.New("размер извлечённого файла не совпадает с архивом")
	}
	if err == nil {
		err = output.Sync()
	}
	return errors.Join(err, output.Close())
}
