package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"libreshelf/book"
	"libreshelf/config"
	"libreshelf/service"
	"libreshelf/source"
)

func TestSettingsValidationPreservesRawAndLocalizesOwnerAndProfile(t *testing.T) {
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	invite, err := app.Catalog.CreateInvite(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	profile, err := app.Catalog.RegisterProfile(t.Context(), invite.Invite, "SettingsReader", "settings-reader@example.test", "Synthetic profile password")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name           string
		handler        http.Handler
		origin, cookie string
	}{
		{"owner", New(app), "http://127.0.0.1", ""},
		{"profile", NewMobile(app, "synthetic-settings-owner-token"), "https://127.0.0.1", profile.Token},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := func(method string, data []byte) *httptest.ResponseRecorder {
				t.Helper()
				req := httptest.NewRequest(method, tc.origin+"/api/v1/settings", bytes.NewReader(data))
				req.RemoteAddr = "127.0.0.1:4321"
				req.Header.Set("X-LibreShelf-Client", "web")
				req.Header.Set("Content-Type", "application/json")
				if tc.cookie != "" {
					req.AddCookie(&http.Cookie{Name: profileCookie, Value: tc.cookie})
				}
				w := httptest.NewRecorder()
				tc.handler.ServeHTTP(w, req)
				return w
			}
			before := request(http.MethodGet, nil)
			var settings config.Config
			if before.Code != http.StatusOK || json.Unmarshal(before.Body.Bytes(), &settings) != nil {
				t.Fatalf("settings: HTTP %d %s", before.Code, before.Body)
			}
			fontSize := settings.Reader.FontSize
			settings.Reader.FontSize = 100
			payload, err := json.Marshal(settings)
			if err != nil {
				t.Fatal(err)
			}
			rejected := request(http.MethodPut, payload)
			var body map[string]string
			if rejected.Code != http.StatusBadRequest || json.Unmarshal(rejected.Body.Bytes(), &body) != nil {
				t.Fatalf("validation: HTTP %d %s", rejected.Code, rejected.Body)
			}
			for field, want := range map[string]string{"code": "invalid_request", "error": "размер шрифта: 12–48", "error_en": "Font size: 12–48", "error_kk": "Қаріп өлшемі: 12–48"} {
				if body[field] != want {
					t.Fatalf("%s: %q, want %q", field, body[field], want)
				}
			}
			after := request(http.MethodGet, nil)
			if after.Code != http.StatusOK || json.Unmarshal(after.Body.Bytes(), &settings) != nil || settings.Reader.FontSize != fontSize {
				t.Fatalf("invalid settings were persisted: HTTP %d", after.Code)
			}
		})
	}
}

func TestSourcePreviewLocalizesGeneratedComicAliasError(t *testing.T) {
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	input := source.Definition{Kind: "files", Path: t.TempDir(), ComicSeriesAliases: []book.ComicSeriesAlias{{Series: "Test"}}}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/v1/sources/preview", bytes.NewReader(data))
	req.RemoteAddr = "127.0.0.1:4321"
	req.Header.Set("X-LibreShelf-Client", "web")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	New(app).ServeHTTP(rec, req)
	var body map[string]string
	if rec.Code != http.StatusBadRequest || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("preview HTTP %d %s", rec.Code, rec.Body)
	}
	if body["code"] != "invalid_request" || body["error"] != book.ErrComicSeriesAliasName.Error() || body["error_en"] != "Enter the variant and series name, up to 128 characters each" || body["error_kk"] != "Нұсқа мен серия атауын көрсетіңіз, әрқайсысы 128 таңбадан аспауы тиіс" {
		t.Fatalf("invalid preview error: %+v", body)
	}
}
