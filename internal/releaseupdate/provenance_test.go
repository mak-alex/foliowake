package releaseupdate

import (
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDownloadPublishesOnlyAfterProvenanceVerification(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("проверочный скрипт GitHub CLI требует /bin/sh")
	}
	tools := t.TempDir()
	gh := filepath.Join(tools, "gh")
	log := filepath.Join(tools, "verify-args")
	if err := os.WriteFile(gh, []byte(`#!/bin/sh
if [ "$1" = "--version" ]; then
  printf 'gh version %s\n' "$TEST_GH_VERSION"
  exit 0
fi
[ "$GH_PROMPT_DISABLED" = "1" ] || exit 125
printf '%s\n' "$@" > "$TEST_GH_LOG"
exit "$TEST_GH_STATUS"
`), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools)
	t.Setenv("TEST_GH_LOG", log)
	t.Setenv("TEST_GH_VERSION", "2.101.0")
	release := downloadFixture()
	if _, err := provenanceVerifier(t.Context(), release); err == nil || !strings.Contains(err.Error(), "2.102.0") {
		t.Fatalf("старый GitHub CLI принят: %v", err)
	}
	t.Setenv("TEST_GH_VERSION", "2.102.0")
	client := &http.Client{Transport: testTransport(func(*http.Request) (*http.Response, error) {
		return assetResponse(http.StatusOK, downloadTestBytes, release.Package.Size), nil
	})}
	for _, status := range []string{"1", "0"} {
		t.Run(status, func(t *testing.T) {
			t.Setenv("TEST_GH_STATUS", status)
			directory := t.TempDir()
			verify, err := provenanceVerifier(t.Context(), release)
			if err != nil {
				t.Fatal(err)
			}
			path, err := download(t.Context(), client, release, downloadTestTarget, directory, verify, nil)
			files, readErr := os.ReadDir(directory)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if status == "1" {
				if err == nil || path != "" || len(files) != 0 {
					t.Fatalf("неподтверждённый архив сохранён: %q, %v, %v", path, files, err)
				}
				return
			}
			if err != nil || filepath.Base(path) != release.Package.Name || len(files) != 1 {
				t.Fatalf("подтверждённый архив: %q, %v, %v", path, files, err)
			}
			args, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			expected := "attestation\nverify\n--hostname\ngithub.com\n--repo\nmak-alex/foliowake\n" +
				"--cert-identity\nhttps://github.com/mak-alex/foliowake/.github/workflows/release.yml@refs/tags/v0.4.0\n" +
				"--source-ref\nrefs/tags/v0.4.0\n--deny-self-hosted-runners\n--\n"
			if !strings.HasPrefix(string(args), expected+filepath.Dir(path)+string(filepath.Separator)) || !strings.HasSuffix(string(args), ".part\n") {
				t.Fatalf("проверен неверный файл или источник: %s", args)
			}
		})
	}

	t.Run("закреплённая аттестация только для официального 0.3.5", func(t *testing.T) {
		t.Setenv("TEST_GH_STATUS", "1")
		transport := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = transport })
		bundleRequests := 0
		http.DefaultTransport = testTransport(func(request *http.Request) (*http.Response, error) {
			if request.URL.String() != published035Bundle || request.Header.Get("Authorization") != "" {
				t.Fatalf("неверный запрос публичной аттестации: %s", request.URL.Host)
			}
			bundleRequests++
			return assetResponse(http.StatusOK, `{"mediaType":"unverified bundle"}`, -1), nil
		})
		official := downloadFixture()
		official.Version = "0.3.5"
		official.URL = releases + "/tag/v0.3.5"
		official.Package.Name, official.Package.URL = portablePackage(official.Version, currentPackageTarget())
		for _, test := range []struct {
			label string
			url   string
			body  string
			calls int
			cause string
		}{
			{"подменённая аттестация", official.URL, downloadTestBytes, 1, "SHA-256 публичной аттестации"},
			{"подменённый архив", official.URL, strings.Repeat("x", len(downloadTestBytes)), 0, "SHA-256 архива"},
			{"другой репозиторий", "https://github.com/other/project/releases/tag/v0.3.5", downloadTestBytes, 0, "Проверьте вход"},
			{"локальный выпуск", "", downloadTestBytes, 0, "Проверьте вход"},
		} {
			t.Run(test.label, func(t *testing.T) {
				bundleRequests = 0
				release := official
				release.URL = test.url
				directory := t.TempDir()
				verify, err := provenanceVerifier(t.Context(), release)
				if err != nil {
					t.Fatal(err)
				}
				client := &http.Client{Transport: testTransport(func(*http.Request) (*http.Response, error) {
					return assetResponse(http.StatusOK, test.body, release.Package.Size), nil
				})}
				path, err := download(t.Context(), client, release, currentPackageTarget(), directory, verify, nil)
				files, readErr := os.ReadDir(directory)
				if path != "" || err == nil || !strings.Contains(err.Error(), test.cause) || readErr != nil || len(files) != 0 || bundleRequests != test.calls {
					t.Fatalf("архив %q, ошибка %v, файлы %v (%v), запросов аттестации %d", path, err, files, readErr, bundleRequests)
				}
			})
		}
	})
}

func TestGitHubCLIFallbackPreservesPATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("проверяется исполняемый файл Unix")
	}
	shell := t.TempDir()
	homebrew := filepath.Join(t.TempDir(), "gh")
	if err := os.WriteFile(homebrew, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shell)
	if _, err := findGitHubCLI(); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("GitHub CLI найден вне PATH без разрешённого каталога: %v", err)
	}
	if got, err := findGitHubCLI(filepath.Join(shell, "missing"), homebrew); err != nil || got != homebrew || os.Getenv("PATH") != shell {
		t.Fatalf("поиск в фиксированном каталоге: %s, %v", got, err)
	}
	preferred := filepath.Join(shell, "gh")
	if err := os.WriteFile(preferred, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if got, err := findGitHubCLI(homebrew); err != nil || got != preferred {
		t.Fatalf("переопределён явный PATH: %s, %v", got, err)
	}
	t.Chdir(shell)
	t.Setenv("PATH", ".")
	if _, err := findGitHubCLI(homebrew); !errors.Is(err, exec.ErrDot) {
		t.Fatalf("поиск не сохранил отказ для текущей папки: %v", err)
	}
}
