package mobilehost

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"libreshelf/catalog"
	"libreshelf/service"
)

func TestBrowserTLSKeepsSeparateAndroidCertificateAndAuthorization(t *testing.T) {
	browserDir := t.TempDir()
	browserLeaf, _, err := mobileCertificate(browserDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	certPath := filepath.Join(browserDir, "browser.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: browserLeaf.Certificate[0]}), 0600); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(browserDir, ".mobile-tls-key")
	if _, err := LoadBrowserCertificate("wrong.example.test", certPath, keyPath); err == nil {
		t.Fatal("принят сертификат другого DNS-имени")
	}
	browser, err := LoadBrowserCertificate("localhost", certPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	server := New(t.Context(), app, "", browser)
	defer server.Close()
	status, err := server.Start("0.0.0.0", 0)
	if err != nil || status.BrowserURL == "" || status.SecureURL == "" {
		t.Fatalf("запуск двух способов подключения: %v, %s", err, status.SecureError)
	}

	trust := x509.NewCertPool()
	if !trust.AppendCertsFromPEM(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: browserLeaf.Certificate[0]})) {
		t.Fatal("сертификат браузера не загружен")
	}
	browserTransport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: trust}}
	defer browserTransport.CloseIdleConnections()
	browserClient := &http.Client{Transport: browserTransport, Timeout: 3 * time.Second}
	call := func(client *http.Client, method, base, path, bearer, body string, want int) *http.Response {
		t.Helper()
		request, err := http.NewRequestWithContext(t.Context(), method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("X-LibreShelf-Client", "android")
		if bearer != "" {
			request.Header.Set("Authorization", "Bearer "+bearer)
		}
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = response.Body.Close() })
		if response.StatusCode != want {
			t.Fatalf("%s: HTTP %d вместо %d", path, response.StatusCode, want)
		}
		return response
	}
	call(browserClient, http.MethodGet, status.BrowserURL, "/api/v1/books", "", "", http.StatusUnauthorized)
	call(browserClient, http.MethodGet, status.BrowserURL, "/api/v1/books", status.Token, "", http.StatusOK)

	localURL := func(address string) string {
		parsed, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		parsed.Host = net.JoinHostPort("127.0.0.1", parsed.Port())
		return parsed.String()
	}
	// Устройство сверяет имя IP, единственный сертификат и ранее полученный открытый ключ.
	androidTransport := &http.Transport{TLSClientConfig: &tls.Config{
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) != 1 {
				return fmt.Errorf("ожидался один сертификат, получено %d", len(state.PeerCertificates))
			}
			cert := state.PeerCertificates[0]
			fingerprint := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
			if hex.EncodeToString(fingerprint[:]) != status.Fingerprint {
				return fmt.Errorf("предъявлен другой сертификат")
			}
			return cert.VerifyHostname("127.0.0.1")
		},
	}}
	defer androidTransport.CloseIdleConnections()
	android := &http.Client{Transport: androidTransport, Timeout: 3 * time.Second}
	const deviceConnect = "/api/v1/auth/device-connect"
	key := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{23}, 32))
	body, err := json.Marshal(map[string]string{"token": key})
	if err != nil {
		t.Fatal(err)
	}
	call(android, http.MethodPost, localURL(status.URL), deviceConnect, "", string(body), http.StatusForbidden)
	response := call(android, http.MethodPost, localURL(status.SecureURL), deviceConnect, "", string(body), http.StatusOK)
	var profile catalog.ProfileSession
	if err := json.NewDecoder(response.Body).Decode(&profile); err != nil || !profile.Profile.Device || profile.Token != key {
		t.Fatalf("Android не получил собственный профиль: %v", err)
	}
}
