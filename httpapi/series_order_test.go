package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/service"
	"libreshelf/source"
)

func TestSeriesOrderShowsNumberedAndUnnumberedBooksWithStart(t *testing.T) {
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	entry := func(title, author, language, availability, description string, number float64) source.Entry {
		return source.Entry{Key: title, SourceID: "series", Format: "fb2", Availability: availability,
			Metadata: book.Metadata{Title: title, Authors: []string{author}, Language: language,
				Series: "Test Series", SeriesIndex: number, Description: description}}
	}
	entries := []source.Entry{
		entry("Unnumbered", "First author", "ru", "present", "", 0),
		entry("9: full record", "First author", "ru", "present", "Description", 9),
		entry("3: another author", "Second author", "ru", "present", "", 3),
		entry("1: missing", "First author", "ru", "missing", "", 1),
		entry("2: second", "First author", "ru", "present", "", 2),
		entry("2: alternative", "First author", "ru", "present", "Description", 2),
		entry("1: English", "First author", "en", "present", "", 1),
	}
	if err := app.Catalog.UpsertBatch(t.Context(), entries, 0); err != nil {
		t.Fatal(err)
	}

	const token = "owner-test-token-at-least-24-characters"
	api := NewMobile(app, token)
	get := func(query string) struct {
		Items           []catalog.Record `json:"items"`
		Total           int              `json:"total"`
		Start           *catalog.Record  `json:"start"`
		RepeatedNumbers []float64        `json:"repeated_numbers"`
	} {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), "GET", "https://127.0.0.1/api/v1/series/order?series=Test+Series&series_language=ru&"+query, nil)
		req.RemoteAddr = "127.0.0.1:4321"
		req.Header.Set("Authorization", "Bearer "+token)
		reply := httptest.NewRecorder()
		api.ServeHTTP(reply, req)
		if reply.Code != 200 {
			t.Fatalf("HTTP %d: %s", reply.Code, reply.Body)
		}
		var page struct {
			Items           []catalog.Record `json:"items"`
			Total           int              `json:"total"`
			Start           *catalog.Record  `json:"start"`
			RepeatedNumbers []float64        `json:"repeated_numbers"`
		}
		if err := json.Unmarshal(reply.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	page := get("limit=2&series_author=First+author")
	if page.Total != 5 || len(page.Items) != 2 || page.Items[0].Metadata.SeriesIndex != 1 ||
		page.Items[1].Metadata.SeriesIndex != 2 || page.Start == nil || page.Start.Metadata.SeriesIndex != 2 ||
		!slices.Equal(page.RepeatedNumbers, []float64{2}) {
		t.Fatalf("неверное начало или порядок серии: %+v", page)
	}
	remaining := get("offset=2")
	if remaining.Total != 6 || len(remaining.Items) != 4 || remaining.Items[0].Metadata.SeriesIndex != 2 ||
		remaining.Items[1].Metadata.SeriesIndex != 3 || remaining.Items[3].Metadata.Title != "Unnumbered" ||
		!slices.Equal(remaining.RepeatedNumbers, []float64{2}) {
		t.Fatalf("неверная межавторская последовательность или пагинация: %+v", remaining)
	}
	visible := get("availability=present")
	if visible.Total != 5 || visible.Items[0].Metadata.SeriesIndex != 2 {
		t.Fatalf("фильтр доступности книги не применён: %+v", visible)
	}
	library, err := app.Catalog.Search(t.Context(), catalog.Query{Series: "Test Series", SeriesLanguage: "ru", Sort: "series"})
	if err != nil || len(library.Items) != 6 || library.Items[0].Metadata.SeriesIndex != 1 || library.Items[3].Metadata.SeriesIndex != 3 {
		t.Fatalf("нарушен порядок номеров в библиотеке: %+v, %v", library, err)
	}
	next, err := app.Catalog.NextInSeries(t.Context(), catalog.ID("series", "2: second"))
	if err != nil || next == nil || next.Metadata.SeriesIndex != 9 {
		t.Fatalf("Следующая книга относится к тому же номеру или другой серии: %+v, %v", next, err)
	}
}
