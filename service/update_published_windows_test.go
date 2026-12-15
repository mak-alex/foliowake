package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"libreshelf/internal/releaseupdate"
)

type windowsPublishedUpdateTransport struct {
	http.RoundTripper
}

func (transport windowsPublishedUpdateTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	const releases = "https://github.com/mak-alex/foliowake/releases"
	// Фиксируем пару выпусков для повторного прогона после выхода следующих версий.
	switch r.URL.String() {
	case "https://api.github.com/repos/mak-alex/foliowake/releases/latest":
		return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody}, nil
	case releases + "/latest":
		return &http.Response{StatusCode: http.StatusFound, Body: http.NoBody,
			Header: http.Header{"Location": {releases + "/tag/v0.3.5"}}}, nil
	default:
		return transport.RoundTripper.RoundTrip(r)
	}
}

func TestWindowsPublishedPortableUpdate(t *testing.T) {
	packages := os.Getenv("FOLIOWAKE_PUBLISHED_WINDOWS_BASELINE")
	if packages == "" {
		t.Skip("требуется распакованный официальный ZIP 0.3.4")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	root, err := realUpdateDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := "windows-" + runtime.GOARCH
	oldName, newName := "foliowake-0.3.4-"+target, "foliowake-0.3.5-"+target
	install := filepath.Join(root, oldName)
	if err := os.CopyFS(install, os.DirFS(filepath.Join(packages, oldName))); err != nil {
		t.Fatal(err)
	}
	cliName := PortableUpdateExecutableName()
	previous := filepath.Join(install, cliName)
	profile := filepath.Join(install, "test profile")
	run := func(binary string, args ...string) []byte {
		t.Helper()
		output, err := exec.CommandContext(ctx, binary, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", filepath.Base(binary), args, err, output)
		}
		return output
	}
	binaryHash := func(path string) []byte {
		t.Helper()
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		hash := sha256.New()
		if _, err := io.Copy(hash, file); err != nil {
			t.Fatal(err)
		}
		return hash.Sum(nil)
	}
	if got := strings.TrimSpace(string(run(previous, "version"))); got != "Foliowake 0.3.4" {
		t.Fatal(got)
	}
	run(previous, "demo", "--data", profile)
	oldBooks := run(previous, "list", "--data", profile)
	if !bytes.Contains(oldBooks, []byte(`"id"`)) {
		t.Fatalf("исходный выпуск не прочитал проверочные книги: %s", oldBooks)
	}
	before := map[string][]byte{}
	for _, name := range []string{"catalog.sqlite", "settings.json"} {
		before[name] = readUpdateRecoveryTestFile(t, filepath.Join(profile, name))
	}
	previousHash := binaryHash(previous)

	defaultTransport := http.DefaultTransport
	http.DefaultTransport = windowsPublishedUpdateTransport{defaultTransport}
	defer func() { http.DefaultTransport = defaultTransport }()
	release, err := releaseupdate.Check(ctx, "0.3.4")
	if err != nil {
		t.Fatal(err)
	}
	if !release.Newer || release.Version != "0.3.5" || release.Notes == "" || release.Package == nil ||
		release.Package.Name != newName+".zip" {
		t.Fatalf("неверный опубликованный выпуск: %+v", release)
	}
	result, err := activatePortableUpdate(ctx, install, profile, "0.3.4", release, releaseupdate.StageVerified)
	if err != nil {
		t.Fatal(err)
	}
	if result.Install != filepath.Join(root, newName) || result.PreviousInstall != install || result.RecoveryProfile == "" {
		t.Fatalf("неверные пути обновления: %+v", result)
	}
	for name, contents := range before {
		if !bytes.Equal(contents, readUpdateRecoveryTestFile(t, filepath.Join(profile, name))) {
			t.Fatalf("профиль изменился до первого запуска нового выпуска: %s", name)
		}
	}
	if !bytes.Equal(previousHash, binaryHash(previous)) {
		t.Fatal("прежний исполняемый файл изменился")
	}

	next := filepath.Join(result.Install, cliName)
	if got := strings.TrimSpace(string(run(next, "version"))); got != "Foliowake 0.3.5" {
		t.Fatal(got)
	}
	run(next, "verify", "--data", profile)
	if newBooks := run(next, "list", "--data", profile); !bytes.Equal(oldBooks, newBooks) {
		t.Fatalf("каталог изменился после обновления:\n%s\n%s", oldBooks, newBooks)
	}
	if err := os.Rename(profile, filepath.Join(root, "upgraded profile")); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(profile, os.DirFS(result.RecoveryProfile)); err != nil {
		t.Fatal(err)
	}
	run(previous, "verify", "--data", profile)
	if restoredBooks := run(previous, "list", "--data", profile); !bytes.Equal(oldBooks, restoredBooks) {
		t.Fatalf("прежний выпуск вернул другой каталог из снимка:\n%s\n%s", oldBooks, restoredBooks)
	}
}
