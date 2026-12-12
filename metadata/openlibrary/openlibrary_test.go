package openlibrary_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"libreshelf/book"
	"libreshelf/metadata"
	"libreshelf/metadata/openlibrary"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Конкретное издание проверяется по ISBN; общий поиск не получает автоматического доверия.
func TestEditionCandidateAndCover(t *testing.T) {
	var cover bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 6))
	img.Set(0, 0, color.RGBA{R: 220, A: 255})
	_ = png.Encode(&cover, img)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/isbn/9780140328721.json":
			_ = json.NewEncoder(w).Encode(map[string]any{"key": "/books/OL123M", "title": "Test Book", "isbn_13": []string{"9780140328721"}, "covers": []int{42}, "works": []map[string]string{{"key": "/works/OL5W"}}, "languages": []map[string]string{{"key": "/languages/eng"}}})
		case "/works/OL5W.json":
			_, _ = w.Write([]byte(`{"description":{"value":"A verified description from the provider."}}`))
		case "/b/id/42-L.jpg":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(cover.Bytes())
		case "/search.json":
			_, _ = w.Write([]byte(`{"docs":[{"key":"/works/OL5W","title":"Test Book","author_name":["Example Author"],"cover_i":42}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	provider := openlibrary.New(openlibrary.Options{BaseURL: server.URL, CoverURL: server.URL, Client: server.Client(), Interval: time.Millisecond})
	candidates, err := provider.Search(context.Background(), book.Metadata{Title: "Test Book", Authors: []string{"Example Author"}, ISBN: "978-0-14032872-1", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 || !candidates[0].ExactISBN || candidates[0].Confidence < .95 || candidates[0].Metadata.Description == "" {
		t.Fatalf("неверное сопоставление: %+v", candidates)
	}
	data, mime, err := provider.Cover(context.Background(), candidates[0])
	if err != nil || mime != "image/png" || len(data) == 0 {
		t.Fatalf("обложка: %s %v", mime, err)
	}
	found, err := provider.Search(context.Background(), book.Metadata{Title: "Test Book", Authors: []string{"Example Author"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].ExactISBN || found[0].Confidence >= .95 {
		t.Fatalf("неподтверждённое издание получило автоматическое доверие: %+v", found)
	}
	hostile := metadata.Candidate{Provider: "openlibrary", CoverURL: "file:///etc/passwd"}
	if _, _, err = provider.Cover(context.Background(), hostile); err == nil {
		t.Fatal("произвольный источник обложки принят")
	}
}

// Ответ ограничивается до декодирования JSON и изображений, отмена сохраняется во время ограничения частоты.
func TestLimitsAndCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(strings.Repeat("x", 2048))) }))
	defer server.Close()
	provider := openlibrary.New(openlibrary.Options{BaseURL: server.URL, MaxBytes: 128, Interval: time.Millisecond})
	if _, err := provider.Search(context.Background(), book.Metadata{Title: "Query"}); err == nil {
		t.Fatal("предел ответа не применён")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := provider.Search(ctx, book.Metadata{Title: "Query"}); err == nil {
		t.Fatal("отмена не применена")
	}
}
