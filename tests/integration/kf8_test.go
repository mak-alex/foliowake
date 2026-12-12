package integration

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/reader"
	"libreshelf/service"
	"libreshelf/source"
)

func TestKF8FileAndFolderReading(t *testing.T) {
	fixtures := filepath.Join("..", "..", "format", "mobi", "testdata")
	app := newApp(t, t.TempDir())
	for _, name := range []string{"synthetic.azw3", "synthetic-hybrid.mobi"} {
		t.Run(name, func(t *testing.T) {
			input, err := os.Open(filepath.Join(fixtures, name))
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()
			imported, err := app.ImportBook(t.Context(), name, input)
			if err != nil || imported.Metadata.Title != "Тихая гавань" || imported.CoverPath == "" {
				t.Fatalf("не удалось импортировать файл с обложкой: %+v, %v", imported, err)
			}
		})
	}
	folder, err := filepath.Abs(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	scanSource(t, app, source.Definition{ID: "kindle", Kind: "files", Path: folder, Enabled: true, Extensions: []string{"azw3", "mobi"}})
	api := httpapi.New(app)
	bookURL := "/api/v1/books/" + catalog.ID("kindle", "file:synthetic.azw3")
	var opened service.ReadingSession
	decodeResponse(t, apiRequest(t, api, http.MethodPost, bookURL+"/open", nil), &opened)
	if opened.Format != "azw3" || !opened.Capabilities.Text || opened.Metadata.Title != "Тихая гавань" || len(opened.TOC) != 3 {
		t.Fatalf("неверные сведения о сеансе KF8: %+v", opened)
	}
	cover := apiRequest(t, api, http.MethodGet, bookURL+"/cover", nil)
	if cover.Code != http.StatusOK || !strings.HasPrefix(cover.Header().Get("Content-Type"), "image/") || cover.Header().Get("Content-Type") == "image/svg+xml" {
		t.Fatalf("нет растровой обложки KF8: HTTP %d, %v", cover.Code, cover.Header())
	}
	var search struct {
		Items []reader.Hit `json:"items"`
		Total int          `json:"total"`
	}
	phrase := "Свет маяка виден в тумане."
	decodeResponse(t, apiRequest(t, api, http.MethodGet, "/api/v1/reader/"+opened.ID+"/search?q="+url.QueryEscape(phrase), nil), &search)
	if search.Total != 1 || len(search.Items) != 1 || search.Items[0].Chapter != 1 {
		t.Fatalf("не найдена строка текста KF8: %+v", search)
	}
	hit := search.Items[0]
	position := book.Position{ContentID: opened.ContentID, Chapter: hit.Chapter, Block: hit.Block, Offset: hit.Offset, Quote: phrase, Fraction: 0.5}
	var record catalog.Record
	decodeResponse(t, apiRequest(t, api, http.MethodPatch, bookURL+"/state", catalog.StatePatch{Position: &position}), &record)
	var bookmark catalog.Annotation
	decodeResponse(t, apiRequest(t, api, http.MethodPost, bookURL+"/annotations", catalog.Annotation{Kind: "bookmark", Title: "Свет маяка", Position: position}), &bookmark)
	if bookmark.ID == "" || bookmark.Position.Chapter != position.Chapter || bookmark.Position.Block != position.Block {
		t.Fatalf("закладка KF8 потеряла позицию: %+v", bookmark)
	}
	var reopened service.ReadingSession
	decodeResponse(t, apiRequest(t, api, http.MethodPost, bookURL+"/open", nil), &reopened)
	if reopened.Position.Chapter != position.Chapter || reopened.Position.Block != position.Block || reopened.Position.ContentID != position.ContentID {
		t.Fatalf("не восстановлена позиция KF8: %+v", reopened.Position)
	}
}
