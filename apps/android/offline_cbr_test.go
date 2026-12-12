package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCBRImportAndPageRenderingWithoutServer(t *testing.T) {
	var comic bytes.Buffer
	z := zip.NewWriter(&comic)
	var cover []byte
	for i, name := range []string{"2.png", "1.png"} {
		var raster bytes.Buffer
		if err := png.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 12+i, 16))); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			cover = raster.Bytes()
		}
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(raster.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	name := "Комикс.cbr"
	path := filepath.Join(t.TempDir(), ".pending-shared-123")
	if err := os.WriteFile(path, comic.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	data := t.TempDir()
	s := openCoverTestLibrary(t, data)
	id, err := s.importLocal(t.Context(), path, name)
	if err != nil {
		t.Fatal(err)
	}
	s.close()
	s = openCoverTestLibrary(t, data)
	if saved, ok := s.local.get(id); !ok || saved.Record.Metadata.Title != "Комикс" {
		t.Fatalf("не сохранено исходное название комикса: %+v", saved.Record.Metadata)
	}
	assertOfflineCover(t, s, id, cover)
	request := func(method, path string) *httptest.ResponseRecorder {
		resp := httptest.NewRecorder()
		s.ServeHTTP(resp, httptest.NewRequest(method, s.androidOrigin()+"/api/v1"+path, nil))
		return resp
	}
	response := request(http.MethodPost, "/books/"+id+"/open")
	var session struct {
		ID     string `json:"id"`
		Format string `json:"format"`
		Pages  int    `json:"pages"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &session) != nil || session.Format != "cbr" || session.Pages != 2 {
		t.Fatalf("не удалось открыть CBR без сервера: HTTP %d, %s", response.Code, response.Body.String())
	}
	response = request(http.MethodGet, "/reader/"+session.ID+"/pages/2")
	raster, err := png.DecodeConfig(response.Body)
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/png" || err != nil || raster.Width != 12 {
		t.Fatalf("недоступна вторая страница CBR: HTTP %d, %+v, %v", response.Code, raster, err)
	}
}
