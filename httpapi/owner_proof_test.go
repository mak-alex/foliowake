package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"libreshelf/web"
)

func TestMobileOwnerProofIsAnAnonymousLocalTLSRoute(t *testing.T) {
	secret := sha256.Sum256([]byte("Тестовый ключ владельца"))
	nonce := sha256.Sum256([]byte("Одноразовый запрос"))
	pin := sha256.Sum256([]byte("Ключ сертификата"))
	proof := web.MobileOwnerProof(secret, nonce, pin)
	encodedNonce := base64.RawURLEncoding.EncodeToString(nonce[:])
	handler := WithMobileOwnerProof(http.NotFoundHandler(), base64.RawURLEncoding.EncodeToString(secret[:]), hex.EncodeToString(pin[:]))
	for _, test := range []struct {
		name, scheme, host, peer, method, query, header string
		want                                            int
	}{
		{"локальный HTTPS", "https", "127.0.0.1:7411", "127.0.0.1:42000", "GET", "nonce=" + encodedNonce, "", http.StatusOK},
		{"локальная сеть", "https", "192.168.1.3:7411", "192.168.1.7:42000", "GET", "nonce=" + encodedNonce, "", http.StatusOK},
		{"обычный HTTP", "http", "192.168.1.3:7410", "192.168.1.7:42000", "GET", "nonce=" + encodedNonce, "", http.StatusNotFound},
		{"внешний клиент", "https", "192.168.1.3:7411", "8.8.8.8:42000", "GET", "nonce=" + encodedNonce, "", http.StatusNotFound},
		{"внешний адрес", "https", "example.org:7411", "192.168.1.7:42000", "GET", "nonce=" + encodedNonce, "", http.StatusNotFound},
		{"другой источник", "https", "192.168.1.3:7411", "192.168.1.7:42000", "GET", "nonce=" + encodedNonce, "Origin", http.StatusNotFound},
		{"с токеном", "https", "192.168.1.3:7411", "192.168.1.7:42000", "GET", "nonce=" + encodedNonce, "Authorization", http.StatusBadRequest},
		{"два значения", "https", "192.168.1.3:7411", "192.168.1.7:42000", "GET", "nonce=" + encodedNonce + "&nonce=" + encodedNonce, "", http.StatusBadRequest},
		{"другой метод", "https", "192.168.1.3:7411", "192.168.1.7:42000", "POST", "nonce=" + encodedNonce, "", http.StatusMethodNotAllowed},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, test.scheme+"://"+test.host+web.MobileOwnerProofPath+"?"+test.query, nil)
			request.RemoteAddr = test.peer
			if test.header != "" {
				request.Header.Set(test.header, "непредусмотренное значение")
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("HTTP %d, ожидался %d", response.Code, test.want)
			}
			if test.want == http.StatusOK && (response.Body.String() != base64.RawURLEncoding.EncodeToString(proof[:]) ||
				response.Header().Get("Cache-Control") != "no-store") {
				t.Fatal("Ответ не соответствует запросу и ключу сертификата или допускает кэширование")
			}
		})
	}
}
