package integration

import (
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/source"
	"net/http"
	"testing"
)

func TestCatalogHealthCountsMatchAvailabilityAndINPXFilters(t *testing.T) {
	app := newApp(t, t.TempDir())
	entries := []source.Entry{
		{Key: "unverified", Availability: "unknown"},
		{Key: "unverified-deleted", Availability: "unknown", IndexDeleted: true},
		{Key: "missing", Availability: "missing"},
		{Key: "present", Availability: "present"},
		{Key: "remote", Availability: "remote"},
	}
	for i := range entries {
		entries[i].SourceID = "health"
		entries[i].Format = "fb2"
		entries[i].Metadata = book.Metadata{Title: entries[i].Key, Language: "ru"}
	}
	if err := app.Catalog.UpsertBatch(t.Context(), entries, 0); err != nil {
		t.Fatal(err)
	}
	api := httpapi.New(app)
	var stats struct {
		Books      int64 `json:"books"`
		Missing    int64 `json:"missing"`
		Unverified int64 `json:"unverified"`
		Deleted    int64 `json:"deleted"`
	}
	decodeResponse(t, apiRequest(t, api, http.MethodGet, "/api/v1/stats", nil), &stats)
	if stats.Books != 5 || stats.Missing != 1 || stats.Unverified != 2 || stats.Deleted != 1 {
		t.Fatalf("сводка смешала физическое наличие с пометками INPX: %+v", stats)
	}
	var filtered catalog.Page[catalog.Record]
	decodeResponse(t, apiRequest(t, api, http.MethodGet, "/api/v1/books?availability=unknown&include_deleted=true&limit=1", nil), &filtered)
	if filtered.Total != stats.Unverified {
		t.Fatalf("фильтр нашёл %d записей, счётчик сообщил %d", filtered.Total, stats.Unverified)
	}
}
