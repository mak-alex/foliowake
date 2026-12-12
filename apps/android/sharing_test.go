package main

import (
	"encoding/base64"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/skip2/go-qrcode"

	"libreshelf/web"
)

type shareTestTransport func(*http.Request) (*http.Response, error)

func (f shareTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAndroidShareAppCreatesPublicQRWithoutServer(t *testing.T) {
	const expected = "https://mak-alex.github.io/foliowake/?lang=auto"
	session := sharingSession(t, pairing{}, func(*http.Request) (*http.Response, error) {
		t.Error("QR-код сайта не должен обращаться к сети")
		return shareResponse(http.StatusNotFound, ""), nil
	})
	rec := httptest.NewRecorder()
	session.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, session.androidOrigin()+"/android/share?kind=app", nil))
	link := readShareLink(t, rec)
	if link.URL != expected || link.APK != "" || link.Hint != "" {
		t.Fatalf("Неверные данные публичной ссылки: %+v", link)
	}
	png, err := qrcode.Encode(expected, qrcode.Medium, 256)
	if err != nil || link.QR != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(png) {
		t.Fatalf("QR-код не соответствует публичной ссылке: %v", err)
	}
}

func TestAndroidSharePackageUsesVerifiedPublicAddress(t *testing.T) {
	for _, test := range []struct {
		name, pairedAddress, expectedURL string
		companionMatches                 bool
	}{
		{"paired HTTP", "http://192.168.20.46:19560", "http://192.168.20.46:19560/downloads/libreshelf.apk", false},
		{"matching companion", "https://192.168.20.46:7411", "http://192.168.20.46:7410/downloads/libreshelf.apk", true},
		{"different companion installer", "https://192.168.20.46:7411", "https://192.168.20.46:7411/downloads/libreshelf.apk", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			pair, err := parsePairing(test.pairedAddress, "privateAccessTokenNotForSharing")
			if err != nil {
				t.Fatal(err)
			}
			build := web.AndroidPackage{Version: "0.2.1", Code: 21, Size: 76, SHA256: strings.Repeat("a", 64)}
			session := sharingSession(t, pair, func(r *http.Request) (response *http.Response, err error) {
				if r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" {
					t.Errorf("Реквизиты передаются при проверке общедоступного APK: %s", r.URL.Path)
				}
				switch r.Method + " " + r.URL.Path {
				case "GET " + web.AndroidUpdatePath:
					manifest := build
					if r.URL.Port() == "7410" && !test.companionMatches {
						manifest.SHA256 = strings.Repeat("b", 64)
					}
					body, _ := json.Marshal(manifest)
					return shareResponse(http.StatusOK, string(body)), nil
				case "HEAD " + web.AndroidPackagePath:
					response := shareResponse(http.StatusOK, "")
					response.ContentLength = build.Size
					response.Header.Set("Content-Type", androidAPKType)
					return response, nil
				default:
					return shareResponse(http.StatusNotFound, ""), nil
				}
			})
			rec := httptest.NewRecorder()
			session.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, session.androidOrigin()+"/android/share?kind=apk", nil))
			link := readShareLink(t, rec)
			if link.URL != test.expectedURL || link.Hint == "" {
				t.Fatalf("Неверная ссылка на APK: %s", link.URL)
			}
		})
	}
}

func TestAndroidShareBookUsesAuthorizedSyncedRecord(t *testing.T) {
	const localID = "0123456789abcdef0123456789abcdef"
	const remoteID = "abcdef0123456789abcdef0123456789"
	const deviceOnlyID = "9876543210abcdef9876543210abcdef"
	const missingID = "44444444444444444444444444444444"
	pair, err := parsePairing("https://192.168.20.46:7411", "privateAccessTokenNotForSharing")
	if err != nil {
		t.Fatal(err)
	}
	session := sharingSession(t, pair, func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodHead || r.Header.Get("Authorization") != "Bearer "+pair.token {
			t.Errorf("Запрос должен проверять доступ к книге в домашней коллекции: %s %s", r.Method, r.URL.Path)
		}
		if r.URL.Path == "/api/v1/books/"+remoteID {
			return shareResponse(http.StatusOK, ""), nil
		}
		return shareResponse(http.StatusNotFound, ""), nil
	})
	session.local.mu.Lock()
	session.local.books[localID] = localBook{Record: localRecord{ID: localID, DeviceBook: true}, RemoteID: remoteID}
	session.local.books[deviceOnlyID] = localBook{Record: localRecord{ID: deviceOnlyID, DeviceBook: true}}
	session.local.mu.Unlock()
	request := func(id string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		session.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, session.androidOrigin()+"/android/share?kind=book&id="+id, nil))
		return rec
	}
	link := readShareLink(t, request(localID))
	if link.URL != pair.origin.String()+"/?book="+remoteID {
		t.Fatalf("Ссылка содержит локальный идентификатор или реквизиты: %s", link.URL)
	}
	for id, expected := range map[string]int{deviceOnlyID: http.StatusConflict, missingID: http.StatusNotFound} {
		if rec := request(id); rec.Code != expected {
			t.Fatalf("Неверный ответ для %s: %d %s", id, rec.Code, rec.Body.String())
		}
	}
}

func TestAndroidShareRejectsOfflineAndUntrustedRequests(t *testing.T) {
	session := sharingSession(t, pairing{}, func(*http.Request) (*http.Response, error) {
		t.Error("Офлайн-отправка не должна обращаться к сети")
		return shareResponse(http.StatusNotFound, ""), nil
	})
	for _, test := range []struct {
		method, path, body, origin string
		status                     int
	}{
		{http.MethodGet, "/android/share?kind=apk", "", "", http.StatusServiceUnavailable},
		{http.MethodGet, "/android/share?kind=apk&token=secret", "", "", http.StatusBadRequest},
		{http.MethodGet, "/android/share?kind=app&id=0123456789abcdef0123456789abcdef", "", "", http.StatusBadRequest},
		{http.MethodGet, "/android/share?kind=app", "", "https://outside.invalid", http.StatusForbidden},
		{http.MethodPost, "/android/share", `{"kind":"apk"}`, "", http.StatusForbidden},
		{http.MethodGet, "/android/share?kind=apk", "", "https://outside.invalid", http.StatusForbidden},
	} {
		rec := httptest.NewRecorder()
		request := httptest.NewRequest(test.method, session.androidOrigin()+test.path, strings.NewReader(test.body))
		if test.origin != "" {
			request.Header.Set("Origin", test.origin)
		}
		session.ServeHTTP(rec, request)
		if rec.Code != test.status {
			t.Errorf("%s %s: %d %s", test.method, test.path, rec.Code, rec.Body.String())
		}
	}
}

func TestAndroidDeviceInvitationUsesPinnedOwnerAndContainsNoOwnerCredentials(t *testing.T) {
	const owner = "privateAccessTokenNotForSharing"
	const home = "https://192.168.20.46:7411"
	code := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	pin := strings.Repeat("c", 64)
	for _, test := range []struct {
		address, account string
		allowed, landing bool
	}{
		{home + "/#pin=" + pin, "", true, true},
		{home + "/#pin=" + pin, "", true, false},
		{home + "/#pin=" + pin, "device-profile", false, false},
		{home, "", false, false},
	} {
		pair, err := parsePairing(test.address, owner)
		if err != nil {
			t.Fatal(err)
		}
		pair.accountID = test.account
		client := &http.Client{Transport: shareTestTransport(func(r *http.Request) (*http.Response, error) {
			if !test.allowed {
				t.Error("Незащищённый профиль не должен обращаться к серверу за приглашением")
			}
			if r.URL.Path == web.AndroidDeviceInvitationPath {
				if r.Method != http.MethodHead || r.URL.Scheme != "http" || r.URL.Port() != "7410" ||
					r.URL.RawQuery != "" || r.URL.Fragment != "" || r.Header.Get("Authorization") != "" {
					t.Error("Проверка страницы должна обращаться к общедоступному адресу без данных приглашения")
				}
				result := shareResponse(http.StatusOK, "")
				if test.landing {
					result.Header.Set("X-LibreShelf-Invitation", "1")
				}
				return result, nil
			}
			if r.URL.Path == web.AndroidUpdatePath {
				if r.Header.Get("Authorization") != "" {
					t.Error("При проверке APK не передаются учётные данные")
				}
				return shareResponse(http.StatusNotFound, ""), nil
			}
			if r.Method != http.MethodPost || r.URL.Path != "/api/v1/auth/device-invites" || r.Header.Get("Authorization") != "Bearer "+owner {
				t.Errorf("Неверная форма запроса приглашения: %s %s", r.Method, r.URL.Path)
			}
			return shareResponse(http.StatusOK, `{"invite":"`+code+`"}`), nil
		})}
		s := &readerSession{pair: pair, client: client, ctx: t.Context(), host: "reader-invitation-test", mux: http.NewServeMux()}
		s.mux.HandleFunc("POST /android/share", s.share)
		s.online.Store(true)
		for _, body := range []string{`{"kind":"device"}`, `{"kind":"device","invitation":"libreshelf://device?invite=bad&server=https://different.invalid"}`} {
			rec := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, s.androidOrigin()+"/android/share", strings.NewReader(body))
			request.Header.Set("X-LibreShelf-Client", "android")
			s.ServeHTTP(rec, request)
			switch {
			case !test.allowed:
				if rec.Code != http.StatusForbidden {
					t.Fatalf("Незащищённый профиль получил ответ %d", rec.Code)
				}
			case strings.Contains(body, "invitation"):
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("Подменённое приглашение получило ответ %d", rec.Code)
				}
			default:
				link := readShareLink(t, rec)
				want := web.AndroidDeviceLink(home, pin, code)
				if test.landing {
					want = web.AndroidDeviceInviteURL("http://192.168.20.46:7410", home, pin, code)
				}
				if link.URL != want || strings.Contains(rec.Body.String(), owner) {
					t.Fatal("Приглашение содержит неверный адрес или раскрывает учётные данные владельца")
				}
			}
		}
	}
}

func sharingSession(t *testing.T, pair pairing, upstream shareTestTransport) *readerSession {
	t.Helper()
	session, err := newOfflineSession(t.Context(), pair, &http.Client{Transport: shareTestTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/v1/health":
			return shareResponse(http.StatusOK, `{"ready":true,"version":"0.2.1"}`), nil
		case "/api/v1/reading/continue":
			return shareResponse(http.StatusOK, `{"items":[]}`), nil
		default:
			return upstream(r)
		}
	})}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.close)
	session.online.Store(pair.origin != nil)
	return session
}

func shareResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func readShareLink(t *testing.T, rec *httptest.ResponseRecorder) shareLink {
	t.Helper()
	var link shareLink
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &link) != nil || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Неверный ответ на запрос ссылки: %d %s", rec.Code, rec.Body.String())
	}
	raw, found := strings.CutPrefix(link.QR, "data:image/png;base64,")
	image, err := png.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(raw)))
	if !found || err != nil || image.Bounds().Dx() != 256 {
		t.Fatalf("QR-код не содержит PNG: %v", err)
	}
	return link
}
