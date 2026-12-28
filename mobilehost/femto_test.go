package mobilehost

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/service"
	"libreshelf/source"
)

func TestFemtoRootSurvivesRestartAndRejectsDamage(t *testing.T) {
	root := t.TempDir()
	leaf, first, err := femtoCertificate(root, 1234)
	if err != nil {
		t.Fatal(err)
	}
	second, again, err := femtoCertificate(root, 5678)
	if err != nil {
		t.Fatal(err)
	}
	if first.SHA256 != again.SHA256 || first.CA != again.CA || bytes.Equal(leaf.Certificate[0], second.Certificate[0]) {
		t.Fatal("при перезапуске нужно заменять только сертификат сервера")
	}
	cert := femtoCA(t, first)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	active, err := x509.ParseCertificate(second.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err = active.Verify(x509.VerifyOptions{DNSName: httpapi.FemtoServerName, Roots: pool}); err != nil {
		t.Fatal(err)
	}
	if active.VerifyHostname("localhost") == nil || active.PublicKey.(*ecdsa.PublicKey).Curve != elliptic.P256() || cert.PublicKey.(*ecdsa.PublicKey).Curve != elliptic.P256() {
		t.Fatal("неверное имя или тип ключа Femto")
	}
	path := filepath.Join(root, femtoRootName)
	info, err := os.Stat(path)
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatal("небезопасные права файла ключа")
	}
	if err = os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = femtoCertificate(root, 5678); err == nil {
		t.Fatal("повреждённый ключ заменён")
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "broken" {
		t.Fatal("изменён повреждённый ключ")
	}
}

func femtoCA(t *testing.T, info *httpapi.FemtoDiscovery) *x509.Certificate {
	t.Helper()
	raw, err := base64.StdEncoding.Strict().DecodeString(info.CA)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if !cert.IsCA || info.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatal("неверный отпечаток Femto")
	}
	return cert
}

func TestFemtoPairAndDownload(t *testing.T) {
	addresses := mobileAddresses()
	if len(addresses) == 0 {
		t.Skip("нужен локальный IPv4 интерфейс")
	}
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	directory := t.TempDir()
	name := filepath.Join(directory, "Femto.txt")
	const sample = "Глава первая\nТест загрузки из домашней библиотеки"
	if err := os.WriteFile(name, []byte(sample), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = app.SaveSource(source.Definition{ID: "shelf", Kind: "files", Path: directory, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	entry := source.Entry{SourceID: "shelf", Key: "file:" + name, Format: "txt", Availability: "present", Location: source.Locator{Path: name}, Metadata: book.Metadata{Title: "Femto"}}
	if err = app.Catalog.UpsertBatch(t.Context(), []source.Entry{entry}, 1); err != nil {
		t.Fatal(err)
	}
	download := "/api/v1/books/" + catalog.ID(entry.SourceID, entry.Key) + "/download"
	server := New(t.Context(), app, "", nil)
	defer server.Close()
	status, err := server.StartWithLANReader(addresses[0], 0, true)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	call := func(method, url, token, body string, want int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-LibreShelf-Client", "femto")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		got, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != want {
			t.Fatalf("%s %s: HTTP %d вместо %d, %v", method, url, res.StatusCode, want, err)
		}
		return got
	}
	var discover httpapi.FemtoDiscovery
	if err = json.Unmarshal(call("GET", status.URL+"/api/v1/femto", "", "", 200), &discover); err != nil {
		t.Fatal(err)
	}
	port := netip.MustParseAddrPort(strings.TrimPrefix(status.SecureURL, "https://")).Port()
	if discover.Port != port || discover.SHA256 != status.FemtoSHA256 || discover.SHA256 == status.CertificateSHA256 {
		t.Fatal("не совпадают данные сервера Femto")
	}
	roots := x509.NewCertPool()
	roots.AddCert(femtoCA(t, &discover))
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: httpapi.FemtoServerName}}
	client.CloseIdleConnections()
	client.Transport = transport
	const connect = "/api/v1/auth/device-connect"
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	payload := `{"token":"` + token + `"}`
	call("GET", status.URL+download, "", "", 403)
	call("POST", status.URL+connect, "", "{}", 403)
	call("GET", status.SecureURL+download, "", "", 401)
	var session catalog.ProfileSession
	if err = json.Unmarshal(call("POST", status.SecureURL+connect, "", payload, 200), &session); err != nil {
		t.Fatal(err)
	}
	if session.Token != token || !session.Profile.Device || session.Profile.ID == "" {
		t.Fatal("ожидается личный профиль устройства")
	}
	call("GET", status.SecureURL+"/api/v1/auth/devices", token, "", 403)
	if string(call("GET", status.SecureURL+download, token, "", 200)) != sample {
		t.Fatal("изменилось содержимое книги")
	}
	if err = app.Catalog.RevokeDeviceProfile(t.Context(), session.Profile.ID); err != nil {
		t.Fatal(err)
	}
	call("GET", status.SecureURL+download, token, "", 401)
	call("POST", status.SecureURL+connect, "", payload, 403)
}
