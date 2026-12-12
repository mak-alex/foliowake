package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

func TestCrashIssueURLOnlyAllowsTheFoliowakeBugForm(t *testing.T) {
	const base = "https://github.com/mak-alex/foliowake/issues/new"
	const query = "?template=bug.yml&title=Crash&version=0.3.2&environment=Android&result=Crash&attachments=diagnostics"
	for _, tc := range []struct {
		address string
		allow   bool
	}{
		{base + query, true},
		{base, false},
		{base + query + "&title=Duplicate", false},
		{base + query + "&redirect=https://example.org", false},
		{base + query + "#fragment", false},
		{base + query + strings.Repeat("a", 2500), false},
		{"https://github.com.example.org/mak-alex/foliowake/issues/new" + query, false},
		{"https://github.com/another/project/issues/new" + query, false},
		{"https://github.com:443/mak-alex/foliowake/issues/new" + query, false},
	} {
		u, err := url.Parse(tc.address)
		if err != nil || crashIssueURL(u) != tc.allow {
			t.Errorf("неожиданный результат проверки %q: %v", tc.address, err)
		}
	}
}

func TestGatewayKeepsSessionWhenLibraryScreenIsReplaced(t *testing.T) {
	s := newReaderSession(t.Context(), pairing{}, nil)
	defer s.close()
	var g gateway
	first, replacement := new(mygo.Page), new(mygo.Page)
	g.attach(first, s)
	g.attach(replacement, s)
	g.detach(first)
	if g.session != s || g.page != replacement || s.ctx.Err() != nil {
		t.Fatal("замена экрана закрыла действующий сеанс")
	}
	g.detach(replacement)
	select {
	case <-s.ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("закрытие действующего экрана не завершило сеанс")
	}
}

func TestAndroidSearchKeepsLocalAndServerPagesDistinct(t *testing.T) {
	var expired atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/books" || r.URL.Query().Get("q") != "Comet" || r.URL.Query().Has("search_scope") {
			t.Errorf("сервер получил неожиданный запрос: %s", r.URL)
		}
		if expired.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		offlineJSON(w, http.StatusOK, map[string]any{"items": []localRecord{{ID: strings.Repeat("b", 32)}}})
	}))
	t.Cleanup(server.Close)
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := newReaderSession(t.Context(), pairing{origin: origin, accountID: "test-profile"}, server.Client())
	t.Cleanup(s.close)
	s.local, err = openLocalLibrary(t.TempDir(), "test-profile", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.local.reader.Close)
	local := discoveryFixture("a", "Local Comet", "en", "", "", 0)
	local.Record.DeviceBook, local.ImportTarget, local.RemoteID = true, s.local.profileKey, strings.Repeat("b", 32)
	storeDiscoveryFixture(t, s.local, local, true)
	s.online.Store(true)

	request := func(parameters string, status int) []localRecord {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, s.androidOrigin()+"/api/v1/books?q=Comet&"+parameters, nil)
		s.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("ожидался HTTP %d, получен %d: %s", status, w.Code, w.Body.String())
		}
		var page struct{ Items []localRecord }
		if status == http.StatusOK && json.Unmarshal(w.Body.Bytes(), &page) != nil {
			t.Fatalf("ожидалась страница книг: %s", w.Body.String())
		}
		return page.Items
	}

	if got := request("device=true&search_scope=device", http.StatusOK); len(got) != 1 ||
		got[0].ID != local.Record.ID || got[0].SearchRemoteID != local.RemoteID {
		t.Fatalf("устройство не вернуло файл и привязку: %+v", got)
	}
	if got := request("search_scope=server", http.StatusOK); len(got) != 1 || got[0].ID != local.RemoteID {
		t.Fatalf("серверная страница не отделена от устройства: %+v", got)
	}
	expired.Store(true)
	request("search_scope=server", http.StatusForbidden)
	request("search_scope=server", http.StatusServiceUnavailable)
	if got := request("", http.StatusOK); len(got) != 1 || got[0].ID != local.Record.ID || got[0].SearchRemoteID != "" {
		t.Fatalf("обычная библиотека потеряла офлайн-подстановку: %+v", got)
	}
}

func TestGatewayKeepsTokenUpstreamAndPreservesReaderRequests(t *testing.T) {
	const token = "123456789abcdefghijklmnopqrstuvwx"
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/settings" {
			if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
				t.Error("при проверке сервера переданы данные входа")
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		calls.Add(1)
		if r.Host != "192.168.1.12:19560" || r.Header.Get("Authorization") != "Bearer "+token ||
			r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || r.Header.Get("Cookie") != "" {
			t.Error("запрос к серверу содержит непредусмотренные заголовки или адрес")
		}
		switch r.URL.Path {
		case "/api/v1/health":
			_, _ = io.WriteString(w, `{"version":"0.1.0","ready":true}`)
		case "/api/v1/books/book/state":
			data, _ := io.ReadAll(r.Body)
			if r.Method != http.MethodPatch || string(data) != `{"favorite":true}` ||
				r.Header.Get("X-LibreShelf-Client") != "android" || r.Header.Get("Content-Type") != "application/json" {
				t.Error("изменение состояния не прошло через посредника")
			}
			_, _ = io.WriteString(w, "{}")
		case "/api/v1/books/book/download":
			if r.Header.Get("Range") != "bytes=0-2" {
				t.Error("потерян диапазон содержимого")
			}
			w.Header().Set("Content-Range", "bytes 0-2/50")
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Set-Cookie", "example=ignored")
			w.Header().Set("X-LibreShelf-Access", "reader")
			w.Header().Set("X-LibreShelf-Cover-State", "ready")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = io.WriteString(w, "PDF")
		case "/api/v1/books/redirect":
			http.Redirect(w, r, "https://example.invalid/", http.StatusFound)
		case "/api/v1/books/expired":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			t.Error("недопустимый маршрут достиг сервера")
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	client := lanClient()
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "192.168.1.12:19560" {
			t.Errorf("сетевое обращение к неожиданному адресу %q", address)
		}
		return (&net.Dialer{}).DialContext(ctx, network, upstream.Listener.Addr().String())
	}
	pair, err := parsePairing("192.168.1.12:19560", token)
	if err != nil {
		t.Fatal(err)
	}
	session := newReaderSession(t.Context(), pair, client)
	defer session.close()
	if err := session.probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, session.androidOrigin()+path, strings.NewReader(body))
		r.Header["origin"] = []string{session.androidOrigin()}
		r.Header["sec-fetch-site"] = []string{"same-origin"}
		r.Header["cookie"] = []string{"example=ignored"}
		r.Header["authorization"] = []string{"untrusted-client-value"}
		r.Header["content-type"] = []string{"application/json"}
		r.Header["x-libreshelf-client"] = []string{"untrusted-client-value"}
		r.Header["range"] = []string{"bytes=0-2"}
		w := httptest.NewRecorder()
		session.ServeHTTP(w, r)
		return w
	}
	if code := request(http.MethodPatch, "/api/v1/books/book/state", `{"favorite":true}`).Code; code != 200 {
		t.Fatalf("позиция или состояние не сохраняется: HTTP %d", code)
	}
	pdf := request(http.MethodGet, "/api/v1/books/book/download", "")
	if pdf.Code != http.StatusPartialContent || pdf.Body.String() != "PDF" || pdf.Header().Get("Content-Range") == "" || pdf.Header().Get("Set-Cookie") != "" ||
		pdf.Header().Get("X-LibreShelf-Access") != "reader" || pdf.Header().Get("X-LibreShelf-Cover-State") != "ready" {
		t.Fatal("ответ с диапазоном PDF не сохранил только необходимые данные")
	}
	redirect := request(http.MethodGet, "/api/v1/books/redirect", "")
	if redirect.Code != http.StatusBadGateway || redirect.Header().Get("Location") != "" {
		t.Fatal("перенаправление сервера принято")
	}
	expired := request(http.MethodGet, "/api/v1/books/expired", "")
	if expired.Code != http.StatusForbidden || !strings.Contains(expired.Body.String(), "session_expired") {
		t.Fatal("истёкший токен оставил ввод credentials внутри WebView")
	}
	foreign := httptest.NewRequest(http.MethodGet, session.androidOrigin()+"/api/v1/health", nil)
	foreign.Header["origin"] = []string{"https://example.invalid"}
	blocked := httptest.NewRecorder()
	session.ServeHTTP(blocked, foreign)
	if blocked.Code != http.StatusForbidden || session.readerNavigation(session.appOrigin()+"/api/v1/books/book/download") {
		t.Fatal("внешний источник или навигация к ответу API разрешены")
	}
	for _, blocked := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/maintenance/enrich"},
		{http.MethodGet, "/api/v1/books/book/metadata/history"},
	} {
		disallowed := request(blocked.method, blocked.path, "")
		var answer map[string]string
		if disallowed.Code != http.StatusNotFound || calls.Load() != 5 ||
			json.Unmarshal(disallowed.Body.Bytes(), &answer) != nil || answer["code"] != "route_unavailable" || answer["error"] == "" {
			t.Fatalf("маршрут %s: HTTP %d, запросов %d, ответ %q", blocked.path, disallowed.Code, calls.Load(), disallowed.Body.String())
		}
	}
}

func TestGatewayEndpointFailurePreservesUsableServerConnection(t *testing.T) {
	for _, test := range []struct {
		name, path     string
		upstream, want int
		online         bool
	}{
		{"ошибка подборки", "/api/v1/discovery?lane=genres", http.StatusInternalServerError, http.StatusInternalServerError, true},
		{"срок запроса подборки", "/api/v1/discovery?lane=genres", 0, http.StatusGatewayTimeout, true},
		{"медленный каталог", "/api/v1/books", 0, http.StatusGatewayTimeout, true},
		{"не готовы источники", "/api/v1/sources", http.StatusServiceUnavailable, http.StatusServiceUnavailable, true},
		{"отказ авторизации", "/api/v1/discovery?lane=genres", http.StatusUnauthorized, http.StatusServiceUnavailable, false},
		{"потеря связи", "/api/v1/discovery?lane=genres", -1, http.StatusServiceUnavailable, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if test.upstream == 0 {
					<-r.Context().Done()
					return
				}
				w.WriteHeader(test.upstream)
			}))
			defer server.Close()
			if test.upstream < 0 {
				server.Close()
			}
			origin, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			session := newReaderSession(t.Context(), pairing{origin: origin, token: strings.Repeat("p", 40)}, lanClient())
			defer session.close()
			session.local, err = openLocalLibrary(t.TempDir(), "test", false)
			if err != nil {
				t.Fatal(err)
			}
			session.online.Store(true)
			ctx := t.Context()
			if test.upstream == 0 {
				bounded, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
				ctx = bounded
			}
			r := httptest.NewRequestWithContext(ctx, http.MethodGet, session.androidOrigin()+test.path, nil)
			w := httptest.NewRecorder()
			session.ServeHTTP(w, r)
			if w.Code != test.want || session.online.Load() != test.online {
				t.Fatalf("HTTP %d, соединение %t; ожидались HTTP %d, соединение %t", w.Code, session.online.Load(), test.want, test.online)
			}
		})
	}
}
