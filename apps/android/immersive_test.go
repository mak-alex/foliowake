package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReaderImmersiveAcceptsOnlyAppToggle(t *testing.T) {
	for _, test := range []struct {
		client string
		body   string
		status int
	}{
		{"", "true", http.StatusForbidden},
		{"android", "false", http.StatusNoContent},
		{"android", "true", http.StatusNoContent},
		{"android", "off", http.StatusBadRequest},
		{"android", "true true", http.StatusBadRequest},
	} {
		request := httptest.NewRequest(http.MethodPost, "/android/immersive", strings.NewReader(test.body))
		request.Header.Set("X-LibreShelf-Client", test.client)
		response := httptest.NewRecorder()
		readerImmersive(response, request)
		if response.Code != test.status {
			t.Errorf("Режим чтения %q от клиента %q вернул HTTP %d вместо %d", test.body, test.client, response.Code, test.status)
		}
	}
}
