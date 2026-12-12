package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDeviceInvitationPageUsesLocalNetwork(t *testing.T) {
	const landing = "http://192.168.1.12:7410/connect/device"
	const peer = "192.168.1.25:31415"
	handler := NewMobile(nil, "")
	request := func(method, url, address string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, url, nil)
		r.RemoteAddr = address
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, tc := range []struct {
		method, url, address string
		status               int
	}{
		{http.MethodGet, landing, peer, http.StatusOK},
		{http.MethodHead, landing, peer, http.StatusOK},
		{http.MethodGet, landing + ".js", peer, http.StatusOK},
		{http.MethodGet, landing + ".css", peer, http.StatusOK},
		{http.MethodPost, landing, peer, http.StatusMethodNotAllowed},
		{http.MethodGet, landing + "?invite=secret", peer, http.StatusBadRequest},
		{http.MethodGet, landing, "203.0.113.12:31415", http.StatusForbidden},
		{http.MethodGet, "http://example.com/connect/device", peer, http.StatusForbidden},
	} {
		w := request(tc.method, tc.url, tc.address)
		if w.Code != tc.status {
			t.Errorf("%s %s: HTTP %d, нужен %d", tc.method, tc.url, w.Code, tc.status)
		}
		if tc.status == http.StatusOK && (w.Header().Get("X-LibreShelf-Invitation") != "1" ||
			w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer") {
			t.Errorf("%s %s: отсутствуют обязательные заголовки", tc.method, tc.url)
		}
		if tc.method == http.MethodHead && w.Body.Len() != 0 {
			t.Errorf("%s: ответ на HEAD содержит тело", tc.url)
		}
	}
	w := request(http.MethodGet, landing, peer)
	if !strings.Contains(w.Body.String(), "Открыть Foliowake") || !strings.Contains(w.Body.String(), "/downloads/libreshelf.apk") {
		t.Fatal("На странице отсутствует один из способов подключения")
	}
}
