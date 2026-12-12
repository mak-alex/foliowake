package releaseupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const maxPortableArchiveBytes = 512 << 20

var errDownloadRedirect = errors.New("GitHub перенаправил загрузку на неожиданный адрес")

// Download сохраняет проверенный архив в новом каталоге внутри directory.
func Download(ctx context.Context, release Result, directory string) (string, error) {
	return downloadPortable(ctx, release, directory, false, nil)
}

// DownloadVerified дополнительно проверяет происхождение файла до публикации.
func DownloadVerified(ctx context.Context, release Result, directory string) (string, error) {
	return downloadPortable(ctx, release, directory, true, nil)
}

func downloadPortable(ctx context.Context, release Result, directory string, verifyProvenance bool, progress func(StageProgress)) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var verify func(context.Context, string) error
	if verifyProvenance {
		var err error
		verify, err = provenanceVerifier(ctx, release.Version)
		if err != nil {
			return "", err
		}
	}
	return download(ctx, &http.Client{CheckRedirect: checkDownloadRedirect}, release, currentPackageTarget(), directory, verify, progress)
}

func checkDownloadRedirect(request *http.Request, previous []*http.Request) error {
	target := request.URL
	if len(previous) == 1 && target.Scheme == "https" && target.User == nil && target.Fragment == "" &&
		(target.Host == "release-assets.githubusercontent.com" || target.Host == "objects.githubusercontent.com") {
		request.Header.Del("Referer")
		return nil
	}
	return errDownloadRedirect
}

func download(ctx context.Context, client *http.Client, release Result, target, directory string, verify func(context.Context, string) error, progress func(StageProgress)) (string, error) {
	archive := release.Package
	if !release.Newer || archive == nil || target == "" {
		return "", errors.New("нет нового совместимого переносимого архива")
	}
	name, address := portablePackage(release.Version, target)
	if _, valid := releaseVersion(release.Version); !valid || archive.Name != name || archive.URL != address ||
		archive.Size <= 0 || archive.Size > maxPortableArchiveBytes || !digestPattern.MatchString("sha256:"+archive.SHA256) {
		return "", errors.New("некорректные сведения о переносимом архиве GitHub")
	}
	if directory == "" {
		return "", errors.New("укажите каталог для сохранения архива")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("Accept-Encoding", "identity")
	if progress != nil {
		progress(StageProgress{Phase: "downloading", Total: archive.Size})
	}
	response, err := client.Do(request)
	if err != nil {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if errors.Is(err, errDownloadRedirect) {
			return "", errDownloadRedirect
		}
		// Ошибка транспорта может содержать подписанный адрес GitHub CDN.
		return "", errors.New("не удалось скачать архив из GitHub. Проверьте подключение")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub вернул HTTP %d при скачивании архива", response.StatusCode)
	}
	if response.ContentLength >= 0 && response.ContentLength != archive.Size {
		return "", errors.New("размер архива отличается от указанного GitHub")
	}
	return storeVerifiedArchive(ctx, response.Body, archive, directory, verify, progress)
}

func storeVerifiedArchive(ctx context.Context, input io.Reader, archive *Package, directory string, verify func(context.Context, string) error, progress func(StageProgress)) (string, error) {
	dir, err := os.MkdirTemp(directory, "foliowake-update-")
	if err != nil {
		return "", err
	}
	published := false
	defer func() {
		if !published {
			_ = os.Remove(dir)
		}
	}()
	file, err := os.CreateTemp(dir, ".archive-*.part")
	if err != nil {
		return "", err
	}
	defer func() {
		_ = file.Close()
		if !published {
			_ = os.Remove(file.Name())
		}
	}()

	hash := sha256.New()
	writer := io.MultiWriter(file, hash)
	if progress != nil {
		writer = io.MultiWriter(writer, &downloadProgress{report: progress, total: archive.Size})
	}
	size, err := io.Copy(writer, io.LimitReader(stageReader{ctx, input}, archive.Size+1))
	if contextErr := ctx.Err(); contextErr != nil {
		return "", contextErr
	}
	if err != nil {
		return "", fmt.Errorf("не удалось сохранить архив: %w", err)
	}
	if progress != nil {
		progress(StageProgress{Phase: "verifying"})
	}
	if size != archive.Size {
		return "", errors.New("размер архива отличается от указанного GitHub")
	}
	if hex.EncodeToString(hash.Sum(nil)) != archive.SHA256 {
		return "", errors.New("SHA-256 архива не совпадает со значением GitHub")
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if verify != nil {
		if err := verify(ctx, file.Name()); err != nil {
			return "", err
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
	path := filepath.Join(dir, archive.Name)
	if err := os.Rename(file.Name(), path); err != nil {
		return "", err
	}
	published = true
	return path, nil
}

type downloadProgress struct {
	report          func(StageProgress)
	received, total int64
}

func (p *downloadProgress) Write(data []byte) (int, error) {
	p.received += int64(len(data))
	p.report(StageProgress{Phase: "downloading", Downloaded: min(p.received, p.total), Total: p.total})
	return len(data), nil
}
