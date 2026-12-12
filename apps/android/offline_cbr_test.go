package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"libreshelf/book"
)

func TestComicImportAndReadingWithoutServer(t *testing.T) {
	for _, fixture := range []struct {
		format string
		title  string
	}{{"cbr", "Комикс"}, {"cbz", "Тихий океан"}} {
		t.Run(fixture.format, func(t *testing.T) {
			assertOfflineComic(t, fixture.format, fixture.title)
		})
	}
}

func assertOfflineComic(t *testing.T, format, title string) {
	t.Helper()
	var comic bytes.Buffer
	z := zip.NewWriter(&comic)
	var cover []byte
	for i, name := range []string{"2.png", "1.png"} {
		var raster bytes.Buffer
		if err := png.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 12+i, 16))); err != nil {
			t.Fatal(err)
		}
		if i == 1 && format == "cbr" || i == 0 && format == "cbz" {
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
	if format == "cbz" {
		w, err := z.Create("ComicInfo.xml")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(w, `<ComicInfo><Title>%s</Title><Series>Морская серия</Series><Number>3</Number><Pages><Page Image="1" Type="FrontCover"/></Pages></ComicInfo>`, title); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	name := "Комикс." + format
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
	if saved, ok := s.local.get(id); !ok || saved.Record.Metadata.Title != title {
		t.Fatalf("не сохранено исходное название комикса: %+v", saved.Record.Metadata)
	}
	assertOfflineCover(t, s, id, cover)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		resp := httptest.NewRecorder()
		s.ServeHTTP(resp, httptest.NewRequest(method, s.androidOrigin()+"/api/v1"+path, bytes.NewBufferString(body)))
		return resp
	}
	pathToBook := "/books/" + id
	response := request(http.MethodPost, pathToBook+"/open", "")
	var session struct {
		ID        string        `json:"id"`
		Format    string        `json:"format"`
		Pages     int           `json:"pages"`
		ContentID string        `json:"content_id"`
		Position  book.Position `json:"position"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &session) != nil || session.Format != format || session.Pages != 2 {
		t.Fatalf("не удалось открыть комикс без сервера: HTTP %d, %s", response.Code, response.Body.String())
	}
	response = request(http.MethodGet, "/reader/"+session.ID+"/pages/2", "")
	raster, err := png.DecodeConfig(response.Body)
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/png" || err != nil || raster.Width != 12 {
		t.Fatalf("недоступна вторая страница комикса: HTTP %d, %+v, %v", response.Code, raster, err)
	}
	response = request(http.MethodPatch, pathToBook+"/state", fmt.Sprintf(`{"position":{"content_id":%q,"page":2,"chapter":1,"fraction":1}}`, session.ContentID))
	if response.Code != http.StatusOK {
		t.Fatalf("не сохранена позиция комикса: HTTP %d, %s", response.Code, response.Body.String())
	}
	s.close()
	s = openCoverTestLibrary(t, data)
	response = request(http.MethodPost, pathToBook+"/open", "")
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &session) != nil || session.Position.Page != 2 {
		t.Fatalf("не восстановлена позиция комикса: HTTP %d, %s", response.Code, response.Body.String())
	}
}
