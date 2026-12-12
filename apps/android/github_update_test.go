package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"libreshelf/web"
)

const testGitHubAPK = "foliowake-0.3.1-android.apk"
const testGitHubAPKURL = githubReleaseDownloads + "v0.3.1/" + testGitHubAPK
const testGitHubAPKBytes = "test APK file"

func githubTestBuild() web.AndroidPackage {
	return web.AndroidPackage{
		Version: "0.3.1", Code: 301, Size: int64(len(testGitHubAPKBytes)),
		SHA256:  fmt.Sprintf("%x", sha256.Sum256([]byte(testGitHubAPKBytes))),
		Changes: []string{"Доступны обновления через GitHub"},
	}
}

func githubTestResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
}

func TestGitHubUpdateFallbackAndLANPriority(t *testing.T) {
	githubBuild := githubTestBuild()
	for _, mode := range []string{"без сервера", "устаревший сервер", "тайм-аут сервера", "новый LAN APK"} {
		t.Run(mode, func(t *testing.T) {
			pair := pairing{token: strings.Repeat("p", 40)}
			if mode != "без сервера" {
				pair.origin = &url.URL{Scheme: "http", Host: "192.168.1.9:7410"}
			}
			lanCalls, githubCalls := 0, 0
			lan := &http.Client{Transport: shareTestTransport(func(req *http.Request) (*http.Response, error) {
				lanCalls++
				if req.URL.Path != web.AndroidUpdatePath || req.Header.Get("Authorization") != "" {
					t.Fatalf("Неожиданный запрос к домашнему серверу: %s", req.URL)
				}
				if mode == "тайм-аут сервера" {
					<-req.Context().Done()
					return nil, req.Context().Err()
				}
				build := githubBuild
				if mode == "устаревший сервер" {
					build.Version, build.Code = "0.3.0", 300
				}
				body, _ := json.Marshal(build)
				return githubTestResponse(http.StatusOK, string(body)), nil
			})}
			s := newReaderSession(t.Context(), pair, lan)
			defer s.close()
			s.githubUpdates = &http.Client{Transport: shareTestTransport(func(req *http.Request) (*http.Response, error) {
				githubCalls++
				if req.Header.Get("Authorization") != "" || req.URL.Scheme != "https" {
					t.Fatalf("Некорректный запрос публичного обновления: %s", req.URL)
				}
				switch req.URL.String() {
				case githubLatestRelease:
					body := `{"tag_name":"v0.3.1","assets":[{"name":"` + testGitHubAPK + `","state":"uploaded"},{"name":"` + testGitHubAPK + `.json","state":"uploaded"}]}`
					return githubTestResponse(http.StatusOK, body), nil
				case testGitHubAPKURL + ".json":
					body, _ := json.Marshal(githubBuild)
					return githubTestResponse(http.StatusOK, string(body)), nil
				default:
					t.Fatalf("Неожиданный файл GitHub: %s", req.URL)
					return nil, nil
				}
			})}
			update, err := s.updateInfo(t.Context(), func(context.Context) (int64, error) { return 300, nil })
			wantURL, wantGitHub := testGitHubAPKURL, 2
			if mode == "новый LAN APK" {
				wantURL, wantGitHub = pair.origin.String()+web.AndroidPackagePath, 0
			}
			wantLAN := 1
			if pair.origin == nil {
				wantLAN = 0
			}
			if err != nil || update.apk != wantURL || update.build.Code != githubBuild.Code ||
				len(update.build.Changes) != 1 || update.build.Changes[0] != githubBuild.Changes[0] ||
				githubCalls != wantGitHub || lanCalls != wantLAN {
				t.Fatalf("Получено обновление %q, запросы LAN=%d GitHub=%d, ошибка %v", update.apk, lanCalls, githubCalls, err)
			}
		})
	}
}

func TestGitHubUpdateRequiresStableReleaseAndMatchingAssets(t *testing.T) {
	for _, tc := range []struct {
		name, tag, flags, manifestName, manifestVersion string
		status                                          int
		wantManifest, wantErr                           bool
	}{
		{name: "закрытый репозиторий", status: http.StatusNotFound},
		{name: "черновик", flags: `"draft":true,`},
		{name: "предварительный выпуск", flags: `"prerelease":true,`},
		{name: "некорректный тег", tag: "v0.3.1-beta"},
		{name: "описание другой сборки", manifestName: "foliowake-0.3.2-android.apk.json"},
		{name: "несовпадение версии", manifestVersion: "0.3.2", wantManifest: true, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tag, name := tc.tag, tc.manifestName
			if tag == "" {
				tag = "v0.3.1"
			}
			if name == "" {
				name = testGitHubAPK + ".json"
			}
			client := &http.Client{Transport: shareTestTransport(func(req *http.Request) (*http.Response, error) {
				switch req.URL.String() {
				case githubLatestRelease:
					if tc.status == http.StatusNotFound {
						return githubTestResponse(http.StatusNotFound, ""), nil
					}
					body := fmt.Sprintf(`{%s"tag_name":%q,"assets":[{"name":%q,"state":"uploaded"},{"name":%q,"state":"uploaded"}]}`, tc.flags, tag, testGitHubAPK, name)
					return githubTestResponse(http.StatusOK, body), nil
				case testGitHubAPKURL + ".json":
					if tc.wantManifest {
						build := githubTestBuild()
						build.Version = tc.manifestVersion
						body, _ := json.Marshal(build)
						return githubTestResponse(http.StatusOK, string(body)), nil
					}
				}
				t.Fatalf("Неожиданный запрос для неподходящего релиза: %s", req.URL)
				return nil, nil
			})}
			update, err := githubUpdate(t.Context(), client, 300)
			if update.apk != "" || (err != nil) != tc.wantErr {
				t.Fatalf("Получено обновление %q, ошибка %v", update.apk, err)
			}
		})
	}
}

func TestGitHubUpdateDownloadChecksRedirectDigestAndDisplayedVersion(t *testing.T) {
	const trustedAsset = "https://release-assets.githubusercontent.com/download"
	for _, tc := range []struct {
		name, url, displayed, bytes string
		wantDownload, wantCDN       bool
		wantInstall                 bool
	}{
		{"проверенная сборка", trustedAsset, "0.3.1", testGitHubAPKBytes, true, true, true},
		{"иная контрольная сумма", trustedAsset, "0.3.1", "bad APK file!", true, true, false},
		{"изменилась версия", trustedAsset, "0.3.2", testGitHubAPKBytes, false, false, false},
		{"сторонний адрес", "https://example.org/download", "0.3.1", testGitHubAPKBytes, true, false, false},
		{"снижение защиты", "http://release-assets.githubusercontent.com/download", "0.3.1", testGitHubAPKBytes, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			download, cdn := false, false
			s := newReaderSession(t.Context(), pairing{}, nil)
			defer s.close()
			client := *githubUpdateClient
			client.Transport = shareTestTransport(func(req *http.Request) (*http.Response, error) {
				if req.Header.Get("Authorization") != "" {
					t.Fatal("Запрос к GitHub получил данные авторизации")
				}
				switch req.URL.String() {
				case githubLatestRelease:
					body := `{"tag_name":"v0.3.1","assets":[{"name":"` + testGitHubAPK + `","state":"uploaded"},{"name":"` + testGitHubAPK + `.json","state":"uploaded"}]}`
					return githubTestResponse(http.StatusOK, body), nil
				case testGitHubAPKURL + ".json":
					body, _ := json.Marshal(githubTestBuild())
					return githubTestResponse(http.StatusOK, string(body)), nil
				case testGitHubAPKURL:
					download = true
					response := githubTestResponse(http.StatusFound, "")
					response.Header.Set("Location", tc.url)
					return response, nil
				case trustedAsset:
					cdn = true
					return githubTestResponse(http.StatusOK, tc.bytes), nil
				default:
					t.Fatalf("Неожиданный адрес загрузки: %s", req.URL)
					return nil, nil
				}
			})
			s.githubUpdates = &client
			target := filepath.Join(t.TempDir(), "verified-update.apk")
			installed := false
			progress := s.runUpdate(target, tc.displayed, s.beginUpdate(), func(context.Context) (int64, error) { return 300, nil }, func(_ context.Context, file string) error {
				installed = true
				data, err := os.ReadFile(file)
				if err != nil || string(data) != testGitHubAPKBytes {
					t.Fatalf("Установщик получил неверный APK: %v", err)
				}
				return nil
			})
			if installed != tc.wantInstall || download != tc.wantDownload || cdn != tc.wantCDN ||
				(progress.Stage == "handed_off") != tc.wantInstall {
				t.Fatalf("Загрузка=%t, CDN=%t, установка=%t, состояние %+v", download, cdn, installed, progress)
			}
			if !tc.wantInstall {
				if _, err := os.Stat(target); !os.IsNotExist(err) {
					t.Fatal("Непроверенный файл записан по пути установщика")
				}
			}
		})
	}
}

func TestGitHubRateLimitUsesOnlyTheOfficialLatestRedirect(t *testing.T) {
	const latest = "https://github.com/mak-alex/foliowake/releases/latest"
	const stable = "https://github.com/mak-alex/foliowake/releases/tag/v0.3.1"
	for _, tc := range []struct {
		name, location, manifestVersion string
		apiStatus, installed            int
		wantLatest, wantManifest        bool
		wantUpdate, wantErr             bool
	}{
		{name: "лимит запросов", apiStatus: 403, location: stable, wantLatest: true, wantManifest: true, wantUpdate: true},
		{name: "относительный адрес", apiStatus: 429, location: "/mak-alex/foliowake/releases/tag/v0.3.1", wantLatest: true, wantManifest: true, wantUpdate: true},
		{name: "уже установлена", apiStatus: 429, location: stable, installed: 301, wantLatest: true, wantManifest: true},
		{name: "несовпадение версии", apiStatus: 403, location: stable, manifestVersion: "0.3.2", wantLatest: true, wantManifest: true, wantErr: true},
		{name: "внешний хост", apiStatus: 403, location: "https://example.org/mak-alex/foliowake/releases/tag/v0.3.1", wantLatest: true, wantErr: true},
		{name: "чужой репозиторий", apiStatus: 429, location: "https://github.com/other/foliowake/releases/tag/v0.3.1", wantLatest: true, wantErr: true},
		{name: "снижение защиты", apiStatus: 429, location: "http://github.com/mak-alex/foliowake/releases/tag/v0.3.1", wantLatest: true, wantErr: true},
		{name: "предварительный выпуск", apiStatus: 403, location: stable + "-beta", wantLatest: true, wantErr: true},
		{name: "неоднозначный тег", apiStatus: 403, location: stable + "?tag=v0.3.2", wantLatest: true, wantErr: true},
		{name: "сбой API", apiStatus: 503, wantErr: true},
		{name: "выпуск отсутствует", apiStatus: 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := *githubUpdateClient
			latestFetched, manifestFetched := false, false
			client.Transport = shareTestTransport(func(req *http.Request) (*http.Response, error) {
				if req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
					t.Fatal("Запрос к GitHub получил данные авторизации")
				}
				switch req.URL.String() {
				case githubLatestRelease:
					return githubTestResponse(tc.apiStatus, "{}"), nil
				case latest:
					latestFetched = true
					response := githubTestResponse(http.StatusFound, "")
					response.Header.Set("Location", tc.location)
					return response, nil
				case testGitHubAPKURL + ".json":
					manifestFetched = true
					build := githubTestBuild()
					if tc.manifestVersion != "" {
						build.Version = tc.manifestVersion
					}
					body, _ := json.Marshal(build)
					return githubTestResponse(http.StatusOK, string(body)), nil
				default:
					t.Fatalf("Неожиданный запрос к GitHub: %s", req.URL)
					return nil, nil
				}
			})
			installed := 300
			if tc.installed != 0 {
				installed = tc.installed
			}
			update, err := githubUpdate(t.Context(), &client, int64(installed))
			if latestFetched != tc.wantLatest || manifestFetched != tc.wantManifest || (err != nil) != tc.wantErr ||
				(update.apk != "") != tc.wantUpdate || (tc.wantUpdate && update.apk != testGitHubAPKURL) {
				t.Fatalf("Страница=%t, описание=%t, APK=%q, ошибка=%v", latestFetched, manifestFetched, update.apk, err)
			}
		})
	}
}
