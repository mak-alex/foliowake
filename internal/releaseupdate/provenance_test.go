package releaseupdate

import (
	"net/http"
	"os"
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
	if _, err := provenanceVerifier(t.Context(), release.Version); err == nil || !strings.Contains(err.Error(), "2.102.0") {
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
			verify, err := provenanceVerifier(t.Context(), release.Version)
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
}

func TestProvenanceRequiresGitHubCLI(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := provenanceVerifier(t.Context(), "0.4.0"); err == nil || !strings.Contains(err.Error(), "2.102.0") {
		t.Fatalf("проверка без GitHub CLI: %v", err)
	}
}
