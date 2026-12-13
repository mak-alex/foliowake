package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"libreshelf/catalog"
	"libreshelf/format/audio"
	"libreshelf/service"
	"libreshelf/source"
)

func TestOwnerPreviewsAndConfirmsAudiobookFolder(t *testing.T) {
	ctx := t.Context()
	app, err := service.New(ctx, service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	library, outside := t.TempDir(), t.TempDir()
	const relative = "Аудиокниги/Пример"
	dir := filepath.Join(library, filepath.FromSlash(relative))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../tests/testdata/audiobook-sine.mp3")
	if err != nil {
		t.Fatal(err)
	}
	order := []string{"2. Вторая.mp3", "10. Десятая.mp3"}
	writeTrack := func(folder, name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeTrack(dir, order[1], raw)
	writeTrack(dir, order[0], raw)
	writeTrack(outside, "Чужой файл.mp3", raw)
	def, err := app.SaveSource(source.Definition{Path: library, Kind: "files", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	device, err := app.Catalog.ConnectDevice(ctx, base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	const token = "owner-token-only-for-test-audio-folder"
	const endpoint = "/api/v1/imports/audiobook-folder"
	const nas = "https://192.168.31.10:17411"
	const loopback = "http://127.0.0.1:7410"
	secure := NewMobile(app, token)
	guest := NewLANReader(app, netip.MustParseAddrPort("192.168.31.10:17410"), netip.MustParsePrefix("192.168.31.0/24"), "")
	local := NewLoopback(app)
	request := func(handler http.Handler, origin, access, method, path string, body map[string]string, want int) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(ctx, method, origin+path, bytes.NewReader(raw))
		req.RemoteAddr = "192.168.31.19:50000"
		if origin == loopback {
			req.RemoteAddr = "127.0.0.1:50000"
		}
		req.Header.Set("X-LibreShelf-Client", "web")
		if access != "" {
			req.Header.Set("Authorization", "Bearer "+access)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != want {
			t.Fatalf("%s %s: HTTP %d, ожидалось %d: %s", method, origin+path, response.Code, want, response.Body)
		}
		return response
	}
	call := func(body map[string]string, want int) *httptest.ResponseRecorder {
		t.Helper()
		return request(secure, nas, token, http.MethodPost, endpoint, body, want)
	}
	payload := map[string]string{"source_id": def.ID, "path": relative}
	request(secure, nas, device.Token, http.MethodPost, endpoint, payload, http.StatusForbidden)
	request(guest, "http://192.168.31.10:17410", "", http.MethodPost, endpoint, payload, http.StatusForbidden)
	request(secure, "http://192.168.31.10:17410", token, http.MethodPost, endpoint, payload, http.StatusForbidden)
	for _, value := range []string{outside, "../" + filepath.Base(outside), relative + "/../Пример"} {
		call(map[string]string{"source_id": def.ID, "path": value}, http.StatusBadRequest)
	}
	call(map[string]string{"path": outside}, http.StatusBadRequest)
	if err := os.Symlink(outside, filepath.Join(library, "Ссылка")); err == nil {
		response := call(map[string]string{"source_id": def.ID, "path": "Ссылка"}, http.StatusBadRequest)
		if strings.Contains(response.Body.String(), "Чужой файл") {
			t.Fatal("удалённый запрос получил чужую дорожку через ссылку")
		}
	}
	for _, sample := range []struct {
		handler              http.Handler
		origin, access, flag string
	}{{secure, nas, token, "source"}, {secure, nas, device.Token, ""}, {local, loopback, "", "path"}} {
		res := request(sample.handler, sample.origin, sample.access, http.MethodGet, "/api/v1/settings", nil, http.StatusOK)
		if got := res.Header().Get(audiobookFolderFlag); got != sample.flag {
			t.Fatalf("флаг доступа: %q, ожидалось %q", got, sample.flag)
		}
	}
	request(local, loopback, "", http.MethodPost, endpoint, map[string]string{"path": dir}, http.StatusOK)
	type plan struct {
		Preview audio.FolderPlan
		Book    *service.ImportedBook
	}
	read := func(response *httptest.ResponseRecorder) plan {
		t.Helper()
		var result plan
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	preview := read(call(payload, http.StatusOK))
	var paths []string
	for _, track := range preview.Preview.Tracks {
		paths = append(paths, track.Path)
	}
	if preview.Book != nil || !reflect.DeepEqual(paths, order) || preview.Preview.Confirmation == "" {
		t.Fatalf("неверный предпросмотр: %+v", preview)
	}
	payload["confirmation"] = preview.Preview.Confirmation
	tag := make([]byte, 128)
	copy(tag, "TAGChanged")
	writeTrack(dir, order[1], append(bytes.Clone(raw), tag...))
	call(payload, http.StatusBadRequest)
	if page, err := app.Catalog.Search(ctx, catalog.Query{}); err != nil || page.Total != 0 {
		t.Fatalf("устаревший порядок создал запись: %+v %v", page, err)
	}
	writeTrack(dir, order[1], raw)
	first := read(call(payload, http.StatusOK)).Book
	repeat := read(call(payload, http.StatusOK)).Book
	if first == nil || first.Format != "audiobook" || first.Duplicate || repeat == nil || !repeat.Duplicate || repeat.ID != first.ID {
		t.Fatalf("неверный повтор импорта: %+v %+v", first, repeat)
	}
	if page, err := app.Catalog.Search(ctx, catalog.Query{}); err != nil || page.Total != 1 {
		t.Fatalf("папка превратилась не в одну запись: %+v %v", page, err)
	}
}
