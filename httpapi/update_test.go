package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"libreshelf/config"
	"libreshelf/internal/releaseupdate"
	"libreshelf/service"
)

func TestReleaseCheckRequiresSecureOwner(t *testing.T) {
	ctx := t.Context()
	app, err := service.New(ctx, service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	invite, err := app.Catalog.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	member, err := app.Catalog.RegisterProfile(ctx, invite.Invite, "Читатель", "reader@example.test", "test-fixture-password-123")
	if err != nil {
		t.Fatal(err)
	}
	deviceInvite, err := app.Catalog.CreateDeviceInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	device, err := app.Catalog.RedeemDeviceInvite(ctx, deviceInvite.Invite, "")
	if err != nil {
		t.Fatal(err)
	}
	const owner = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const releaseURL = "https://github.com/mak-alex/foliowake/releases/tag/v0.4.0"
	const archiveSize = 2 << 20
	release := releaseupdate.Result{Version: "0.4.0", URL: releaseURL, Notes: "Улучшения читалки", Newer: true,
		Package: &releaseupdate.Package{Size: archiveSize}}
	checks := 0
	unavailable := false
	check := func(ctx context.Context, installed string) (releaseupdate.Result, error) {
		checks++
		if installed != service.Version || ctx.Err() != nil {
			t.Fatalf("неверный запрос проверки версии: %q %v", installed, ctx.Err())
		}
		if unavailable {
			return releaseupdate.Result{}, errors.New("GitHub недоступен")
		}
		return release, nil
	}
	remote := func() config.Server { return config.Server{AllowRemote: true, Token: owner} }
	loopback := newHandler(app, func() config.Server { return config.Server{} }, false, true, check)
	desktopBrowser := newHandler(app, remote, false, true, check)
	protected := newHandler(app, remote, false, false, check)
	mobile := newHandler(app, remote, true, false, check)
	guest := NewLANReader(app, netip.MustParseAddrPort("192.168.1.10:7410"), netip.MustParsePrefix("192.168.1.0/24"), "")
	call := func(h http.Handler, method, url, peer, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, method, url, nil)
		req.RemoteAddr = peer
		req.Header.Set("X-LibreShelf-Client", "web")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	const localURL, localPeer = "http://127.0.0.1:7410", "127.0.0.1:60000"
	const secureURL, insecureURL, homePeer = "https://192.168.1.10:7410", "http://192.168.1.10:7410", "192.168.1.11:60000"
	for _, tc := range []struct {
		name, url, peer, token string
		handler                http.Handler
		code                   int
		automatic              bool
	}{
		{"владелец в локальном окне", localURL, localPeer, "", loopback, http.StatusOK, true},
		{"владелец при браузерном запуске", localURL, localPeer, owner, desktopBrowser, http.StatusOK, true},
		{"локальный читатель в браузере", localURL, localPeer, member.Token, desktopBrowser, http.StatusForbidden, false},
		{"удалённый владелец браузерной сборки", secureURL, homePeer, owner, desktopBrowser, http.StatusOK, false},
		{"владелец на локальном сервере", localURL, localPeer, owner, protected, http.StatusOK, false},
		{"владелец на HTTPS-сервере", secureURL, homePeer, owner, protected, http.StatusOK, false},
		{"владелец на домашнем HTTPS-сервере", secureURL, homePeer, owner, mobile, http.StatusOK, false},
		{"токен владельца на HTTP", insecureURL, homePeer, owner, mobile, http.StatusForbidden, false},
		{"HTTPS без учётной записи", secureURL, homePeer, "", mobile, http.StatusUnauthorized, false},
		{"учётная запись читателя", secureURL, homePeer, member.Token, protected, http.StatusForbidden, false},
		{"подключённое устройство", secureURL, homePeer, device.Token, mobile, http.StatusForbidden, false},
		{"гостевая читалка", insecureURL, homePeer, "", guest, http.StatusForbidden, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const path = "/api/v1/updates/check"
			before := checks
			settings := call(tc.handler, http.MethodGet, tc.url+"/api/v1/settings", tc.peer, tc.token)
			if checks != before {
				t.Fatal("проверка запустилась при загрузке настроек")
			}
			if enabled := settings.Header().Get(automaticReleaseCheckHeader) == "1"; enabled != tc.automatic {
				t.Fatalf("в настройках фоновая проверка = %v, ожидается %v", enabled, tc.automatic)
			}
			w := call(tc.handler, http.MethodPost, tc.url+path, tc.peer, tc.token)
			if w.Code != tc.code {
				t.Fatalf("HTTP %d: %s", w.Code, w.Body)
			}
			header := settings.Header().Get(releaseCheckHeader)
			afterManual := checks
			automatic := call(tc.handler, http.MethodPost, tc.url+path+"?background=1", tc.peer, tc.token)
			wantAutomatic := tc.code
			if !tc.automatic && wantAutomatic == http.StatusOK {
				wantAutomatic = http.StatusForbidden
			}
			if automatic.Code != wantAutomatic || checks != afterManual {
				t.Fatalf("фоновая проверка: HTTP %d, обращений к GitHub %d: %s", automatic.Code, checks-afterManual, automatic.Body)
			}
			if tc.code != http.StatusOK {
				if header != "" || checks != before {
					t.Fatal("читать версию и запускать проверку может только владелец")
				}
				return
			}
			var result map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || header != service.Version || checks != before+1 ||
				result["current"] != service.Version || result["latest"] != "0.4.0" || result["release_url"] != releaseURL || result["notes"] != "Улучшения читалки" || result["newer"] != true {
				t.Fatalf("неверный контракт проверки: %s (%v)", w.Body, err)
			}
			if size, exists := result["package_size"]; exists != tc.automatic || tc.automatic && size != float64(archiveSize) {
				t.Fatalf("размер пакета: %s", w.Body)
			}
			if tc.automatic && automatic.Body.String() != w.Body.String() {
				t.Fatalf("фоновый результат отличается: %s", automatic.Body)
			}
		})
	}
	release.Package = nil
	w := call(loopback, http.MethodPost, localURL+"/api/v1/updates/check", localPeer, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"package_size":0`) {
		t.Fatalf("нет совместимого пакета: HTTP %d %s", w.Code, w.Body)
	}
	release.Version, release.Newer = service.Version, false
	w = call(loopback, http.MethodPost, localURL+"/api/v1/updates/check", localPeer, "")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"package_size"`) {
		t.Fatalf("версия актуальна: HTTP %d %s", w.Code, w.Body)
	}
	unavailable = true
	w = call(loopback, http.MethodPost, localURL+"/api/v1/updates/check", localPeer, "")
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "GitHub недоступен") {
		t.Fatalf("недоступность GitHub: HTTP %d %s", w.Code, w.Body)
	}
}

func TestBackgroundReleaseCheckBackoffAndManualRetry(t *testing.T) {
	calls := 0
	unavailable := true
	h := &handler{desktop: true, checkRelease: func(context.Context, string) (releaseupdate.Result, error) {
		calls++
		if unavailable {
			return releaseupdate.Result{}, errors.New("GitHub недоступен")
		}
		return releaseupdate.Result{Version: "0.4.0", Newer: true}, nil
	}}
	ctx := context.WithValue(t.Context(), credentialsKey{}, credentials{owner: true, local: true})
	call := func(suffix string, code, count int) {
		t.Helper()
		w := httptest.NewRecorder()
		h.releaseStatus(w, httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/updates/check"+suffix, nil))
		if w.Code != code || calls != count {
			t.Fatalf("HTTP %d, обращений к GitHub %d: %s", w.Code, calls, w.Body)
		}
	}
	call("?background=1", http.StatusBadGateway, 1)
	call("?background=1", http.StatusBadGateway, 1)
	if left := time.Until(h.releaseCache.until); left < 59*time.Minute || left > time.Hour {
		t.Fatalf("повтор после сбоя через %v", left)
	}
	unavailable = false
	call("", http.StatusOK, 2)
	call("?background=1", http.StatusOK, 2)
	if left := time.Until(h.releaseCache.until); left < 23*time.Hour || left > 24*time.Hour {
		t.Fatalf("следующая проверка через %v", left)
	}
	h.releaseCache.until = time.Now().Add(-time.Second)
	call("?background=1", http.StatusOK, 3)
}

func TestReleaseCheckRejectsConcurrentRequest(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	finished := make(chan struct{})
	h := &handler{checkRelease: func(ctx context.Context, _ string) (releaseupdate.Result, error) {
		close(started)
		<-ctx.Done()
		return releaseupdate.Result{}, ctx.Err()
	}}
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/updates/check", nil)
	go func() {
		defer close(finished)
		h.releaseStatus(httptest.NewRecorder(), request)
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	w := httptest.NewRecorder()
	h.releaseStatus(w, request)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("параллельная проверка: HTTP %d %s", w.Code, w.Body)
	}
	cancel()
	<-finished
}
