package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestHandler проверяет доставку автономного интерфейса и границы публичных ресурсов.
func TestHandler(t *testing.T) {
	handler := Handler()
	for _, test := range []struct {
		method string
		path   string
		status int
		body   string
	}{
		{http.MethodGet, "/", http.StatusOK, "Foliowake"},
		{http.MethodGet, "/app.js", http.StatusOK, "bootstrap"},
		{http.MethodHead, "/app.css", http.StatusOK, ""},
		{http.MethodGet, "/missing.js", http.StatusNotFound, ""},
		{http.MethodGet, "/api/v1/books", http.StatusNotFound, ""},
		{http.MethodPost, "/", http.StatusMethodNotAllowed, ""},
	} {
		t.Run(test.method+test.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(test.method, test.path, nil))
			if response.Code != test.status {
				t.Fatalf("status: got %d, want %d", response.Code, test.status)
			}
			if !strings.Contains(response.Body.String(), test.body) {
				t.Fatalf("expected content %q", test.body)
			}
			if test.status == http.StatusOK {
				if !strings.Contains(response.Header().Get("Content-Security-Policy"), "script-src 'self'") {
					t.Fatal("missing script execution restriction")
				}
				if response.Header().Get("X-Content-Type-Options") != "nosniff" {
					t.Fatal("missing MIME type restriction")
				}
			}
		})
	}
}
