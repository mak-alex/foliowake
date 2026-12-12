package integration

import (
	"archive/zip"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/service"
	"libreshelf/source"
)

func TestCBRFileScanRendersAndRestoresPageOverHTTP(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "test.cbr")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(file)
	for i, name := range []string{"10.png", "2.png", "1.png"} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if err = png.Encode(w, image.NewRGBA(image.Rect(0, 0, 10-i, 12))); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	app := newApp(t, t.TempDir())
	scanSource(t, app, source.Definition{ID: "comic", Kind: "files", Enabled: true, Path: filename})
	api := httpapi.New(app)
	bookURL := "/api/v1/books/" + catalog.ID("comic", "file:test.cbr")
	var opened service.ReadingSession
	decodeResponse(t, apiRequest(t, api, http.MethodPost, bookURL+"/open", nil), &opened)
	if opened.Format != "cbr" || opened.Pages != 3 || !opened.Capabilities.FixedLayout || !opened.Capabilities.PageRendering || opened.Capabilities.Text {
		t.Fatalf("неверный контракт чтения CBR: %+v", opened)
	}
	for route, width := range map[string]int{bookURL + "/cover": 8, "/api/v1/reader/" + opened.ID + "/pages/2": 9} {
		response := apiRequest(t, api, http.MethodGet, route, nil)
		image, err := png.DecodeConfig(response.Body)
		if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/png" || err != nil || image.Width != width {
			t.Fatalf("нераспознанное изображение: HTTP %d, %+v, %v", response.Code, image, err)
		}
	}
	position := book.Position{ContentID: opened.ContentID, Page: 2, Chapter: 1, Fraction: 2.0 / 3}
	var record catalog.Record
	decodeResponse(t, apiRequest(t, api, http.MethodPatch, bookURL+"/state", catalog.StatePatch{Position: &position}), &record)
	var restored service.ReadingSession
	decodeResponse(t, apiRequest(t, api, http.MethodPost, bookURL+"/open", nil), &restored)
	if restored.Position.Page != 2 || restored.Position.ContentID != opened.ContentID {
		t.Fatalf("страница CBR не восстановилась: %+v", restored.Position)
	}
}
