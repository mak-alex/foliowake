package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"libreshelf/catalog"
	"libreshelf/service"
)

func TestAndroidFamilyLoginRegistersOnlyOnLocalTLS(t *testing.T) {
	ctx := t.Context()
	app, err := service.New(ctx, service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	const owner = "owner-family-token-at-least-24-characters"
	const password = "я"
	mobile := NewMobile(app, owner)
	request := func(handler http.Handler, scheme, host, peer, client, origin, login, pass, code string, cookie bool) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"login": login, "password": pass, "code": code, "cookie": cookie})
		r := httptest.NewRequest(http.MethodPost, scheme+"://"+host+"/api/v1/auth/login", bytes.NewReader(body)).WithContext(ctx)
		r.RemoteAddr = peer
		r.Header.Set("X-LibreShelf-Client", client)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	const host, peer = "192.168.1.20:7411", "192.168.1.21:60100"
	for _, check := range []struct {
		name, scheme, client, origin, host, peer string
		handler                                  http.Handler
		cookie                                   bool
		status                                   int
	}{
		{"открытый HTTP", "http", "android", "", host, peer, mobile, false, 403},
		{"веб-клиент", "https", "web", "", host, peer, mobile, false, 401},
		{"браузер", "https", "android", "https://" + host, host, peer, mobile, false, 401},
		{"чужой источник", "https", "android", "https://example.test", host, peer, mobile, false, 403},
		{"публичный адрес клиента", "https", "android", "", host, "198.51.100.8:60100", mobile, false, 403},
		{"публичный адрес сервера", "https", "android", "", "example.test:7411", peer, mobile, false, 401},
		{"веб-сессия", "https", "android", "", host, peer, mobile, true, 401},
		{"окно владельца", "https", "android", "", "127.0.0.1:7411", "127.0.0.1:60100", NewLoopback(app), false, 401},
	} {
		t.Run(check.name, func(t *testing.T) {
			w := request(check.handler, check.scheme, check.host, check.peer, check.client, check.origin, "reader", password, "", check.cookie)
			if w.Code != check.status {
				t.Fatalf("HTTP %d вместо %d: %s", w.Code, check.status, w.Body)
			}
		})
	}
	mobile = NewMobile(app, owner)
	login := func(name, pass, code string) *httptest.ResponseRecorder {
		return request(mobile, "https", host, peer, "android", "", name, pass, code, false)
	}
	for _, invalid := range []string{"", " \u00a0", "a\x00", strings.Repeat("я", 257)} {
		if w := login("reader", invalid, ""); w.Code != 400 || !bytes.Contains(w.Body.Bytes(), []byte("invalid_registration")) {
			t.Fatalf("Новый профиль принял некорректный пароль: %d %s", w.Code, w.Body)
		}
	}
	for _, name := range []string{"owner", "Владелец"} {
		if w := login(name, password, ""); w.Code != 400 {
			t.Fatalf("Разрешено создать профиль с именем владельца: %d %s", w.Code, w.Body)
		}
	}
	readSession := func(w *httptest.ResponseRecorder) catalog.ProfileSession {
		t.Helper()
		var value catalog.ProfileSession
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &value) != nil || value.Token == "" || value.Profile.ID == "" || w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("Не получена сессия учётной записи: %d %s", w.Code, w.Body)
		}
		return value
	}
	reads := make(chan *httptest.ResponseRecorder, 2)
	for _, name := range []string{"Reader", "READER"} {
		go func() { reads <- login(name, password, "") }()
	}
	first, second := readSession(<-reads), readSession(<-reads)
	if first.Profile.ID != second.Profile.ID || first.Profile.Email != "" || first.Profile.Device || first.Token == second.Token {
		t.Fatalf("Повторная регистрация создала другой профиль: %+v, %+v", first.Profile, second.Profile)
	}
	if w := login("reader", password+"!", ""); w.Code != 401 || !bytes.Contains(w.Body.Bytes(), []byte("invalid_credentials")) {
		t.Fatalf("Существующий профиль принял другой пароль: %d %s", w.Code, w.Body)
	}
	emailSession := readSession(login("reader@example.test", password, ""))
	if emailSession.Profile.Email != "reader@example.test" || emailSession.Profile.ID == first.Profile.ID {
		t.Fatalf("Не создан профиль с адресом электронной почты: %+v", emailSession.Profile)
	}
	profileCtx := catalog.WithProfile(ctx, first.Profile.ID)
	setup, err := app.Catalog.BeginProfileTOTP(profileCtx, password)
	if err != nil {
		t.Fatal(err)
	}
	step := time.Now().Unix() / 30
	if err := app.Catalog.SetProfileTOTP(profileCtx, true, password, profileTestTOTP(t, setup.Secret, step), first.Token); err != nil {
		t.Fatal(err)
	}
	if w := login("READER", password, ""); w.Code != 401 || !bytes.Contains(w.Body.Bytes(), []byte("totp_required")) {
		t.Fatalf("Существующий профиль больше не требует код: %d %s", w.Code, w.Body)
	}
	if value := readSession(login("reader", password, profileTestTOTP(t, setup.Secret, step+1))); value.Profile.ID != first.Profile.ID || !value.Profile.TwoFactor {
		t.Fatalf("Двухфакторный вход открыл другой профиль: %+v", value.Profile)
	}
}
