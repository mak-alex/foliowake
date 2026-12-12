package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/service"
	"libreshelf/source"
)

func TestDiscoveryUsesReadingHistoryAndGroupsUpcomingVolumes(t *testing.T) {
	ctx := t.Context()
	app, err := service.New(ctx, service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	const sourceID, token = "library", "owner-test-token-at-least-24-characters"
	entry := func(key, title, series, genre string, number float64) source.Entry {
		return source.Entry{Key: key, SourceID: sourceID, Format: "fb2", Availability: "present",
			Metadata: book.Metadata{Title: title, Authors: []string{"Автор"}, Language: "ru",
				Genres: []string{genre}, Series: series, SeriesIndex: number}}
	}
	entries := []source.Entry{
		entry("a1", "Часть первая", "Серия А", "sf_fantasy", 1),
		entry("a2", "Часть вторая", "Серия А", "sf_fantasy", 2),
		entry("a3", "Часть третья", "Серия А", "sf_fantasy", 3),
		entry("a3copy", "Часть третья — другое издание", "Серия А", "sf_fantasy", 3),
		entry("a4", "Часть четвёртая", "Серия А", "sf_fantasy", 4),
		entry("a5", "Часть пятая", "Серия А", "sf_fantasy", 5),
		entry("b1", "Другой цикл, первая", "Серия Б", "sf_fantasy", 1),
		entry("b2", "Другой цикл, вторая", "Серия Б", "sf_fantasy", 2),
		entry("c1", "Новая серия, первая", "Серия В", "sf_fantasy", 1),
		entry("c2", "Новая серия, вторая", "Серия В", "sf_fantasy", 2),
		entry("d1", "Детектив", "", "detective", 0),
		entry("a6", "Часть шестая", "Серия А", "sf_fantasy", 6),
		entry("unknown", "Рассказ без номера", "Серия А", "sf_fantasy", 0),
	}
	entries[5].Availability = "missing"
	entries[len(entries)-2].Metadata.Authors = []string{"Другой автор серии"}
	if err := app.Catalog.UpsertBatch(ctx, entries, 0); err != nil {
		t.Fatal(err)
	}
	reading, finished := "reading", "finished"
	invite, err := app.Catalog.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	session, err := app.Catalog.RegisterProfile(ctx, invite.Invite, "Guest", "guest@example.test", "Проверочная-фраза-гостя")
	if err != nil {
		t.Fatal(err)
	}
	guest := catalog.WithProfile(ctx, session.Profile.ID)
	for key, status := range map[string]*string{"a1": &reading, "a2": &reading, "b1": &finished} {
		if _, err := app.Catalog.PatchState(ctx, catalog.ID(sourceID, key), catalog.StatePatch{Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Catalog.UpsertBatch(guest, []source.Entry{entry("private", "Чужая книга", "", "sf_fantasy", 0)}, 0); err != nil {
		t.Fatal(err)
	}

	api := NewMobile(app, token)
	type item struct {
		Book  catalog.Record   `json:"book"`
		Books []catalog.Record `json:"books"`
		Genre string           `json:"genre"`
	}
	lane := func(query string, status int, asGuest bool) catalog.Page[item] {
		t.Helper()
		credential := token
		if asGuest {
			credential = session.Token
		}
		req := httptest.NewRequestWithContext(ctx, "GET", "https://127.0.0.1/api/v1/discovery?"+query, nil)
		req.RemoteAddr = "127.0.0.1:4321"
		req.Header.Set("Authorization", "Bearer "+credential)
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("GET %s: HTTP %d: %s", query, res.Code, res.Body)
		}
		var page catalog.Page[item]
		if status == 200 {
			if err := json.Unmarshal(res.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
		}
		return page
	}

	next := lane("lane=next&availability=present", 200, false)
	counts := map[string][]float64{}
	for _, item := range next.Items {
		if len(item.Books) == 0 || item.Books[0].ID != item.Book.ID {
			t.Fatalf("неверное начало серии: %v", item)
		}
		for _, volume := range item.Books {
			counts[item.Book.Metadata.Series] = append(counts[item.Book.Metadata.Series], volume.Metadata.SeriesIndex)
		}
	}
	if !slices.Equal(counts["Серия А"], []float64{3, 4, 6}) || !slices.Equal(counts["Серия Б"], []float64{2}) || next.Total != 2 {
		t.Fatalf("неверные следующие тома: %v", counts)
	}
	suggestions := lane("lane=series&seed=one&availability=present", 200, false)
	if len(suggestions.Items) != 1 || suggestions.Items[0].Book.Key != "c1" || suggestions.Items[0].Genre != "sf_fantasy" {
		t.Fatalf("неверный первый том рекомендованной серии: %v", suggestions)
	}
	const genres = "lane=genres&seed=one&availability=present"
	first, second := lane(genres+"&limit=1", 200, false), lane(genres+"&limit=1&offset=1", 200, false)
	if len(first.Items) != 1 || len(second.Items) != 1 || first.Items[0].Book.ID == second.Items[0].Book.ID ||
		!reflect.DeepEqual(first, lane(genres+"&limit=1", 200, false)) {
		t.Fatalf("несогласованные страницы рекомендаций: %v, %v", first, second)
	}
	for _, item := range lane(genres, 200, false).Items {
		if item.Genre != "sf_fantasy" || item.Book.Key == "private" || item.Book.State.Status == "reading" || item.Book.State.Status == "finished" {
			t.Fatalf("неподходящая книга в рекомендациях: %v", item)
		}
	}
	for _, kind := range []string{"genres", "series", "next"} {
		empty := lane("lane="+kind, 200, true)
		if empty.Total != 0 || empty.Items == nil {
			t.Fatalf("история другого профиля влияет на рекомендации: %v", empty)
		}
	}
	lane("lane=unknown", 400, false)
}
