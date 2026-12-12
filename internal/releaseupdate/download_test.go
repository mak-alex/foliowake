package releaseupdate

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	downloadTestTarget = "linux-amd64"
	downloadTestBytes  = "Проверяемый переносимый архив"
)

func downloadFixture() Result {
	const version = "0.4.0"
	name, address := portablePackage(version, downloadTestTarget)
	return Result{Version: version, Newer: true, Package: &Package{
		Name: name, URL: address, Size: int64(len(downloadTestBytes)),
		SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(downloadTestBytes))),
	}}
}

func assetResponse(status int, body string, length int64) *http.Response {
	return &http.Response{StatusCode: status, ContentLength: length, Body: io.NopCloser(strings.NewReader(body))}
}

func TestDownloadVerifiesBeforePublishing(t *testing.T) {
	release := downloadFixture()
	directory := t.TempDir()
	existing := filepath.Join(directory, release.Package.Name)
	if err := os.WriteFile(existing, []byte("личный файл"), 0600); err != nil {
		t.Fatal(err)
	}
	const cdn = "https://release-assets.githubusercontent.com/github-production-release-asset/123/archive?sig=test"
	var calls int
	client := &http.Client{CheckRedirect: checkDownloadRedirect, Transport: testTransport(func(request *http.Request) (*http.Response, error) {
		calls++
		if request.Method != http.MethodGet || request.Header.Get("Authorization") != "" ||
			request.Header.Get("Accept-Encoding") != "identity" {
			t.Fatalf("неверный запрос скачивания: %s", request.Method)
		}
		if calls == 1 && request.URL.String() == release.Package.URL {
			response := assetResponse(http.StatusFound, "", 0)
			response.Header = http.Header{"Location": {cdn}}
			return response, nil
		}
		if calls != 2 || request.URL.String() != cdn || request.Header.Get("Referer") != "" {
			t.Fatal("неверный переход к GitHub CDN")
		}
		return assetResponse(http.StatusOK, downloadTestBytes, release.Package.Size), nil
	})}
	name, err := download(t.Context(), client, release, downloadTestTarget, directory, nil, nil)
	if err != nil || calls != 2 || filepath.Dir(filepath.Dir(name)) != directory || filepath.Base(name) != release.Package.Name {
		t.Fatalf("архив: %q, обращений %d, ошибка %v", name, calls, err)
	}
	for path, expected := range map[string]string{existing: "личный файл", name: downloadTestBytes} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != expected {
			t.Fatalf("неожиданное содержимое файла %s: %q (%v)", path, data, err)
		}
	}
	files, err := os.ReadDir(filepath.Dir(name))
	if err != nil || len(files) != 1 {
		t.Fatalf("в каталоге остались временные файлы: %v (%v)", files, err)
	}
}

func TestDownloadRejectsUntrustedLocations(t *testing.T) {
	for _, location := range []string{
		"http://release-assets.githubusercontent.com/archive",
		"https://release-assets.githubusercontent.com.evil.invalid/archive",
		"https://release-assets.githubusercontent.com:443/archive",
		"https://someone@release-assets.githubusercontent.com/archive",
		"https://github.com/other/project/releases/download/v1/other.zip",
	} {
		t.Run(location, func(t *testing.T) {
			release := downloadFixture()
			directory := t.TempDir()
			client := &http.Client{CheckRedirect: checkDownloadRedirect, Transport: testTransport(func(request *http.Request) (*http.Response, error) {
				if request.URL.String() != release.Package.URL {
					t.Fatal("выполнен запрос по непроверенному адресу")
				}
				response := assetResponse(http.StatusFound, "", 0)
				response.Header = http.Header{"Location": {location}}
				return response, nil
			})}
			if path, err := download(t.Context(), client, release, downloadTestTarget, directory, nil, nil); path != "" || !errors.Is(err, errDownloadRedirect) {
				t.Fatalf("архив %q, ошибка %v", path, err)
			}
		})
	}
}

func TestDownloadRejectsInvalidArchive(t *testing.T) {
	for _, tc := range []struct {
		label  string
		change func(*Package)
	}{
		{"отсутствует SHA-256", func(a *Package) { a.SHA256 = "" }},
		{"неверный SHA-256", func(a *Package) { a.SHA256 = strings.Repeat("x", 64) }},
		{"размер превышает предел", func(a *Package) { a.Size = maxPortableArchiveBytes + 1 }},
		{"неверное имя", func(a *Package) { a.Name = "../чужой.zip" }},
		{"неверная архитектура", func(a *Package) {
			a.Name, a.URL = portablePackage("0.4.0", "windows-amd64")
		}},
		{"сторонний URL", func(a *Package) { a.URL = "https://example.invalid/release.zip" }},
	} {
		t.Run(tc.label, func(t *testing.T) {
			release := downloadFixture()
			tc.change(release.Package)
			client := &http.Client{Transport: testTransport(func(*http.Request) (*http.Response, error) {
				t.Fatal("архив с неверными метаданными отправлен в загрузку")
				return nil, nil
			})}
			if path, err := download(t.Context(), client, release, downloadTestTarget, t.TempDir(), nil, nil); path != "" || err == nil {
				t.Fatalf("архив %q, ошибка %v", path, err)
			}
		})
	}
}

func TestDownloadCleansUpOnFailedVerification(t *testing.T) {
	for _, tc := range []struct {
		label, body, message string
		length               int64
	}{
		{"Content-Length не совпал", downloadTestBytes, "размер", int64(len(downloadTestBytes) + 1)},
		{"файл обрезан", downloadTestBytes[:6], "размер", -1},
		{"файл больше заявленного", downloadTestBytes + "лишние байты", "размер", -1},
		{"файл повреждён", strings.Repeat("a", len(downloadTestBytes)), "SHA-256", -1},
	} {
		t.Run(tc.label, func(t *testing.T) {
			directory := t.TempDir()
			client := &http.Client{Transport: testTransport(func(*http.Request) (*http.Response, error) {
				return assetResponse(http.StatusOK, tc.body, tc.length), nil
			})}
			path, err := download(t.Context(), client, downloadFixture(), downloadTestTarget, directory, nil, nil)
			if path != "" || err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("архив %q, ошибка %v", path, err)
			}
			files, err := os.ReadDir(directory)
			if err != nil || len(files) != 0 {
				t.Fatalf("после ошибки остались файлы: %v (%v)", files, err)
			}
		})
	}
}

type interruptedAsset struct {
	cancel context.CancelFunc
	wrote  bool
}

func (asset *interruptedAsset) Read(buf []byte) (int, error) {
	if !asset.wrote {
		asset.wrote = true
		return copy(buf, downloadTestBytes[:6]), nil
	}
	asset.cancel()
	return 0, context.Canceled
}

func TestDownloadCancellationRemovesPartialArchive(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	directory := t.TempDir()
	client := &http.Client{Transport: testTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, ContentLength: -1, Body: io.NopCloser(&interruptedAsset{cancel: cancel})}, nil
	})}
	path, err := download(ctx, client, downloadFixture(), downloadTestTarget, directory, nil, nil)
	if path != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("архив %q, ошибка %v", path, err)
	}
	files, err := os.ReadDir(directory)
	if err != nil || len(files) != 0 {
		t.Fatalf("после отмены остались файлы: %v (%v)", files, err)
	}
}
