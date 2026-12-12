package releaseupdate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type testTransport func(*http.Request) (*http.Response, error)

func (send testTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return send(request)
}

func fixture(t *testing.T, status int, body string) *http.Client {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/repos/mak-alex/foliowake/releases/latest" ||
			r.Header.Get("Accept") != "application/vnd.github+json" || r.Header.Get("Authorization") != "" {
			t.Errorf("Неожиданный запрос выпуска: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	transport := server.Client().Transport
	return &http.Client{Transport: testTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.String() != latestURL {
			t.Errorf("Неожиданный адрес запроса: %s", request.URL)
		}
		clone := request.Clone(request.Context())
		clone.URL.Scheme, clone.URL.Host = address.Scheme, address.Host
		return transport.RoundTrip(clone)
	})}
}

func TestPortableTargets(t *testing.T) {
	for _, test := range []struct{ os, arch, arm, target string }{
		{"darwin", "arm64", "", "darwin-arm64"},
		{"windows", "386", "", "windows-386"}, {"windows", "amd64", "", "windows-amd64"}, {"windows", "arm64", "", "windows-arm64"},
		{"linux", "386", "", "linux-386"}, {"linux", "amd64", "", "linux-amd64"}, {"linux", "arm64", "", "linux-arm64"},
		{"linux", "arm", "7,hardfloat", "linux-armv7"}, {"linux", "arm", "7", "linux-armv7"},
		{"linux", "arm", "6", ""}, {"linux", "arm", "", ""}, {"darwin", "amd64", "", ""}, {"freebsd", "amd64", "", ""},
	} {
		t.Run(test.os+"-"+test.arch+"-"+test.arm, func(t *testing.T) {
			if got := packageTarget(test.os, test.arch, test.arm); got != test.target {
				t.Fatalf("Цель: %q, ожидалась %q", got, test.target)
			}
		})
	}
}

const releaseName = "foliowake-0.10.0-windows-386.zip"
const releaseLink = releases + "/download/v0.10.0/" + releaseName
const changelog = "- Новое оформление.\n- Продолжение чтения."

func releaseBody(t *testing.T, assets ...map[string]any) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"tag_name": "v0.10.0", "draft": false, "prerelease": false,
		"body": "\x07" + changelog + "\r\n", "assets": assets,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestCheckVersionAndPackage(t *testing.T) {
	hash := strings.Repeat("a", 64)
	asset := map[string]any{
		"name": releaseName, "state": "uploaded", "browser_download_url": releaseLink,
		"size": 12345, "digest": "sha256:" + hash,
	}
	for _, test := range []struct {
		label, current, target string
		newer, hasPackage      bool
	}{
		{"совместимый архив Windows 386", "0.9.9", "windows-386", true, true},
		{"для Linux нет архива", "0.9.9", "linux-amd64", true, false},
		{"неподдерживаемая система", "0.9.9", "", true, false},
		{"актуальная версия", "0.10.0", "windows-386", false, false},
		{"установлена более новая версия", "1.0.0", "windows-386", false, false},
	} {
		t.Run(test.label, func(t *testing.T) {
			result, err := check(t.Context(), fixture(t, http.StatusOK, releaseBody(t, asset)), test.current, test.target)
			if err != nil || result.Version != "0.10.0" || result.URL != releases+"/tag/v0.10.0" ||
				result.Newer != test.newer || (result.Package != nil) != test.hasPackage {
				t.Fatalf("Сведения о выпуске: %+v, ошибка %v", result, err)
			}
			if result.Newer && result.Notes != changelog {
				t.Fatalf("Список изменений: %q", result.Notes)
			}
			if pkg := result.Package; pkg != nil && (pkg.Name != releaseName || pkg.URL != releaseLink || pkg.Size != 12345 || pkg.SHA256 != hash) {
				t.Fatalf("Некорректные сведения об архиве: %+v", pkg)
			}
		})
	}
}

func TestCheckRejectsInvalidRelease(t *testing.T) {
	hash := "sha256:" + strings.Repeat("a", 64)
	asset := map[string]any{"name": releaseName, "state": "uploaded", "browser_download_url": releaseLink, "size": 123, "digest": hash}
	unexpectedURL := strings.Replace(releaseBody(t, asset), releaseLink, "https://example.invalid/update.zip", 1)
	unexpectedDigest := strings.Replace(releaseBody(t, asset), hash, "sha256:123", 1)
	for _, test := range []struct {
		label   string
		status  int
		body    string
		message string
	}{
		{"выпуск отсутствует", 404, "", "нет стабильного выпуска"},
		{"лимит 403", 403, "", releases},
		{"лимит 429", 429, "", releases},
		{"неожиданное перенаправление", 302, "", "HTTP 302"},
		{"черновик", 200, `{"tag_name":"v0.10.0","draft":true}`, "не вернул стабильный выпуск"},
		{"предварительный выпуск", 200, `{"tag_name":"v0.10.0","prerelease":true}`, "не вернул стабильный выпуск"},
		{"некорректная версия", 200, `{"tag_name":"v0.010.0"}`, "не вернул стабильный выпуск"},
		{"повреждённый JSON", 200, `{"tag_name":`, "некорректные сведения о выпуске"},
		{"ответ превышает лимит", 200, strings.Repeat(" ", maxReply+1), "некорректные сведения о выпуске"},
		{"посторонний адрес архива", 200, unexpectedURL, "некорректные сведения о переносимом архиве"},
		{"некорректная контрольная сумма", 200, unexpectedDigest, "некорректные сведения о переносимом архиве"},
		{"архив повторяется", 200, releaseBody(t, asset, asset), "некорректные сведения о переносимом архиве"},
	} {
		t.Run(test.label, func(t *testing.T) {
			_, err := check(t.Context(), fixture(t, test.status, test.body), "0.9.9", "windows-386")
			if err == nil || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("Ошибка проверки: %v, ожидалось %q", err, test.message)
			}
		})
	}
}

func TestCheckPreservesNetworkAndCancellationErrors(t *testing.T) {
	offline := errors.New("сеть недоступна")
	client := &http.Client{Transport: testTransport(func(request *http.Request) (*http.Response, error) {
		if err := request.Context().Err(); err != nil {
			return nil, err
		}
		return nil, offline
	})}
	_, err := check(t.Context(), client, "0.3.4", "linux-amd64")
	if !errors.Is(err, offline) {
		t.Fatalf("Утрачена ошибка сети: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := check(ctx, client, "0.3.4", "linux-amd64"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Утрачена отмена проверки: %v", err)
	}
}
