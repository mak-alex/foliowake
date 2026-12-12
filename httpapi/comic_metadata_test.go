package httpapi

import (
	"encoding/json"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/service"
	"libreshelf/source"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestComicMetadataPatchSeparatesVolumeAndIssue(t *testing.T) {
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	for _, formatID := range []string{"cbr", "cbz", "epub"} {
		entry := source.Entry{SourceID: "test", Key: formatID, Format: formatID, Metadata: book.Metadata{
			Title: "Начало", Series: "Серия", SeriesIndex: 6,
		}}
		if err := app.Catalog.UpsertBatch(t.Context(), []source.Entry{entry}, 0); err != nil {
			t.Fatal(err)
		}
	}
	handler := NewLoopback(app)
	patch := func(formatID, body string, status int) book.Metadata {
		t.Helper()
		path := "/api/v1/books/" + catalog.ID("test", formatID) + "/metadata"
		req := httptest.NewRequest(http.MethodPatch, "http://127.0.0.1:7410"+path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:50010"
		req.Header.Set("X-LibreShelf-Client", "test")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("HTTP %d, ожидалось %d: %s", res.Code, status, res.Body.String())
		}
		var record catalog.Record
		if status == http.StatusOK {
			if err := json.Unmarshal(res.Body.Bytes(), &record); err != nil {
				t.Fatal(err)
			}
		}
		return record.Metadata
	}
	for _, formatID := range []string{"cbr", "cbz"} {
		m := patch(formatID, `{"series_volume":"000","series_number":"009"}`, http.StatusOK)
		if m.SeriesVolume != "0" || m.SeriesNumber != "009" || m.SeriesIndex != 9 || m.Series != "Серия" {
			t.Fatalf("метаданные комикса: %+v", m)
		}
		patch(formatID, `{"series_volume":"-1","title":"Лишняя правка"}`, http.StatusBadRequest)
		m = patch(formatID, `{"series_number":"0A"}`, http.StatusOK)
		if m.Title != "Начало" || m.SeriesVolume != "0" || m.SeriesNumber != "0A" || m.SeriesIndex != 0 {
			t.Fatalf("специальный выпуск: %+v", m)
		}
		m = patch(formatID, `{"series_volume":""}`, http.StatusOK)
		if m.SeriesVolume != "" || m.SeriesNumber != "0A" {
			t.Fatalf("очистка тома: %+v", m)
		}
	}
	patch("epub", `{"series_volume":"1"}`, http.StatusBadRequest)
	if m := patch("epub", `{"series_index":2.5}`, http.StatusOK); m.SeriesIndex != 2.5 || m.SeriesVolume != "" {
		t.Fatalf("порядок обычных книг: %+v", m)
	}
}
