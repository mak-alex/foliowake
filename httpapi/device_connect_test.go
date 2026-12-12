package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"libreshelf/catalog"
	"libreshelf/service"
)

func TestDeviceConnectRecoversSameProfileAndKeepsRevocation(t *testing.T) {
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	token := func(b byte) string { return base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)) }
	owner, device, other := token(1), token(2), token(3)
	server := httptest.NewTLSServer(NewMobile(app, owner))
	defer server.Close()
	call := func(method, path, key, bearer, origin, client string, status int, code string, out any) {
		t.Helper()
		encoded, _ := json.Marshal(map[string]string{"token": key})
		r, err := http.NewRequestWithContext(t.Context(), method, server.URL+"/api/v1/auth/"+path, bytes.NewReader(encoded))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-LibreShelf-Client", client)
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		response, err := server.Client().Do(r)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		defer response.Body.Close()
		if response.StatusCode != status {
			t.Fatalf("%s: HTTP %d вместо %d", path, response.StatusCode, status)
		}
		if code != "" {
			var problem struct{ Code string }
			if err := json.NewDecoder(response.Body).Decode(&problem); err != nil || problem.Code != code {
				t.Fatalf("%s: код %q вместо %q (%v)", path, problem.Code, code, err)
			}
		}
		if out != nil {
			if err := json.NewDecoder(response.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
	}
	const route = "device-connect"
	for _, restriction := range []struct{ bearer, origin, client string }{
		{"", "", "web"}, {"", server.URL, "android"}, {owner, "", "android"},
	} {
		call(http.MethodPost, route, device, restriction.bearer, restriction.origin, restriction.client, http.StatusForbidden, "device_connect_unavailable", nil)
	}
	for _, key := range []string{"", "неверный ключ", owner} {
		call(http.MethodPost, route, key, "", "", "android", http.StatusBadRequest, "invalid_device_token", nil)
	}
	var first, repeated, second catalog.ProfileSession
	call(http.MethodPost, route, device, "", "", "android", http.StatusOK, "", &first)
	call(http.MethodPost, route, device, "", "", "android", http.StatusOK, "", &repeated)
	call(http.MethodPost, route, other, "", "", "android", http.StatusOK, "", &second)
	if first.Token != device || !first.Profile.Device || !catalog.ValidProfileID(first.Profile.ID) ||
		first != repeated || second.Profile.ID == first.Profile.ID {
		t.Fatal("повторное подключение и отдельные устройства должны получить правильные профили")
	}
	call(http.MethodGet, "devices", "", first.Token, "", "android", http.StatusForbidden, "", nil)
	call(http.MethodPost, "devices/"+first.Profile.ID+"/revoke", "", owner, "", "android", http.StatusOK, "", nil)
	call(http.MethodGet, "profile", "", first.Token, "", "android", http.StatusUnauthorized, "", nil)
	call(http.MethodPost, route, device, "", "", "android", http.StatusForbidden, "device_revoked", nil)
	call(http.MethodPost, "logout", "", second.Token, "", "android", http.StatusOK, "", nil)
	call(http.MethodPost, route, other, "", "", "android", http.StatusForbidden, "device_revoked", nil)
	var devices []catalog.DeviceProfile
	call(http.MethodGet, "devices", "", owner, "", "android", http.StatusOK, "", &devices)
	if len(devices) != 0 {
		t.Fatal("отключённые устройства остаются в списке действующих")
	}
}

func TestDeviceConnectRejectsUnprotectedOrPublicRequests(t *testing.T) {
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	for _, check := range []struct {
		url, peer, message string
		handler            http.Handler
	}{
		{"http://192.168.1.20:7410", "192.168.1.21:60000", "upgrade_required", NewMobile(app, "owner-token")},
		{"https://192.168.1.20:7411", "203.0.113.21:60000", "только из локальной сети", NewMobile(app, "owner-token")},
		{"https://home.example.test", "192.168.1.21:60000", "device_connect_unavailable", NewMobile(app, "owner-token")},
		{"https://127.0.0.1:7412", "127.0.0.1:60000", "device_connect_unavailable", NewLoopback(app)},
	} {
		r := httptest.NewRequest(http.MethodPost, check.url+"/api/v1/auth/device-connect", strings.NewReader(`{}`))
		r.RemoteAddr = check.peer
		r.Header.Set("X-LibreShelf-Client", "android")
		w := httptest.NewRecorder()
		check.handler.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), check.message) {
			t.Fatalf("%s: HTTP %d не соответствует запрету подключения", check.url, w.Code)
		}
	}
}
