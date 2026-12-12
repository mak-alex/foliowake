package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"libreshelf/landiscovery"
	"libreshelf/web"
)

func TestAccountLoginUsesPinnedTLSAndPersistsProfile(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/api/v1/auth/login" || r.Header.Get("X-LibreShelf-Client") != "android" || r.TLS == nil {
			t.Errorf("некорректный запрос входа: %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"token":"savedAccountTokenWithMoreThanTwentyFourChars","profile":{"id":"private-profile"}}`)
	}))
	defer server.Close()
	origin, _ := url.Parse(server.URL)
	fingerprint := fmt.Sprintf("%x", sha256.Sum256(server.Certificate().RawSubjectPublicKeyInfo))
	pair := pairing{origin: origin, pin: strings.Repeat("0", 64)}
	form := accountForm{Login: "family", Password: "an-example-long-passphrase"}
	known, err := trustAccountServer(t.Context(), lanClient(), pair)
	if err != nil || known.pin != pair.pin {
		t.Fatalf("Ранее сохранённый ключ заменён при подключении: %v", err)
	}
	if _, err := authenticate(t.Context(), lanClient(), known, form); !errors.Is(err, errServerKeyChanged) || requests.Load() != 0 {
		t.Fatal("непроверенный адрес получил данные входа")
	}
	pair.pin = fingerprint
	pair, err = authenticate(t.Context(), lanClient(), pair, form)
	if err != nil || requests.Load() != 1 || pair.accountID != "private-profile" || pair.token == "" {
		t.Fatalf("вход с доверенным ключом: %v", err)
	}
	pair.origin.Host = "192.168.1.90:7411"
	dir := t.TempDir()
	if err := savePairing(dir, pair); err != nil {
		t.Fatal(err)
	}
	if restored, err := loadPairing(dir); err != nil || restored.accountID != pair.accountID || restored.pin != pair.pin || restored.token != pair.token {
		t.Fatalf("учётная запись не восстановилась: %v", err)
	}
}

func TestDownloadUpdateVerifiesDigestBeforeReplacement(t *testing.T) {
	body := "apk sample"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != web.AndroidPackagePath {
			t.Errorf("неизвестный путь: %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()
	origin, _ := url.Parse(server.URL)
	s := newReaderSession(t.Context(), pairing{origin: origin}, lanClient())
	defer s.close()
	target := filepath.Join(t.TempDir(), "verified-update.apk")
	update := androidUpdate{apk: server.URL + web.AndroidPackagePath, client: s.client, build: web.AndroidPackage{Version: "0.1.2", Code: 102, Size: int64(len(body)), SHA256: strings.Repeat("0", 64)}}
	if err := s.downloadUpdate(t.Context(), update, target, &androidUpdateProgress{}); err == nil {
		t.Fatal("файл с неверной контрольной суммой принят")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("проверенный путь изменился после отказа")
	}
	update.build.SHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	if err := s.downloadUpdate(t.Context(), update, target, &androidUpdateProgress{}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != body {
		t.Fatalf("опубликован неверный файл обновления: %v", err)
	}
}

func TestAPKCheckDistinguishesUnavailableFromNoUpdateWhenPairedOffline(t *testing.T) {
	build := web.AndroidPackage{Version: "0.2.2", Code: 202, Size: 32, SHA256: strings.Repeat("a", 64), Changes: []string{"Исправлена проверка обновлений"}}
	manifest, err := json.Marshal(build)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name           string
		upstream, want int
		installed      int64
		body           string
	}{
		{"новая версия", http.StatusOK, http.StatusOK, 201, string(manifest)},
		{"актуальная версия", http.StatusOK, http.StatusNoContent, 202, string(manifest)},
		{"нет установщика", http.StatusNotFound, http.StatusNoContent, 201, ""},
		{"временная ошибка", http.StatusBadGateway, http.StatusServiceUnavailable, 201, ""},
		{"некорректное описание", http.StatusOK, http.StatusServiceUnavailable, 201, "{}"},
		{"описание с посторонними данными", http.StatusOK, http.StatusServiceUnavailable, 201, string(manifest) + "{}"},
		{"версия устройства недоступна", http.StatusOK, http.StatusServiceUnavailable, 0, string(manifest)},
	} {
		t.Run(test.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.URL.Path != web.AndroidUpdatePath || r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" {
					t.Errorf("некорректный публичный запрос проверки: %s", r.URL.Path)
				}
				w.WriteHeader(test.upstream)
				_, _ = io.WriteString(w, test.body)
			}))
			defer server.Close()
			origin, _ := url.Parse(server.URL)
			s := newReaderSession(t.Context(), pairing{origin: origin, token: strings.Repeat("p", 40)}, lanClient())
			defer s.close()
			s.githubUpdates = nil
			s.setDiscoveredUpdateSource([]landiscovery.Server{{HTTP: netip.MustParseAddrPort("192.168.1.9:7410")}})
			w := httptest.NewRecorder()
			s.serveUpdateStatus(w, httptest.NewRequest(http.MethodGet, "/android/update", nil),
				func(context.Context) (int64, error) { return test.installed, nil })
			if w.Code != test.want || s.online.Load() || test.installed > 0 && requests.Load() != 1 {
				t.Fatalf("HTTP %d, запросов %d, online=%t, тело %s", w.Code, requests.Load(), s.online.Load(), w.Body)
			}
			if w.Code == http.StatusServiceUnavailable && !strings.Contains(w.Body.String(), `"code":"update_unavailable"`) {
				t.Fatalf("отсутствует код повторной проверки: %s", w.Body)
			}
			if w.Code == http.StatusOK {
				var result struct {
					Version string
					Changes []string
				}
				if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Version != build.Version ||
					len(result.Changes) != 1 || result.Changes[0] != build.Changes[0] {
					t.Fatalf("неверные сведения об обновлении: %s", w.Body)
				}
			}
		})
	}
}

func TestUnpairedAPKCheckUsesOnePrivateServerAndKeepsVerifiedSource(t *testing.T) {
	const packageBody = "apk sample"
	advertised := netip.MustParseAddrPort("192.168.1.9:7410")
	other := netip.MustParseAddrPort("192.168.1.10:7410")
	build := web.AndroidPackage{Version: "0.2.2", Code: 202, Size: int64(len(packageBody)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(packageBody)))}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != advertised.String() || r.Header.Get("Authorization") != "" {
			t.Errorf("запрос направлен не на проверенный публичный источник: %s", r.Host)
		}
		switch r.URL.Path {
		case web.AndroidUpdatePath:
			_ = json.NewEncoder(w).Encode(build)
		case web.AndroidPackagePath:
			_, _ = io.WriteString(w, packageBody)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := lanClient()
	defer client.CloseIdleConnections()
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != advertised.String() {
			return nil, fmt.Errorf("обнаруженный адрес изменился: %s", address)
		}
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	s, err := newOfflineSession(t.Context(), pairing{}, client, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	checkStatus := func(expected bool) {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, s.androidOrigin()+"/android/status", nil))
		var state struct {
			Connected    bool
			Online       bool
			UpdateSource bool `json:"update_source"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &state) != nil ||
			state.Connected || state.Online || state.UpdateSource != expected {
			t.Fatalf("неверный статус источника обновлений: HTTP %d %s", w.Code, w.Body)
		}
	}
	checkStatus(false)
	s.setDiscoveredUpdateSource([]landiscovery.Server{{HTTP: netip.MustParseAddrPort("8.8.8.8:7410")}})
	checkStatus(false)
	s.setDiscoveredUpdateSource([]landiscovery.Server{{HTTP: advertised}, {HTTP: other}})
	checkStatus(false)
	s.setDiscoveredUpdateSource([]landiscovery.Server{{HTTP: advertised}})
	checkStatus(true)
	update, err := s.updateInfo(t.Context(), func(context.Context) (int64, error) { return 201, nil })
	if err != nil || update.apk != "http://"+advertised.String()+web.AndroidPackagePath {
		t.Fatalf("проверка обнаруженного сервера: %v", err)
	}
	s.setDiscoveredUpdateSource([]landiscovery.Server{{HTTP: other}})
	target := filepath.Join(t.TempDir(), "verified-update.apk")
	if err := s.downloadUpdate(t.Context(), update, target, &androidUpdateProgress{}); err != nil {
		t.Fatalf("скачивание с проверенного источника: %v", err)
	}
	checkStatus(true)
}
