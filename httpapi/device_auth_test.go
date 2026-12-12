package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"libreshelf/catalog"
	"libreshelf/service"
)

func TestDevicePairingProtectsProfilesAndSurvivesRestart(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	app, err := service.New(ctx, service.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	token := func(b byte) string {
		return base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32))
	}
	owner := token(1)
	server := httptest.NewTLSServer(NewMobile(app, owner))
	defer func() {
		server.Close()
		_ = app.Close()
	}()
	request := func(method, path, bearer string, body any, expected int, out any) {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, method, server.URL+"/api/v1"+path, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-LibreShelf-Client", "test")
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		reply, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer reply.Body.Close()
		payload, err := io.ReadAll(reply.Body)
		if err != nil || reply.StatusCode != expected {
			t.Fatalf("%s %s: HTTP %d, ожидалось %d: %s (%v)", method, path, reply.StatusCode, expected, payload, err)
		}
		if out != nil && json.Unmarshal(payload, out) != nil {
			t.Fatalf("%s %s: неожиданный ответ %s", method, path, payload)
		}
	}
	shared, err := app.ImportBook(ctx, "Общая.txt", strings.NewReader("Тестовая книга для двух устройств."))
	if err != nil {
		t.Fatal(err)
	}
	var first, second catalog.ProfileSession
	var invite catalog.ProfileInvite
	loopback := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7412/api/v1/auth/device-invites", nil)
	loopback.RemoteAddr = "127.0.0.1:42140"
	loopback.Header.Set("X-LibreShelf-Client", "test")
	recorder := httptest.NewRecorder()
	NewLoopback(app).ServeHTTP(recorder, loopback)
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &invite) != nil {
		t.Fatalf("владелец не может выдать приглашение в локальном окне: %d %s", recorder.Code, recorder.Body.String())
	}
	request("POST", "/auth/device-redeem", "", map[string]string{"invite": invite.Invite, "token": owner}, 400, nil)
	request("POST", "/auth/device-redeem", "", map[string]string{"invite": invite.Invite, "token": token(2)}, 200, &first)
	if first.Token != token(2) || !first.Profile.Device || first.Profile.Email != "" || !catalog.ValidProfileID(first.Profile.ID) {
		t.Fatalf("неверный профиль устройства: %+v", first.Profile)
	}
	request("POST", "/auth/device-redeem", "", map[string]string{"invite": invite.Invite, "token": token(3)}, 400, nil)
	request("POST", "/auth/device-invites", owner, nil, 200, &invite)
	request("POST", "/auth/device-redeem", "", map[string]string{"invite": invite.Invite}, 200, &second)
	if second.Token == "" || second.Profile.ID == first.Profile.ID {
		t.Fatalf("установки получили общий профиль: %+v, %+v", first.Profile, second.Profile)
	}
	request("POST", "/auth/device-invites", first.Token, nil, 403, nil)
	request("GET", "/auth/devices", "", nil, 401, nil)
	request("GET", "/auth/devices", first.Token, nil, 403, nil)
	request("POST", "/auth/devices/"+second.Profile.ID+"/revoke", first.Token, nil, 403, nil)
	request("POST", "/auth/totp/setup", first.Token, map[string]string{"password": "не используется"}, 403, nil)
	var devices []catalog.DeviceProfile
	request("GET", "/auth/devices", owner, nil, 200, &devices)
	if len(devices) != 2 || devices[0].Nickname == "" || devices[0].CreatedAt <= 0 {
		t.Fatalf("неполный список устройств: %+v", devices)
	}

	path := "/books/" + shared.ID
	request("PATCH", path+"/state", owner, map[string]string{"status": "finished"}, 200, nil)
	request("PATCH", path+"/state", first.Token, map[string]string{"status": "reading"}, 200, nil)
	for _, want := range []struct{ bearer, status string }{{owner, "finished"}, {first.Token, "reading"}, {second.Token, "unread"}} {
		var value catalog.Record
		request("GET", path, want.bearer, nil, 200, &value)
		if value.State.Status != want.status {
			t.Fatalf("профили не изолированы: %s вместо %s", value.State.Status, want.status)
		}
	}
	request("POST", "/auth/invites", owner, nil, 200, &invite)
	var account catalog.ProfileSession
	request("POST", "/auth/register", "", map[string]string{
		"invite": invite.Invite, "nickname": "TestReader", "email": "reader@example.test", "password": "Безопасный-тестовый-пароль",
	}, 200, &account)
	request("GET", "/auth/devices", account.Token, nil, 403, nil)
	request("POST", "/auth/devices/"+account.Profile.ID+"/revoke", owner, nil, 404, nil)
	request("GET", "/auth/profile", account.Token, nil, 200, nil)

	server.Close()
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := service.New(ctx, service.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	app = reopened
	server = httptest.NewTLSServer(NewMobile(app, owner))
	request("GET", "/auth/profile", first.Token, nil, 200, nil)
	var revoked map[string]bool
	for range 2 {
		request("POST", "/auth/devices/"+first.Profile.ID+"/revoke", owner, nil, 200, &revoked)
		if !revoked["ok"] {
			t.Fatal("отзыв не подтверждён")
		}
	}
	request("GET", "/auth/profile", first.Token, nil, 401, nil)
	request("GET", "/auth/profile", second.Token, nil, 200, nil)
	request("GET", "/auth/devices", owner, nil, 200, &devices)
	if len(devices) != 1 || devices[0].ID != second.Profile.ID {
		t.Fatalf("неверный список после отзыва: %+v", devices)
	}
	after, err := app.Catalog.Get(catalog.WithProfile(ctx, first.Profile.ID), shared.ID)
	if err != nil || after.State.Status != "reading" {
		t.Fatalf("прогресс удалён при отзыве: %+v, %v", after.State, err)
	}
}

func TestDevicePairingRejectsPlainLANAndUntrustedOrigins(t *testing.T) {
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	const owner = "owner-device-token-for-request-check"
	for _, test := range []struct {
		method, url, origin, client, code string
	}{
		{"POST", "http://192.168.1.20:7410/api/v1/auth/device-invites", "", "android", "upgrade_required"},
		{"POST", "http://192.168.1.20:7410/api/v1/auth/device-redeem", "", "android", "upgrade_required"},
		{"GET", "http://192.168.1.20:7410/api/v1/auth/devices", "", "", "upgrade_required"},
		{"POST", "https://192.168.1.20:7411/api/v1/auth/device-invites", "https://untrusted.test", "android", "Внешний origin"},
		{"POST", "https://192.168.1.20:7411/api/v1/auth/device-invites", "", "", "Отсутствует заголовок клиента"},
	} {
		req := httptest.NewRequest(test.method, test.url, nil)
		req.RemoteAddr = "192.168.1.21:60100"
		req.Header.Set("X-LibreShelf-Client", test.client)
		req.Header.Set("Authorization", "Bearer "+owner)
		req.Header.Set("Origin", test.origin)
		got := httptest.NewRecorder()
		NewMobile(app, owner).ServeHTTP(got, req)
		if got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), test.code) {
			t.Errorf("%s: %d %s", test.url, got.Code, got.Body.String())
		}
	}
	handler := NewMobile(app, owner)
	for attempt := range 13 {
		req := httptest.NewRequest(http.MethodPost, "https://192.168.1.20:7411/api/v1/auth/device-redeem", strings.NewReader(`{"invite":"неверный код"}`))
		req.RemoteAddr = "192.168.1.21:60100"
		req.Header.Set("X-LibreShelf-Client", "android")
		got := httptest.NewRecorder()
		handler.ServeHTTP(got, req)
		want := http.StatusBadRequest
		if attempt == 12 {
			want = http.StatusTooManyRequests
		}
		if got.Code != want {
			t.Fatalf("попытка %d: HTTP %d вместо %d", attempt+1, got.Code, want)
		}
	}
}
