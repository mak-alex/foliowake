package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"libreshelf/web"
)

const deviceProfileID = "0123456789abcdef0123456789abcdef"

func TestDeviceInvitationRejectsUnsafeLinks(t *testing.T) {
	pin := strings.Repeat("b", 64)
	code := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	const server = "https://192.168.1.3:7411"
	link := web.AndroidDeviceLink(server, pin, code)
	page := web.AndroidDeviceInviteURL("http://192.168.1.3:7410", server, pin, code)
	for _, address := range []string{link, page} {
		if p, err := parseDeviceInvitation(address); err != nil || p.origin.String() != server ||
			p.pin != pin || p.invite != code || !p.device || p.token != "" || !isDeviceInvitationAddress(address) {
			t.Fatalf("Проверка приглашения: %v", err)
		}
	}
	if isDeviceInvitationAddress(server) {
		t.Fatal("Адрес сервера ошибочно распознан как приглашение")
	}
	for _, rejected := range []string{
		web.AndroidDeviceLink("http://192.168.1.3:7410", pin, code),
		web.AndroidDeviceLink("https://example.org:7411", pin, code),
		web.AndroidDeviceLink("https://192.168.1.3:7411/?book="+deviceProfileID, pin, code),
		web.AndroidDeviceLink("https://192.168.1.3:7411", pin, code+"="),
		link + "&pin=" + pin,
		link + "#access=hidden",
		strings.Replace(link, "://device?", "://evil@device?", 1),
		strings.Replace(page, "192.168.1.3:7410/", "192.168.1.4:7410/", 1),
		strings.Replace(page, "#", "?", 1),
		page + "&pin=" + pin,
	} {
		if _, err := parseDeviceInvitation(rejected); !errors.Is(err, errDeviceInvite) {
			t.Fatalf("Неверное приглашение было принято: %v", err)
		}
	}
}

func TestAddressConnectReusesDeviceAfterLostResponse(t *testing.T) {
	files := pairingFiles{dir: t.TempDir(), noBackup: t.TempDir()}
	var requests int
	var savedToken string
	var mu sync.Mutex
	server, pin, client := invitationTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests++
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/auth/device-connect" || r.TLS == nil ||
			r.Header.Get("Authorization") != "" || r.Header.Get("X-LibreShelf-Client") != "android" {
			t.Error("Вход по адресу должен использовать защищённый вызов подключения устройства")
		}
		var payload map[string]string
		if json.NewDecoder(r.Body).Decode(&payload) != nil || len(payload) != 1 || !validDeviceInviteCode(payload["token"]) {
			t.Error("В запросе нужен только ключ устройства")
		}
		if requests == 1 {
			savedToken = payload["token"]
			_, _ = fmt.Fprint(w, "{")
			return
		}
		if savedToken != payload["token"] {
			t.Error("Повторное подключение использует другой ключ устройства")
		}
		_, _ = fmt.Fprintf(w, `{"token":%q,"profile":{"id":%q,"device":true}}`, savedToken, deviceProfileID)
	}))
	p, err := parsePairing(server, "")
	if err != nil {
		t.Fatal(err)
	}
	p.pin = pin
	if _, err := files.connectDevice(t.Context(), client, p); !errors.Is(err, errDeviceRetry) {
		t.Fatalf("Ожидалась временная ошибка: %v", err)
	}
	connected, err := files.connectDevice(t.Context(), client, p)
	mu.Lock()
	count, token := requests, savedToken
	mu.Unlock()
	if err != nil || !connected.device || connected.accountID != deviceProfileID || connected.pin != pin || count != 2 {
		t.Fatalf("Не восстановилось подключение устройства: %v", err)
	}
	if err := files.save(connected); err != nil {
		t.Fatal(err)
	}
	if restored, err := files.load(); err != nil || restored.token != token || !restored.device {
		t.Fatalf("Ключ устройства не сохранился для следующего открытия: %v", err)
	}
}

func TestDeviceInvitationRecoversLostReplyAndKeepsKeysOutOfBackup(t *testing.T) {
	grant := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	files := pairingFiles{dir: t.TempDir(), noBackup: t.TempDir()}
	owner, err := parsePairing("192.168.1.31:7410", "savedOwnerTokenLongerThanTwentyFour")
	if err != nil || files.save(owner) != nil {
		t.Fatal("Не удалось сохранить исходное подключение")
	}
	var requests, claims int
	var credential string
	var mu sync.Mutex
	server, pin, client := invitationTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests++
		if r.Header.Get("X-LibreShelf-Client") != "android" || r.TLS == nil {
			t.Error("Запрос подключения не обозначен как защищённый запрос APK")
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/auth/device-redeem":
			var request struct{ Invite, Token string }
			if json.NewDecoder(r.Body).Decode(&request) != nil || request.Invite != grant ||
				r.Header.Get("Authorization") != "" || !validDeviceInviteCode(request.Token) || request.Token == owner.token {
				t.Error("Некорректный запрос погашения приглашения")
			}
			pending, err := files.pendingDevice()
			if err != nil || pending.Token != request.Token {
				t.Error("Ключ устройства не сохранён до погашения")
			}
			claims++
			credential = request.Token
			_, _ = fmt.Fprint(w, "{")
		case "GET /api/v1/auth/profile":
			if r.Header.Get("Authorization") != "Bearer "+credential {
				t.Error("Восстановление использует другой ключ устройства")
			}
			if requests == 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = fmt.Fprintf(w, `{"id":%q,"device":true}`, deviceProfileID)
		default:
			t.Errorf("Некорректный путь запроса: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	p, err := parseDeviceInvitation(web.AndroidDeviceLink(server, pin, grant))
	if err != nil {
		t.Fatal(err)
	}
	wrongPin := p
	wrongPin.pin = strings.Repeat("0", 64)
	wrongPin.token = grant
	if _, err := redeemDevice(t.Context(), client, wrongPin, false); !errors.Is(err, errDeviceRetry) {
		t.Fatalf("Неверный отпечаток распознан неправильно: %v", err)
	}
	if _, err := files.acceptDevice(t.Context(), client, p); !errors.Is(err, errDeviceRetry) {
		t.Fatalf("Ожидалась временная ошибка: %v", err)
	}
	old, err := files.load()
	if err != nil || old.token != owner.token || old.origin.String() != owner.origin.String() {
		t.Fatalf("Сбой погашения изменил действующее подключение: %v", err)
	}
	recovered, err := files.acceptDevice(t.Context(), client, p)
	if err != nil || recovered.accountID != deviceProfileID || !recovered.device || recovered.invite != "" {
		t.Fatalf("Не удалось восстановить профиль: %v", err)
	}
	mu.Lock()
	if claims != 1 || requests != 3 || recovered.token != credential {
		t.Error("Восстановление повторно погасило приглашение либо сменило ключ")
	}
	mu.Unlock()
	if err := files.save(recovered); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(files.dir, "server.json"))
	if err != nil || strings.Contains(string(raw), recovered.token) || strings.Contains(string(raw), grant) {
		t.Fatal("Данные восстановления попали в каталог, включаемый в резервную копию")
	}
	files.clearPendingDevice()
	if restored, err := files.load(); err != nil || restored.token != recovered.token || restored.accountID != deviceProfileID || !restored.device {
		t.Fatalf("Сохранённый профиль устройства не восстановился: %v", err)
	}
	if restored, err := (pairingFiles{dir: files.dir, noBackup: t.TempDir()}).load(); err == nil || restored.origin != nil {
		t.Fatal("Резервная копия без ключа позволила восстановить профиль устройства")
	}
}

func invitationTestServer(t *testing.T, handler http.Handler) (string, string, *http.Client) {
	t.Helper()
	ip := net.IPv4(192, 168, 1, 3)
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), IPAddresses: []net.IP{ip},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &private.PublicKey, private)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: private}}}
	server.StartTLS()
	t.Cleanup(server.Close)
	client := lanClient()
	dial := client.Transport.(*http.Transport).DialContext
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dial(ctx, network, server.Listener.Addr().String())
	}
	return "https://" + net.JoinHostPort(ip.String(), "7411"), fmt.Sprintf("%x", sha256.Sum256(server.Certificate().RawSubjectPublicKeyInfo)), client
}
