package integration

import (
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/source"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestCatalogOrdersMetadataBeforeEverySortAndPage(t *testing.T) {
	ctx := t.Context()
	app := newApp(t, t.TempDir())
	const sourceID = "metadata-order"
	entries := []source.Entry{
		{Key: "none", Format: "fb2", Metadata: book.Metadata{Title: "Проверка Альфа", SeriesIndex: 1, Description: "\r\n\t\u00a0 "}},
		{Key: "cover", Format: "fb2", Metadata: book.Metadata{Title: "Проверка Бета", SeriesIndex: 3}},
		{Key: "description", Format: "fb2", Metadata: book.Metadata{Title: "Проверка Гамма", SeriesIndex: 2, Description: "Аннотация"}},
		{Key: "both-later", Format: "fb2", Metadata: book.Metadata{Title: "Проверка Дельта", SeriesIndex: 5, Description: "Аннотация"}},
		{Key: "both-first", Format: "fb2", Metadata: book.Metadata{Title: "Проверка Ель", SeriesIndex: 4, Description: "Аннотация"}},
		{Key: "filtered-out", Format: "txt", Metadata: book.Metadata{Title: "Проверка Контроль", Description: "Аннотация"}},
	}
	for i := range entries {
		entries[i].SourceID = sourceID
		entries[i].Metadata.Authors = []string{"Каталожный автор"}
		entries[i].Metadata.Language = "ru"
		entries[i].Metadata.Series = "Проверочная серия"
	}
	generation, err := app.Catalog.BeginScan(ctx, sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if err = app.Catalog.UpsertBatch(ctx, entries, generation); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"cover", "both-later", "both-first", "filtered-out"} {
		if err = app.Catalog.SetCover(ctx, catalog.ID(sourceID, key), filepath.Join(t.TempDir(), "evicted.jpg"), "image/jpeg"); err != nil {
			t.Fatal(err)
		}
	}
	for _, entry := range entries {
		position := book.Position{ContentID: "fixture", Fraction: 1 - entry.Metadata.SeriesIndex/10}
		reading := "reading"
		if _, err = app.Catalog.PatchState(ctx, catalog.ID(sourceID, entry.Key), catalog.StatePatch{Position: &position, Status: &reading}); err != nil {
			t.Fatal(err)
		}
	}
	api := httpapi.New(app)
	read := func(t *testing.T, query url.Values) catalog.Page[catalog.Record] {
		t.Helper()
		var result catalog.Page[catalog.Record]
		decodeResponse(t, apiRequest(t, api, http.MethodGet, "/api/v1/books?"+query.Encode(), nil), &result)
		return result
	}
	wants := []string{"cover", "description", "both-later", "both-first", "none"}
	for _, sort := range []string{"added", "author", "title", "series", "progress", "recent"} {
		t.Run(sort, func(t *testing.T) {
			query := url.Values{"sort": {sort}, "format": {"fb2"}, "language": {"ru"}, "status": {"reading"}, "limit": {"2"}}
			if sort != "added" {
				query.Set("q", "Проверка")
			}
			var keys []string
			for offset := 0; offset < 5; offset += 2 {
				query.Set("offset", strconv.Itoa(offset))
				page := read(t, query)
				if page.Total != 5 || page.Offset != offset {
					t.Fatalf("выдача: всего %d, смещение %d", page.Total, page.Offset)
				}
				for _, item := range page.Items {
					keys = append(keys, item.Key)
				}
			}
			switch sort {
			case "added", "recent":
				if len(keys) != 5 {
					t.Fatalf("ожидалось пять книг: %v", keys)
				}
				slices.Sort(keys[:4])
				if !slices.Equal(keys, []string{"both-first", "both-later", "cover", "description", "none"}) {
					t.Errorf("неверные группы заполненности: %v", keys)
				}
			case "series", "progress":
				if !slices.Equal(keys, []string{"description", "cover", "both-first", "both-later", "none"}) {
					t.Errorf("порядок внутри групп заполненности: %v", keys)
				}
			default:
				if !slices.Equal(keys, wants) {
					t.Errorf("алфавитный порядок внутри групп заполненности: %v", keys)
				}
			}
		})
	}
	if err = app.Catalog.SetCover(ctx, catalog.ID(sourceID, "cover"), "", ""); err != nil {
		t.Fatal(err)
	}
	page := read(t, url.Values{"sort": {"title"}, "format": {"fb2"}, "limit": {"1"}})
	if len(page.Items) != 1 || page.Items[0].Key != "description" {
		t.Fatalf("удаление ссылки на обложку не изменило порядок: %+v", page.Items)
	}
	time.Sleep(time.Millisecond)
	if _, err = app.Catalog.PatchState(ctx, catalog.ID(sourceID, "none"), catalog.StatePatch{StartReading: true}); err != nil {
		t.Fatal(err)
	}
	var resume catalog.Page[catalog.Record]
	decodeResponse(t, apiRequest(t, api, http.MethodGet, "/api/v1/reading/continue?format=fb2&limit=1", nil), &resume)
	if len(resume.Items) != 1 || resume.Items[0].Key != "none" {
		t.Fatalf("возобновление не выбрало последнюю открытую книгу: %+v", resume.Items)
	}
}

func TestCatalogSearchAcceptsDecomposedAccents(t *testing.T) {
	ctx := t.Context()
	app := newApp(t, t.TempDir())
	entry := source.Entry{SourceID: "source", Key: "book", Format: "pdf", Metadata: book.Metadata{Title: "Байесовская статистика", Authors: []string{"Уилл Курт"}}}
	if err := app.Catalog.UpsertBatch(ctx, []source.Entry{entry}, 1); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"Баи\u0306есовская", "баИ\u0306есовская уил курт"} {
		page, err := app.Catalog.Search(ctx, catalog.Query{Q: query})
		if err != nil || page.Total != 1 {
			t.Errorf("поиск по %q: всего %d, ошибка %v", query, page.Total, err)
		}
	}
}
