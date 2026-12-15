package integration

import (
	"libreshelf/config"
	"libreshelf/httpapi"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestMobileAccessHasIndependentTokenAndKeepsDesktopSettings(t *testing.T) {
	app := newApp(t, t.TempDir())
	const cliToken = "legacy-cli-authentication-token"
	const phoneToken = "temporary-mobile-session-token"
	settings := app.Config()
	settings.Server.AllowRemote = true
	settings.Server.Token = cliToken
	if err := app.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	loopback := httpapi.NewLoopback(app)
	mobile := httpapi.NewMobile(app, phoneToken)
	check := func(handler http.Handler, value, remote string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/health", nil)
		req.RemoteAddr = remote
		req.Header.Set("Authorization", value)
		reply := httptest.NewRecorder()
		handler.ServeHTTP(reply, req)
		if reply.Code != want {
			t.Fatalf("доступ к API: HTTP %d, ожидалось %d", reply.Code, want)
		}
	}
	check(loopback, "", "127.0.0.1:12345", http.StatusOK)
	check(loopback, "Bearer "+phoneToken, "192.168.1.100:12345", http.StatusForbidden)
	check(mobile, "", "192.168.1.100:12345", http.StatusUnauthorized)
	check(mobile, "Bearer "+cliToken, "192.168.1.100:12345", http.StatusUnauthorized)
	check(mobile, "Bearer "+phoneToken, "192.168.1.100:12345", http.StatusOK)
	check(mobile, "Bearer "+phoneToken, "203.0.113.20:12345", http.StatusForbidden)
	check(httpapi.NewMobile(app, ""), "", "192.168.1.100:12345", http.StatusUnauthorized)

	authorized := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+phoneToken)
		mobile.ServeHTTP(w, r)
	})
	response := apiRequest(t, authorized, http.MethodGet, "/api/v1/settings", nil)
	var visible config.Config
	decodeResponse(t, response, &visible)
	if response.Header().Get("X-LibreShelf-Access") != "reader" || apiRequest(t, loopback, http.MethodGet, "/api/v1/settings", nil).Header().Get("X-LibreShelf-Access") != "" {
		t.Fatal("возможности мобильного и настольного интерфейсов не различены")
	}
	if strings.Contains(response.Body.String(), cliToken) || strings.Contains(response.Body.String(), phoneToken) || !reflect.DeepEqual(visible.Reader, settings.Reader) {
		t.Fatal("настройки телефона содержат секрет или искажённые параметры чтения")
	}
	for _, blocked := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/backup"},
		{http.MethodPost, "/api/v1/backup/restore"},
		{http.MethodPost, "/api/v1/imports"},
		{http.MethodPost, "/api/v1/sources"},
		{http.MethodPost, "/api/v1/sources/preview"},
		{http.MethodGet, "/api/v1/sources/local/browse"},
		{http.MethodPost, "/api/v1/sources/local/acquire"},
		{http.MethodPost, "/api/v1/maintenance/enrich"},
	} {
		if reply := apiRequest(t, authorized, blocked.method, blocked.path, nil); reply.Code != http.StatusForbidden {
			t.Fatalf("мобильное подключение получило административную операцию %s: HTTP %d", blocked.path, reply.Code)
		}
	}
	visible.Reader.FontSize++
	visible.Server = config.Server{Address: "0.0.0.0:1234", AllowRemote: true, Token: "изменение с телефона"}
	visible.PDF.TextCommand = "tool-from-phone"
	visible.Network.AllowRemoteMetadata = true
	visible.Storage.MaxBookMB = 16
	visible.Indexing.Workers = 4
	decodeResponse(t, apiRequest(t, authorized, http.MethodPut, "/api/v1/settings", visible), new(config.Config))
	if current := app.Config(); current.Server != settings.Server || current.Reader.FontSize != visible.Reader.FontSize ||
		current.PDF != settings.PDF || current.Network != settings.Network || current.Storage != settings.Storage || current.Indexing != settings.Indexing {
		t.Fatalf("параметры подключения или чтения после сохранения: %+v", current.Reader)
	}
}
