package releaseupdate

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

func provenanceVerifier(ctx context.Context, version string) (func(context.Context, string) error, error) {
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

	ref := "refs/tags/v" + version
	identity := "https://github.com/" + repository + "/.github/workflows/release.yml@" + ref
	return func(ctx context.Context, path string) error {
		command := exec.CommandContext(ctx, gh, "attestation", "verify",
			"--hostname", "github.com", "--repo", repository,
			"--cert-identity", identity, "--source-ref", ref,
			"--deny-self-hosted-runners", "--", path)
		command.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1")
		err := command.Run()
		if contextErr := ctx.Err(); contextErr != nil {
			return contextErr
		}
		if err != nil {
			return errors.New("GitHub CLI не подтвердил происхождение архива. Проверьте вход на github.com и наличие подтверждения у выпуска")
		}
		return nil
	}, nil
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
