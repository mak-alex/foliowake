package releaseupdate

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	published035Bundle = "https://github.com/" + repository + "/attestations/80473854/download"
	published035SHA256 = "91be04c6e73923333ff7eab8b7dfac54a601936a07deb6ad88dd312484f9567c"
)

func provenanceVerifier(ctx context.Context, release Result) (func(context.Context, string) error, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var fallback []string
	if runtime.GOOS == "darwin" {
		fallback = []string{"/opt/homebrew/bin/gh", "/usr/local/bin/gh"}
	}
	gh, err := findGitHubCLI(fallback...)
	if err != nil {
		return nil, errors.New("для проверки происхождения установите GitHub CLI версии 2.102.0 или новее")
	}
	versionCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(versionCtx, gh, "--version").Output()
	if contextErr := ctx.Err(); contextErr != nil {
		return nil, contextErr
	}
	fields := strings.Fields(string(output))
	if err != nil || len(fields) < 3 || fields[0] != "gh" || fields[1] != "version" {
		return nil, errors.New("не удалось определить версию GitHub CLI")
	}
	installed, ok := releaseVersion(fields[2])
	if !ok || newer([3]uint64{2, 102, 0}, installed) {
		return nil, errors.New("для проверки происхождения обновите GitHub CLI до версии 2.102.0 или новее")
	}

	ref := "refs/tags/v" + release.Version
	identity := "https://github.com/" + repository + "/.github/workflows/release.yml@" + ref
	name, address := portablePackage(release.Version, currentPackageTarget())
	published035 := release.Version == "0.3.5" && release.URL == releases+"/tag/v0.3.5" &&
		release.Package != nil && release.Package.Name == name && release.Package.URL == address
	return func(ctx context.Context, path string) error {
		args := []string{"attestation", "verify",
			"--hostname", "github.com", "--repo", repository,
			"--cert-identity", identity, "--source-ref", ref,
			"--deny-self-hosted-runners"}
		if published035 {
			bundle, err := fetchPublished035Bundle(ctx, filepath.Dir(path))
			if err != nil {
				return err
			}
			defer os.Remove(bundle)
			args = append(args, "--bundle", bundle)
		}
		command := exec.CommandContext(ctx, gh, append(args, "--", path)...)
		command.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1")
		err := command.Run()
		if contextErr := ctx.Err(); contextErr != nil {
			return contextErr
		}
		if err != nil {
			if published035 {
				return errors.New("GitHub CLI не подтвердил архив по опубликованной аттестации 0.3.5")
			}
			return errors.New("GitHub CLI не подтвердил происхождение архива. Проверьте вход на github.com и наличие подтверждения у выпуска")
		}
		return nil
	}, nil
}

func fetchPublished035Bundle(ctx context.Context, directory string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, published035Bundle, nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub вернул HTTP %d при загрузке аттестации 0.3.5", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxReply+1))
	if err != nil {
		return "", err
	}
	// Точный хеш закрепляет аттестацию исходного репозитория вне зависимости от его текущего имени.
	if len(body) > maxReply || fmt.Sprintf("%x", sha256.Sum256(body)) != published035SHA256 {
		return "", errors.New("SHA-256 публичной аттестации 0.3.5 не совпадает")
	}
	file, err := os.CreateTemp(directory, ".attestation-*.json")
	if err != nil {
		return "", err
	}
	_, writeErr := file.Write(body)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

func findGitHubCLI(fallback ...string) (string, error) {
	path, err := exec.LookPath("gh")
	if !errors.Is(err, exec.ErrNotFound) {
		return path, err
	}
	// Finder может запустить приложение без каталогов Homebrew в PATH.
	for _, candidate := range fallback {
		if path, err := exec.LookPath(candidate); err == nil {
			return path, nil
		}
	}
	return "", err
}
