package mobilehost

import (
	"bytes"
	"encoding/json"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/service"
	"libreshelf/source"
	"libreshelf/web"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMobileAddressPrefersDefaultRoute(t *testing.T) {
	got := orderedMobileAddresses([]string{"192.168.139.3", "192.168.20.46", "192.168.20.46"}, "192.168.20.46")
	if !slices.Equal(got, []string{"192.168.20.46", "192.168.139.3"}) {
		t.Fatalf("адрес локальной сети уступил виртуальному мосту: %v", got)
	}
	got = orderedMobileAddresses([]string{"192.168.139.3"}, "10.0.0.9")
	if !slices.Equal(got, []string{"192.168.139.3"}) {
		t.Fatalf("маршрут через исключённый интерфейс изменил доступный адрес: %v", got)
	}
}

func TestMobileTokenSurvivesAppRestart(t *testing.T) {
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	first := New(t.Context(), app, "", nil)
	initial, err := first.Start("0.0.0.0", 0)
	if err != nil {
		t.Fatal(err)
	}
	first.Close()
	second := New(t.Context(), app, "", nil)
	defer second.Stop()
	restarted, err := second.Start("0.0.0.0", 0)
	if err != nil || len(initial.Token) != 43 || restarted.Token != initial.Token ||
		len(initial.Fingerprint) != 64 || restarted.Fingerprint != initial.Fingerprint || initial.SecureQR == "" {
		t.Fatalf("перезапуск не сохранил доступ подключённых устройств: %v", err)
	}
}

func TestBookURLRequiresRunningServer(t *testing.T) {
	var server Server
	if link, err := server.BookURL(strings.Repeat("a", 32)); link != "" || err != ErrServerNotRunning {
		t.Fatalf("BookURL without server = %q, %v", link, err)
	}
}

func TestMobileServerSharesStateAndRevokesTokenOnStop(t *testing.T) {
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	server := New(t.Context(), app, "", nil)
	defer server.Stop()
	initial := server.Status()
	if initial.Running || initial.Token != "" || initial.URL != "" || server.ListenAddress() != "" {
		t.Fatal("мобильный сервер сам запустился")
	}
	if len(initial.Addresses) == 0 {
		t.Skip("для сетевого сценария нужен локальный IPv4 интерфейс")
	}
	const sourceID, key = "mobile", "fixture"
	entry := source.Entry{SourceID: sourceID, Key: key, Format: "txt", Metadata: book.Metadata{Title: "Общая книга"}}
	if err := app.Catalog.UpsertBatch(t.Context(), []source.Entry{entry}, 1); err != nil {
		t.Fatal(err)
	}
	id := catalog.ID(sourceID, key)
	running, err := server.Start("0.0.0.0", 0)
	if err != nil || !running.Running || len(running.Token) < 24 || !strings.HasPrefix(running.QR, "data:image/png;base64,") {
		t.Fatalf("запуск мобильного сервера: %v", err)
	}
	if bound := server.ListenAddress(); bound != server.active.listener.Addr().String() ||
		!strings.HasPrefix(bound, "0.0.0.0:") || !strings.HasPrefix(running.URL, "http://"+initial.Addresses[0]+":") {
		t.Fatalf("ожидается общий слушатель и адрес конкретного интерфейса: %s", running.URL)
	}
	grant, err := app.Catalog.CreateDeviceInvite(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	deviceQR, err := server.DeviceInviteQR(grant.Invite)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(deviceQR["url"], running.URL+web.AndroidDeviceInvitationPath+"#") ||
		web.AndroidDeviceInviteLink(deviceQR["url"]) != web.AndroidDeviceLink(running.SecureURL, running.Fingerprint, grant.Invite) ||
		!strings.HasPrefix(deviceQR["qr"], "data:image/png;base64,") || strings.Contains(deviceQR["url"], running.Token) {
		t.Fatal("QR должен вести на фактический HTTP-слушатель, а фрагмент должен хранить защищённое приглашение")
	}
	link, err := server.BookURL(id)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(link)
	if err != nil || parsed.Query().Get("book") != id || parsed.Fragment != "" || strings.Contains(link, running.Token) {
		t.Fatalf("ссылка на книгу недопустима: %v", err)
	}
	client := &http.Client{Transport: &http.Transport{}, Timeout: 3 * time.Second}
	call := func(method, base, path, token string, data []byte) (int, error) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, base+"/api/v1"+path, bytes.NewReader(data))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-LibreShelf-Client", "integration")
		response, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		response.Body.Close()
		return response.StatusCode, nil
	}
	body, err := json.Marshal(map[string]bool{"favorite": true})
	if err != nil {
		t.Fatal(err)
	}
	if status, err := call(http.MethodPatch, running.URL, "/books/"+id+"/state", running.Token, body); err != nil || status != http.StatusOK {
		t.Fatalf("запись с телефона: HTTP %d, %v", status, err)
	}
	if record, err := app.Catalog.Get(t.Context(), id); err != nil || !record.State.Favorite {
		t.Fatalf("состояние не сохранилось в общей библиотеке: %v", err)
	}
	if stopped := server.Stop(); stopped.Running || stopped.Token != "" || stopped.QR != "" || server.ListenAddress() != "" {
		t.Fatal("после остановки мобильный сервер сохранил доступ")
	}
	if _, err := call(http.MethodGet, running.URL, "/health", running.Token, nil); err == nil {
		t.Fatal("остановленный слушатель ответил телефону")
	}
	second, err := server.Start(initial.Addresses[0], 0)
	if err != nil || second.Token == running.Token {
		t.Fatalf("новый запуск не заменил токен: %v", err)
	}
	if status, err := call(http.MethodGet, second.URL, "/health", running.Token, nil); err != nil || status != http.StatusUnauthorized {
		t.Fatalf("старый токен после повторного запуска: HTTP %d, %v", status, err)
	}
}
