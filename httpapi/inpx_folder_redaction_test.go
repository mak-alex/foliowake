package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"libreshelf/config"
	"libreshelf/service"
	"libreshelf/source"
)

func TestGenericSourceResponsesProtectINPXFolders(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	oldPath, newPath := filepath.Join(root, "old"), filepath.Join(root, "moved")
	const folder, token = "Частные комиксы", "test-token-for-inpx-folder-access"
	if err := os.MkdirAll(filepath.Join(oldPath, folder), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldPath, folder, "book.txt"), []byte("Тестовая книга"), 0600); err != nil {
		t.Fatal(err)
	}
	app, err := service.New(ctx, service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	def, err := app.SaveSource(source.Definition{Kind: "files", ID: "books", Path: oldPath, Enabled: true, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Settings.Update(func(c *config.Config) error {
		c.Server.AllowRemote, c.Server.Token = true, token
		c.Sources[0].INPXFolders = []string{folder}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	job, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	if finished, err := app.Jobs.Wait(ctx, job.ID); err != nil || finished.State != "completed" {
		t.Fatalf("сканирование: %+v, %v", finished, err)
	}
	api := New(app)
	request := func(scheme, method, path string, body any, visible bool) {
		t.Helper()
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(ctx, method, scheme+"://192.0.2.10:7410/api/v1"+path, bytes.NewReader(payload))
		req.RemoteAddr = "192.0.2.11:51234"
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-LibreShelf-Client", "web")
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		if res.Code < 200 || res.Code >= 300 {
			t.Fatalf("%s %s %s: HTTP %d: %s", scheme, method, path, res.Code, res.Body)
		}
		if bytes.Contains(res.Body.Bytes(), []byte(`"inpx_folders"`)) != visible {
			t.Fatalf("%s %s %s: видимость списка подпапок = %t, ожидалось %t", scheme, method, path, !visible, visible)
		}
	}
	request("https", http.MethodGet, "/sources", nil, true)
	request("http", http.MethodGet, "/sources", nil, false)
	request("http", http.MethodGet, "/settings", nil, false)
	request("http", http.MethodPut, "/sources/"+def.ID, def, false)
	stale := app.Config()
	stale.Sources[0].INPXFolders = nil
	request("http", http.MethodPut, "/settings", stale, false)
	request("https", http.MethodGet, "/settings", nil, true)
	if err := os.Rename(oldPath, newPath); err != nil {
		t.Fatal(err)
	}
	request("http", http.MethodPost, "/sources/preview", source.Definition{ID: def.ID, Path: newPath}, false)
	request("http", http.MethodPost, "/sources/"+def.ID+"/rebind", map[string]string{"path": newPath}, false)
	request("https", http.MethodGet, "/sources", nil, true)
}
