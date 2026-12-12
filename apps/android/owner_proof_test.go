package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"libreshelf/web"
)

func TestHTTPOwnerSharingProvesAdjacentTLSBeforeCredentials(t *testing.T) {
	const host = "192.168.20.46"
	const adjacent = host + ":7411"
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		IPAddresses: []net.IP{net.ParseIP(host)}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, publicKey, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	pin := hex.EncodeToString(digest[:])
	secret := sha256.Sum256([]byte("Тестовый ключ владельца"))
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	var mode atomic.Int32
	var privileged atomic.Int32
	fallback := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/device-invites" && r.Header.Get("Authorization") == "Bearer "+token {
			privileged.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		t.Error("Ответ подтверждения инициировал непредусмотренный запрос")
		http.NotFound(w, r)
	})
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != web.MobileOwnerProofPath {
			fallback.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.TLS == nil {
			t.Error("Запрос подтверждения передал данные доступа или выполнялся без TLS")
		}
		nonce, valid := web.DecodeMobileOwnerProofValue(r.URL.Query().Get("nonce"))
		if !valid {
			t.Error("Запрос не содержит случайного значения ожидаемой длины")
		}
		spki := digest
		switch mode.Load() {
		case 1:
			spki = [sha256.Size]byte{}
		case 2:
			http.Redirect(w, r, "/redirected", http.StatusTemporaryRedirect)
			return
		case 3:
			_, _ = io.WriteString(w, strings.Repeat("a", web.MobileOwnerProofEncodedSize+1))
			return
		}
		proof := web.MobileOwnerProof(secret, nonce, spki)
		_, _ = io.WriteString(w, base64.RawURLEncoding.EncodeToString(proof[:]))
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: privateKey}}}
	server.StartTLS()
	defer server.Close()
	client := lanClient()
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != adjacent {
			t.Errorf("Непредусмотренный адрес подтверждения: %s", address)
		}
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	pair, err := parsePairing("http://"+host+":7410", token)
	if err != nil {
		t.Fatal(err)
	}
	session := newReaderSession(t.Context(), pair, client)
	defer session.close()
	for i, label := range []string{"другой ключ", "перенаправление", "ответ недопустимой длины"} {
		t.Run(label, func(t *testing.T) {
			mode.Store(int32(i + 1))
			if verified, secure, err := session.secureShareOwner(t.Context()); err == nil || secure != nil || verified.origin != nil {
				t.Fatal("Неподтверждённый сервер получил доступ владельца")
			}
		})
	}
	mode.Store(0)
	verified, secure, err := session.secureShareOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer secure.CloseIdleConnections()
	if secure == client || verified.origin.String() != "https://"+adjacent || verified.pin != pin || session.pair.origin.Scheme != "http" || privileged.Load() != 0 {
		t.Fatal("Ключ или адрес не подтверждён, либо исходное подключение было изменено")
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, verified.origin.String()+"/api/v1/auth/device-invites", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+verified.token)
	response, err := secure.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent || privileged.Load() != 1 {
		t.Fatal("Доступ владельца не прошёл через подтверждённый TLS")
	}
}
