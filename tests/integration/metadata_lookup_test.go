package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/metadata"
	"libreshelf/metadata/openlibrary"
	"libreshelf/registry"
)

type lookupFixture struct {
	id    string
	items []metadata.Candidate
	cover []byte
	err   error
}

func (fixture lookupFixture) ID() string { return fixture.id }

func (fixture lookupFixture) Search(context.Context, book.Metadata) ([]metadata.Candidate, error) {
	return fixture.items, fixture.err
}

func (fixture lookupFixture) Cover(context.Context, metadata.Candidate) ([]byte, string, error) {
	return fixture.cover, "image/png", nil
}

func TestMetadataSearchOverridesStayIndependentOfCatalog(t *testing.T) {
	app, id := newMetadataTestApp(t)
	ctx := t.Context()
	saved := book.Metadata{Title: "Исходная книга", Authors: []string{"Исходный автор"}, ISBN: "9780140328721", Language: "ru"}
	if err := app.Catalog.SetMetadata(ctx, id, saved, false); err != nil {
		t.Fatal(err)
	}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search.json":
			q := r.URL.Query()
			if q.Get("title") == "" || q.Has("author") {
				t.Errorf("пустой параметр автора должен удалить исходного автора: %v", q)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"docs": []any{map[string]any{"key": "/works/OL1W", "title": q.Get("title")}}})
		case "/works/OL1W.json":
			_, _ = w.Write([]byte(`{"description":"Проверочное описание."}`))
		default:
			t.Errorf("поиск по очищенному ISBN обратился к %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	app.Metadata = registry.New[metadata.Provider]()
	if err := app.Metadata.Register(openlibrary.New(openlibrary.Options{BaseURL: provider.URL, Interval: time.Millisecond})); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(app)
	path := "/api/v1/books/" + id + "/metadata"
	query := func(title string) []metadata.Candidate {
		t.Helper()
		values := url.Values{"title": {title}, "author": {""}, "isbn": {""}}
		var response struct{ Items []metadata.Candidate }
		decodeResponse(t, apiRequest(t, handler, http.MethodGet, path+"/candidates?"+values.Encode(), nil), &response)
		return response.Items
	}
	first, second := query("Вариант первый"), query("Вариант второй")
	if len(first) != 1 || len(second) != 1 || first[0].Metadata.Title != "Вариант первый" || second[0].Metadata.Title != "Вариант второй" || first[0].ID == second[0].ID {
		t.Fatalf("поисковые варианты смешались: %+v, %+v", first, second)
	}
	original, err := app.Catalog.Get(ctx, id)
	if err != nil || original.Metadata.Title != saved.Title || original.Metadata.ISBN != saved.ISBN || !strings.EqualFold(strings.Join(original.Metadata.Authors, ","), saved.Authors[0]) || original.Metadata.Description != "" {
		t.Fatalf("поиск изменил карточку: %+v, %v", original.Metadata, err)
	}
	var applied catalog.Record
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, path+"/apply", map[string]any{"candidate_id": first[0].ID, "fields": []string{"title"}}), &applied)
	if applied.Metadata.Title != "Вариант первый" || applied.Metadata.ISBN != saved.ISBN {
		t.Fatalf("применение использовало другой результат: %+v", applied.Metadata)
	}
	tooLong := url.Values{"title": {strings.Repeat("я", 300)}}
	if rejected := apiRequest(t, handler, http.MethodGet, path+"/candidates?"+tooLong.Encode(), nil); rejected.Code != http.StatusBadRequest {
		t.Fatalf("длинный поисковый параметр принят: HTTP %d", rejected.Code)
	}
}

func TestMetadataSearchRetainsPartialResultAndRequiresExplicitCollectionCover(t *testing.T) {
	app, id := newMetadataTestApp(t)
	handler := httpapi.New(app)
	path := "/api/v1/books/" + id + "/metadata"
	app.Metadata = registry.New[metadata.Provider]()
	if err := app.Metadata.Register(lookupFixture{id: "failed", err: errors.New("проверочный отказ провайдера")}); err != nil {
		t.Fatal(err)
	}
	var cover bytes.Buffer
	if err := png.Encode(&cover, image.NewRGBA(image.Rect(0, 0, 10, 15))); err != nil {
		t.Fatal(err)
	}
	const origin = "https://example.invalid/edition"
	fixture := lookupFixture{
		id: "collection", cover: cover.Bytes(),
		items: []metadata.Candidate{{
			ID: "edition", Provider: "collection", Kind: metadata.KindCollection, SourceURL: origin, CoverURL: origin + "/cover",
			Metadata: book.Metadata{Title: "Чужое название сборника", Description: "Описание сборника"},
		}},
	}
	if err := app.Metadata.Register(fixture); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Items    []metadata.Candidate
		Warnings []string
	}
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, path+"/candidates", nil), &result)
	if len(result.Items) != 1 || len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "проверочный отказ") {
		t.Fatalf("частичный отказ провайдера скрыл результат или причину: %+v", result)
	}
	lookupID := result.Items[0].ID
	for _, fields := range [][]string{nil, {"description"}, {"cover", "title"}} {
		response := apiRequest(t, handler, http.MethodPost, path+"/apply", map[string]any{"candidate_id": lookupID, "fields": fields})
		if response.Code != http.StatusBadRequest {
			t.Fatalf("неподтверждённые поля сборника приняты: %v, HTTP %d", fields, response.Code)
		}
	}
	var applied catalog.Record
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, path+"/apply", map[string]any{"candidate_id": lookupID, "fields": []string{"cover"}}), &applied)
	if applied.Metadata.Title != "Исходная книга" || applied.Metadata.Description != "" || applied.CoverSource != origin {
		t.Fatalf("применение обложки изменило карточку произведения: %+v", applied)
	}
}
