package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"libreshelf/service"
)

func TestProtectedOwnerAudioRangeUsesScopedCookie(t *testing.T) {
	ctx := t.Context()
	app, err := service.New(ctx, service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	audio, err := os.ReadFile("../tests/testdata/audiobook-quicktime.m4b")
	if err != nil {
		t.Fatal(err)
	}
	book, err := app.ImportBook(ctx, "QuickTime.m4b", bytes.NewReader(audio))
	if err != nil {
		t.Fatal(err)
	}
	const token = "synthetic-owner-token-for-scoped-media"
	server := httptest.NewTLSServer(NewMobile(app, token))
	defer server.Close()
	bare := server.Client()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	browser := *bare
	browser.Jar = jar
	request := func(client *http.Client, method, path, bearer, extent string, cookie *http.Cookie, want int) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-LibreShelf-Client", "web")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if extent != "" {
			req.Header.Set("Range", extent)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != want {
			t.Fatalf("%s %s: HTTP %d, ожидалось %d: %s (%v)", method, path, response.StatusCode, want, body, err)
		}
		return response, body
	}
	open := func(client *http.Client) (string, *http.Cookie) {
		t.Helper()
		response, body := request(client, http.MethodPost, "/api/v1/books/"+book.ID+"/open", token, "", nil, http.StatusOK)
		var session service.ReadingSession
		if err := json.Unmarshal(body, &session); err != nil || session.ID == "" || session.Audio == nil {
			t.Fatalf("не открылась аудиокнига: %s (%v)", body, err)
		}
		cookies := response.Cookies()
		prefix := readerAudioPrefix + session.ID + "/audio/"
		if len(cookies) != 1 || cookies[0].Name != ownerAudioCookie || cookies[0].Path != prefix ||
			!cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode ||
			cookies[0].Domain != "" || cookies[0].MaxAge <= 0 || strings.Contains(cookies[0].Value, token) {
			t.Fatal("неверная область или свойства cookie аудиосессии")
		}
		return session.ID, cookies[0]
	}
	id, cookie := open(&browser)
	const extent = "bytes=17-63"
	audioPath := readerAudioPrefix + id + "/audio/0"
	response, raw := request(&browser, http.MethodGet, audioPath, "", extent, nil, http.StatusPartialContent)
	if response.Header.Get("Content-Type") != "audio/mp4" || !bytes.Equal(raw, audio[17:64]) {
		t.Fatalf("неверный диапазон аудиокниги: %s (%d байт)", response.Header, len(raw))
	}
	request(bare, http.MethodGet, audioPath, "", extent, nil, http.StatusUnauthorized)
	secondID, _ := open(bare)
	request(bare, http.MethodGet, readerAudioPrefix+secondID+"/audio/0", "", extent, cookie, http.StatusUnauthorized)
	request(bare, http.MethodGet, readerAudioPrefix+id+"/chapters/0", "", "", cookie, http.StatusUnauthorized)
	request(bare, http.MethodGet, "/api/v1/books", "", "", cookie, http.StatusUnauthorized)
	request(bare, http.MethodDelete, readerAudioPrefix+id, "", "", cookie, http.StatusUnauthorized)
	request(bare, http.MethodDelete, readerAudioPrefix+id, token, "", nil, http.StatusOK)
	request(&browser, http.MethodGet, audioPath, "", extent, nil, http.StatusBadRequest)
}

func TestOwnerAudioCredentialExpiresAndRequiresTLS(t *testing.T) {
	const token = "synthetic-owner-token-for-expiry"
	h := &handler{audioCookieKey: "synthetic-independent-media-key"}
	audioPath := readerAudioPrefix + "test/audio/0"
	allowed := func(origin, method string, expires time.Time) bool {
		r := httptest.NewRequest(method, origin+audioPath, nil)
		r.AddCookie(&http.Cookie{
			Name:  ownerAudioCookie,
			Value: h.ownerAudioCookieValue(token, "test", strconv.FormatInt(expires.Unix(), 10)),
		})
		return h.ownerAudioAllowed(r, token)
	}
	future := time.Now().Add(time.Hour)
	if !allowed("https://host.local", http.MethodGet, future) ||
		allowed("https://host.local", http.MethodGet, future.Add(-2*time.Hour)) ||
		allowed("http://host.local", http.MethodGet, future) ||
		allowed("https://host.local", http.MethodHead, future) {
		t.Fatal("cookie аудиосессии принято за пределами защиты, срока или метода")
	}
}
