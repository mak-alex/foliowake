package mobilehost

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"libreshelf/service"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestLANReaderListenerLeavesMobileTLSProtected(t *testing.T) {
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	server := New(t.Context(), app, "", nil)
	defer server.Close()
	for _, invalid := range []string{"0.0.0.0", "127.0.0.1", "198.51.100.11"} {
		if _, err := server.StartWithLANReader(invalid, 0, true); err == nil {
			t.Fatalf("гостевой порт открылся на %s", invalid)
		}
	}
	addresses := mobileAddresses()
	if len(addresses) == 0 {
		t.Skip("для проверки нужен частный интерфейс IPv4")
	}
	status, err := server.StartWithLANReader(addresses[0], 0, true)
	if err != nil || !status.Running || status.BrowserURL == "" || status.SecureURL == "" {
		t.Fatalf("запуск гостевого HTTP и мобильного HTTPS: %v, %s", err, status.SecureError)
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) != 1 {
				return errors.New("неверная цепочка мобильного сертификата")
			}
			cert := state.PeerCertificates[0]
			key := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
			if hex.EncodeToString(key[:]) != status.Fingerprint {
				return errors.New("не подтверждён ключ мобильного сертификата")
			}
			u, err := url.Parse(status.SecureURL)
			if err != nil {
				return err
			}
			return cert.VerifyHostname(u.Hostname())
		},
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	get := func(base, path, token string, code int) http.Header {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != code {
			t.Fatalf("%s: HTTP %d вместо %d", path, res.StatusCode, code)
		}
		return res.Header
	}
	if got := get(status.BrowserURL, "/api/v1/settings", "", 200).Get("X-LibreShelf-Access"); got != "lan-reader" {
		t.Fatalf("неверный режим LAN: %s", got)
	}
	get(status.BrowserURL, "/connect/device", "", 200)
	get(status.BrowserURL, "/api/v1/auth/profile", status.Token, 403)
	get(status.SecureURL, "/api/v1/books", "", 401)
	get(status.SecureURL, "/api/v1/auth/profile", status.Token, 200)
}
