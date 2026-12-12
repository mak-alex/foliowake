package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLegacyHTTPPairingNeverSendsBearerAfterLANReaderIsEnabled(t *testing.T) {
	const address = "192.168.45.20:17410"
	const token = "synthetic-owner-token-for-http-test"
	var mode, bearerCalls, redirected atomic.Int32
	unexpected := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer unexpected.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != address || r.Header.Get("Cookie") != "" {
			t.Error("при обращении потерян адрес или передана cookie")
		}
		if r.URL.Path == "/api/v1/settings" {
			if r.Header.Get("Authorization") != "" {
				t.Error("анонимная проверка получила токен")
			}
			switch mode.Load() {
			case 0:
				w.WriteHeader(http.StatusUnauthorized)
			case 1:
				w.Header().Set("X-LibreShelf-Access", "lan-reader")
				_, _ = io.WriteString(w, "{}")
			case 2:
				http.Redirect(w, r, unexpected.URL, http.StatusFound)
			}
			return
		}
		if mode.Load() != 0 {
			t.Error("гостевой или неподтверждённый сервер получил запрос после проверки")
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("прежний режим не получил сохранённый токен после проверки")
		}
		bearerCalls.Add(1)
		_, _ = io.WriteString(w, `{"version":"test","ready":true,"offline_writes":true}`)
	}))
	defer server.Close()
	client := lanClient()
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, target string) (net.Conn, error) {
		if target == address {
			target = server.Listener.Addr().String()
		}
		return (&net.Dialer{}).DialContext(ctx, network, target)
	}
	pair, err := parsePairing("http://"+address, token)
	if err != nil {
		t.Fatal(err)
	}
	session := newReaderSession(t.Context(), pair, client)
	defer session.close()
	if err = session.probe(t.Context()); err != nil || !session.online.Load() || bearerCalls.Load() != 1 {
		t.Fatalf("прежний мобильный HTTP не прошёл проверку: %v", err)
	}

	mode.Store(1)
	request := httptest.NewRequest(http.MethodPatch, session.androidOrigin()+"/api/v1/books/test/state", strings.NewReader(`{"favorite":true}`))
	response := httptest.NewRecorder()
	session.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "HTTPS") || session.online.Load() {
		t.Fatalf("первый запрос после переключения не отключил прежнее подключение: %d %s", response.Code, response.Body)
	}
	if err = session.probe(t.Context()); !errors.Is(err, errLANReaderOnly) || session.online.Load() || bearerCalls.Load() != 1 {
		t.Fatalf("гостевой HTTP принят за авторизованное подключение: %v", err)
	}

	mode.Store(2)
	if err = session.probe(t.Context()); !errors.Is(err, errLegacyHTTPUnverified) || redirected.Load() != 0 || bearerCalls.Load() != 1 {
		t.Fatalf("проверка доверилась перенаправлению: %v", err)
	}
	mode.Store(0)
	if err = session.probe(t.Context()); err != nil || !session.online.Load() || bearerCalls.Load() != 2 {
		t.Fatalf("возврат к прежнему режиму потерял авторизацию: %v", err)
	}
}
