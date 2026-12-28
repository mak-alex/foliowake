package httpapi

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"libreshelf/service"
)

func TestFolioInkRegistrationRequiresSelectedLANAndSNI(t *testing.T) {
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	bound := netip.MustParseAddrPort("10.0.1.2:7411")
	subnet := netip.MustParsePrefix("10.0.1.0/24")
	mobile := NewMobile(app, strings.Repeat("x", 43))
	secured := WithFolioInkPairing(mobile, bound, subnet)
	request := func() *http.Request {
		req := httptest.NewRequest("POST", "/api/v1/auth/device-connect", strings.NewReader("{}"))
		req.Host = bound.String()
		req.RemoteAddr = "10.0.1.3:4500"
		req.TLS = &tls.ConnectionState{ServerName: FolioInkServerName}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-LibreShelf-Client", "folioink")
		return req
	}
	check := func(handler http.Handler, r *http.Request, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("HTTP %d вместо %d", w.Code, want)
		}
	}
	// Пустой ключ доходит до проверки данных лишь после проверки соединения.
	check(secured, request(), 400)
	check(mobile, request(), 403)
	for name, change := range map[string]func(*http.Request){
		"no TLS":      func(r *http.Request) { r.TLS = nil },
		"other SNI":   func(r *http.Request) { r.TLS.ServerName = "localhost" },
		"another LAN": func(r *http.Request) { r.RemoteAddr = "10.0.2.3:4500" },
		"wrong host":  func(r *http.Request) { r.Host = "10.0.1.1:7411" },
		"origin":      func(r *http.Request) { r.Header.Set("Origin", "https://"+bound.String()) },
		"proxy":       func(r *http.Request) { r.Header.Set("X-Forwarded-For", "10.0.1.3") },
		"browser":     func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-origin") },
		"cookie":      func(r *http.Request) { r.Header.Set("Cookie", "a=b") },
		"credentials": func(r *http.Request) { r.Header.Set("Authorization", "Bearer abc") },
		"duplicate":   func(r *http.Request) { r.Header.Add("X-LibreShelf-Client", "folioink") },
	} {
		t.Run(name, func(t *testing.T) {
			r := request()
			change(r)
			w := httptest.NewRecorder()
			secured.ServeHTTP(w, r)
			if w.Code != 403 {
				t.Fatalf("HTTP %d вместо запрета", w.Code)
			}
		})
	}
	info := &FolioInkDiscovery{Port: bound.Port(), CA: "example", SHA256: "digest"}
	guest := NewLANReaderWithFolioInk(app, bound, subnet, "", info)
	query := httptest.NewRequest("GET", "/api/v1/folioink", nil)
	query.Host = bound.String()
	query.RemoteAddr = "10.0.1.3:4500"
	check(guest, query, 200)
	check(NewLANReader(app, bound, subnet, ""), query, 403)
	query.RemoteAddr = "10.0.2.3:4500"
	check(guest, query, 403)
}
