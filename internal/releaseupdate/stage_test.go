package releaseupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const stageTestTarget = "linux-386"

func TestStageVerifiedPackage(t *testing.T) {
	dir := t.TempDir()
	installation := filepath.Join(dir, "current")
	if err := os.Mkdir(installation, 0700); err != nil {
		t.Fatal(err)
	}
	active := filepath.Join(installation, "foliowake")
	if err := os.WriteFile(active, []byte("installed version"), 0700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(installation, "profile.sqlite")
	if err := os.WriteFile(profile, []byte("library"), 0600); err != nil {
		t.Fatal(err)
	}
	release, archive := stageFixture(t)
	verified := 0
	var phases []StageProgress
	progress := func(event StageProgress) { phases = append(phases, event) }
	download := stageFixtureDownloader(archive, func(context.Context, string) error {
		verified++
		return nil
	}, progress)
	first, err := stagePortable(t.Context(), release, stageTestTarget, dir, download, progress)
	if err != nil {
		t.Fatal(err)
	}
	if want := []StageProgress{
		{Phase: "downloading", Total: release.Package.Size},
		{Phase: "downloading", Downloaded: release.Package.Size, Total: release.Package.Size},
		{Phase: "verifying"},
		{Phase: "unpacking"},
	}; !slices.Equal(phases, want) {
		t.Fatalf("неверный ход подготовки: %+v", phases)
	}
	second, err := stagePortable(t.Context(), release, stageTestTarget, dir, download, nil)
	if err != nil || first == second || verified != 2 {
		t.Fatalf("подготовлено %q и %q, проверок %d, ошибка %v", first, second, verified, err)
	}
	for name, want := range map[string]string{
		profile: "library",
		active:  "installed version",
		filepath.Join(first, "docs", "INSTALL.md"):               "docs/INSTALL.md",
		filepath.Join(first, "foliowake"):                        "foliowake",
		filepath.Join(filepath.Dir(first), release.Package.Name): string(archive),
	} {
		if got, err := os.ReadFile(name); err != nil || string(got) != want {
			t.Fatalf("содержимое %q изменилось: %v", name, err)
		}
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(first, "start-foliowake"))
		if err != nil || info.Mode()&0100 == 0 {
			t.Fatalf("не сохранено право запуска: %v", err)
		}
	}
	files, err := os.ReadDir(filepath.Dir(first))
	if err != nil || len(files) != 2 {
		t.Fatalf("в подготовленном выпуске остались временные файлы: %v (%v)", files, err)
	}
}

func TestStageRejectsBadPackages(t *testing.T) {
	for _, test := range []struct {
		name      string
		paths     []string
		badHash   bool
		untrusted bool
		cancel    bool
	}{
		{name: "wrong archive digest", badHash: true},
		{name: "attestation missing", untrusted: true},
		{name: "cancelled after verification", cancel: true},
		{name: "parent traversal", paths: []string{"../outside"}},
		{name: "duplicate path", paths: []string{"foliowake"}},
		{name: "symbolic link", paths: []string{"symlink"}},
		{name: "missing CLI", paths: []string{"omit:foliowake"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			release, archive := stageFixture(t, test.paths...)
			if test.badHash {
				release.Package.SHA256 = strings.Repeat("0", 64)
			}
			download := stageFixtureDownloader(archive, func(context.Context, string) error {
				if test.untrusted {
					return errors.New("attestation not found")
				}
				return nil
			}, nil)
			if test.cancel {
				verifiedDownload := download
				download = func(ctx context.Context, release Result, directory string) (string, error) {
					path, err := verifiedDownload(ctx, release, directory)
					cancel()
					return path, err
				}
			}
			path, err := stagePortable(ctx, release, stageTestTarget, dir, download, nil)
			if path != "" || err == nil || (test.cancel && !errors.Is(err, context.Canceled)) {
				t.Fatalf("принят повреждённый архив: %q (%v)", path, err)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatalf("после сбоя остались файлы: %v (%v)", files, err)
			}
		})
	}
}

func TestStagePreparedArchiveVerifiesPrivateCopy(t *testing.T) {
	release, archive := stageFixture(t)
	source := filepath.Join(t.TempDir(), release.Package.Name)
	dest := t.TempDir()
	verified := 0
	stage := func(ctx context.Context, release Result, directory string) (string, error) {
		return storePreparedArchive(ctx, release.Package, source, directory, func(_ context.Context, path string) error {
			verified++
			if path == source {
				t.Fatal("проверяется открытая копия ZIP")
			}
			return nil
		})
	}
	changed := bytes.Clone(archive)
	changed[len(changed)-1] ^= 1
	if err := os.WriteFile(source, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if path, err := stagePortable(t.Context(), release, stageTestTarget, dest, stage, nil); path != "" || err == nil ||
		!strings.Contains(err.Error(), "SHA-256") || verified != 0 {
		t.Fatalf("заменённый ZIP принят: %q, %v, проверок %d", path, err, verified)
	}
	if entries, err := os.ReadDir(dest); err != nil || len(entries) != 0 {
		t.Fatalf("после отказа остались файлы: %v (%v)", entries, err)
	}
	if err := os.WriteFile(source, archive, 0600); err != nil {
		t.Fatal(err)
	}
	if path, err := stagePortable(t.Context(), release, stageTestTarget, dest, stage, nil); path == "" || err != nil || verified != 1 {
		t.Fatalf("проверенная копия ZIP не распакована: %q, %v, проверок %d", path, err, verified)
	}
}

func TestUnpackShippedPackageLayouts(t *testing.T) {
	for target, expected := range map[string][]string{
		"darwin-arm64":  {"foliowake", "Foliowake.app/Contents/MacOS/Foliowake", "Foliowake.app/Contents/Info.plist"},
		"linux-amd64":   {"foliowake", "foliowake-desktop"},
		"linux-arm64":   {"foliowake", "foliowake-desktop"},
		"linux-armv7":   {"foliowake", "start-foliowake"},
		"windows-amd64": {"foliowake-cli.exe", "Foliowake.exe"},
		"windows-arm64": {"foliowake-cli.exe", "Foliowake.exe"},
		"windows-386":   {"foliowake-cli.exe", "Foliowake.cmd"},
	} {
		t.Run(target, func(t *testing.T) {
			release, data := stageArchive(t, target, expected...)
			file := filepath.Join(t.TempDir(), release.Package.Name)
			if err := os.WriteFile(file, data, 0600); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if err := unpackPortable(t.Context(), file, dir, strings.TrimSuffix(release.Package.Name, ".zip"), target); err != nil {
				t.Fatal(err)
			}
			for _, name := range expected {
				if data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name))); err != nil || string(data) != name {
					t.Fatalf("файл %q отсутствует или изменён: %v", name, err)
				}
			}
		})
	}
}

func stageFixture(t *testing.T, paths ...string) (Result, []byte) {
	t.Helper()
	if len(paths) == 1 && paths[0] == "omit:foliowake" {
		return stageArchive(t, stageTestTarget, "start-foliowake")
	}
	return stageArchive(t, stageTestTarget, append([]string{"foliowake", "start-foliowake"}, paths...)...)
}

func stageArchive(t *testing.T, target string, paths ...string) (Result, []byte) {
	t.Helper()
	const version = "0.4.0"
	name, address := portablePackage(version, target)
	stem := strings.TrimSuffix(name, ".zip")
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	if _, err := archive.Create(stem + "/"); err != nil {
		t.Fatal(err)
	}
	files := []string{"START-HERE.txt", "BUILD-INFO.txt", "CHANGELOG.md", "docs/INSTALL.md"}
	for _, file := range append(files, paths...) {
		header := &zip.FileHeader{Name: stem + "/" + file}
		mode := os.FileMode(0600)
		switch file {
		case "foliowake", "start-foliowake":
			mode = 0700
		case "symlink":
			mode |= os.ModeSymlink
		}
		header.SetMode(mode)
		entry, err := archive.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, file); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	data := buffer.Bytes()
	return Result{Version: version, Newer: true, Package: &Package{
		Name: name, URL: address, Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data)),
	}}, data
}

func stageFixtureDownloader(data []byte, verify func(context.Context, string) error, progress func(StageProgress)) func(context.Context, Result, string) (string, error) {
	client := &http.Client{Transport: testTransport(func(*http.Request) (*http.Response, error) {
		return assetResponse(http.StatusOK, string(data), int64(len(data))), nil
	})}
	return func(ctx context.Context, release Result, directory string) (string, error) {
		return download(ctx, client, release, stageTestTarget, directory, verify, progress)
	}
}
