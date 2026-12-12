package httpapi

import (
	"encoding/json"
	"libreshelf/web"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAndroidAPKHasExactPathAndLocalNetworkBoundary(t *testing.T) {
	apk := filepath.Join(t.TempDir(), "build.apk")
	if err := os.WriteFile(apk, []byte("PKtest"), 0600); err != nil {
		t.Fatal(err)
	}
	h := WithAndroidAPK(NewMobile(nil, "0123456789012345678901234567890123456789"), apk)
	for _, tc := range []struct {
		method, path, address, body string
		status                      int
	}{
		{"GET", "/downloads/libreshelf.apk", "192.168.1.12:31415", "PKtest", http.StatusOK},
		{"HEAD", "/downloads/libreshelf.apk", "192.168.1.12:31415", "", http.StatusOK},
		{"POST", "/downloads/libreshelf.apk", "192.168.1.12:31415", "", http.StatusMethodNotAllowed},
		{"GET", "/downloads/libreshelf.apk", "203.0.113.12:31415", "", http.StatusForbidden},
		{"GET", "/", "203.0.113.12:31415", "", http.StatusForbidden},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.RemoteAddr = tc.address
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status || tc.status == http.StatusOK && (w.Body.String() != tc.body || w.Header().Get("Content-Type") != "application/vnd.android.package-archive") {
			t.Fatalf("%s %s: HTTP %d", tc.method, tc.path, w.Code)
		}
	}
}

func TestAndroidUpdateDoesNotAdvertiseUnmatchedArtifact(t *testing.T) {
	apk := filepath.Join(t.TempDir(), "build.apk")
	if err := os.WriteFile(apk, []byte("PKtest"), 0600); err != nil {
		t.Fatal(err)
	}
	h := WithAndroidAPK(http.NotFoundHandler(), apk)
	get := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/downloads/libreshelf.json", nil)
		r.RemoteAddr = "192.168.1.12:31415"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if status := get().Code; status != http.StatusNotFound {
		t.Fatalf("неопубликованный выпуск: %d", status)
	}
	manifest := []byte(`{"version":"0.1.2","version_code":102,"size":6,"sha256":"0000000000000000000000000000000000000000000000000000000000000000"}`)
	if err := os.WriteFile(apk+".json", manifest, 0600); err != nil {
		t.Fatal(err)
	}
	if w := get(); w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("выпуск: %d %s", w.Code, w.Body.String())
	}
	var build web.AndroidPackage
	if err := json.Unmarshal(manifest, &build); err != nil {
		t.Fatal(err)
	}
	writeBuild := func() {
		data, err := json.Marshal(build)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(apk+".json", data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	build.Changes = []string{"Озвучка работает прямо в читалке."}
	writeBuild()
	var served web.AndroidPackage
	if w := get(); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &served) != nil || !slices.Equal(served.Changes, build.Changes) {
		t.Fatalf("список изменений: %d %s", w.Code, w.Body.String())
	}
	changes := build.Changes
	build.Changes = []string{strings.Repeat("я", 200)}
	writeBuild()
	if status := get().Code; status != http.StatusNotFound {
		t.Fatalf("слишком длинный пункт списка изменений: %d", status)
	}
	build.Changes = changes
	writeBuild()
	if err := os.WriteFile(apk, []byte("PKother"), 0600); err != nil {
		t.Fatal(err)
	}
	if status := get().Code; status != http.StatusNotFound {
		t.Fatalf("переход между выпусками: %d", status)
	}
}
