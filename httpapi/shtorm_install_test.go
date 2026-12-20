package httpapi

import (
	"libreshelf/service"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestShtormInstallRequiresSecureOwner(t *testing.T) {
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	ctx := t.Context()
	invite, err := app.Catalog.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	member, err := app.Catalog.RegisterProfile(ctx, invite.Invite, "Reader", "reader@example.test", "test-fixture-password-123")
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
	const owner = "owner-test-token-at-least-24-characters"
	mobile := NewMobile(app, owner)
	guest := NewLANReader(app, netip.MustParseAddrPort("192.168.1.10:7410"), netip.MustParsePrefix("192.168.1.0/24"), "")
	call := func(handler http.Handler, method, url, token, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, method, url, strings.NewReader(body))
		req.RemoteAddr = "192.168.1.11:60000"
		req.Header.Set("X-LibreShelf-Client", "web")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	secure := "https://192.168.1.10:7410/api/v1"
	insecure := "http://192.168.1.10:7410/api/v1"
	path := "/narration/install"
	for _, tc := range []struct {
		name, base, token string
		handler           http.Handler
		code              int
	}{
		{"HTTP owner", insecure, owner, mobile, 403},
		{"reader", secure, member.Token, mobile, 403},
		{"device", secure, device.Token, mobile, 403},
		{"anonymous", secure, "", mobile, 401},
		{"LAN guest", insecure, "", guest, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
				if response := call(tc.handler, method, tc.base+path, tc.token, `{"model":"slow","confirm":true}`); response.Code != tc.code {
					t.Fatalf("%s: %d %s", method, response.Code, response.Body)
				}
			}
		})
	}
	if r := call(mobile, http.MethodGet, secure+path, owner, ""); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if r := call(mobile, http.MethodGet, secure+"/settings", owner, ""); r.Header().Get(shtormInstallHeader) != "1" {
		t.Fatal(r.Header())
	}
	for _, token := range []string{member.Token, device.Token} {
		if r := call(mobile, http.MethodGet, secure+"/settings", token, ""); r.Header().Get(shtormInstallHeader) != "" {
			t.Fatal("доступ выдан читателю")
		}
	}
	for _, body := range []string{`{"model":"slow"}`, `{"model":"../fast","confirm":true}`, `{"model":"slow","confirm":true,"command":"invalid"}`, `{"model":"fast","confirm":true,"profile":"/tmp"}`} {
		if r := call(mobile, http.MethodPost, secure+path, owner, body); r.Code != 400 {
			t.Fatal(r.Code, r.Body)
		}
	}
	if r := call(mobile, http.MethodPost, secure+path, owner, `{"model":"slow","confirm":true}`); r.Code != 503 {
		t.Fatal(r.Code, r.Body)
	}
	if len(app.Jobs.List()) != 0 {
		t.Fatal("неподтвержденная или недоступная установка запущена")
	}
}
