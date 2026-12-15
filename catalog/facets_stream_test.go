package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestWideGuestFacetsMatchSQLResponse(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	store, err := Open(ctx, filepath.Join(root, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	published := source.Definition{ID: "books", Kind: "files", Path: filepath.Join(root, "Books")}
	comics := source.Definition{ID: "comics", Kind: "files", Path: filepath.Join(root, "Comics")}
	genres := []string{"", "shared-tag", "shared-tag", "Book & Music"}
	for i := range 1005 {
		genres = append(genres, fmt.Sprintf("genre-%04d", i))
	}
	entries := []source.Entry{
		{SourceID: published.ID, Key: "archive", Format: "fb2", Location: source.Locator{Archive: filepath.Join(published.Path, "bundle.zip"), Member: "1.fb2"},
			Metadata: book.Metadata{Title: "Архив", Language: "ru", Genres: genres}},
		{SourceID: published.ID, Key: "loose", Format: "epub", Location: source.Locator{Path: filepath.Join(published.Path, "loose.epub")},
			Metadata: book.Metadata{Title: "Книга", Language: "en", Genres: []string{"shared-tag"}}, Availability: "missing"},
		{SourceID: comics.ID, Key: "comic", Format: "cbz", Location: source.Locator{Path: filepath.Join(comics.Path, "issue.cbz")},
			Metadata: book.Metadata{Genres: []string{"comic-tag"}}},
		{SourceID: published.ID, Key: "another", Format: "epub", Location: source.Locator{Path: filepath.Join(published.Path, "another.epub")},
			Metadata: book.Metadata{Genres: []string{"shared-tag"}}},
		{SourceID: published.ID, Key: "stale", Format: "fb2", Location: source.Locator{Path: filepath.Join(published.Path+"-old", "old.fb2")},
			Metadata: book.Metadata{Title: "Старый корень", Genres: []string{"excluded"}}},
		{SourceID: published.ID, Key: "remote", Format: "fb2", Location: source.Locator{URL: "https://example.invalid/1.fb2", Path: filepath.Join(published.Path, "remote.fb2")},
			Metadata: book.Metadata{Title: "Сетевой файл", Genres: []string{"excluded"}}},
		{SourceID: published.ID, Key: "deleted", Format: "fb2", Location: source.Locator{Path: filepath.Join(published.Path, "removed.fb2")}, IndexDeleted: true,
			Metadata: book.Metadata{Title: "Удалённая", Genres: []string{"excluded"}}},
	}
	if err := store.UpsertBatch(ctx, entries, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE books SET genres='["shared-tag",null]' WHERE id IN (?,?)`,
		ID(published.ID, "loose"), ID(published.ID, "another")); err != nil {
		t.Fatal(err)
	}
	profile := WithProfile(ctx, "guest-facet-test")
	for _, id := range []string{"guest-facet-test", "other-profile"} {
		private := source.Entry{SourceID: published.ID, Key: id, Format: "fb2", Location: source.Locator{Path: filepath.Join(published.Path, id+".fb2")},
			Metadata: book.Metadata{Title: "Личная книга", Genres: []string{"profile-tag"}}}
		if err := store.UpsertBatch(WithProfile(ctx, id), []source.Entry{private}, 1); err != nil {
			t.Fatal(err)
		}
	}
	hidden := ID(published.ID, "archive")
	if err := store.SetCopyHidden(profile, hidden, true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PatchState(profile, hidden, StatePatch{StartReading: true}); err != nil {
		t.Fatal(err)
	}
	guest := WithLocalSourceScope(profile, []source.Definition{published, comics})
	from, err := store.facetBookSource(guest)
	if err != nil || from != facetSequentialBooks {
		t.Fatalf("ожидалась широкая выборка: %q %v", from, err)
	}
	fast, err := store.Facets(guest)
	if err != nil || fast.Total != 5 || len(fast.Genres) != 1000 || fast.Genres[0] != (Facet{Value: "shared-tag", Label: "shared-tag", Count: 3}) {
		t.Fatalf("неверный результат широкой выборки: книг=%d жанров=%d, %v", fast.Total, len(fast.Genres), err)
	}

	// Посторонний источник меняет план SQLite без изменения видимого каталога.
	outside := make([]source.Entry, 12)
	for i := range outside {
		outside[i] = source.Entry{SourceID: "outside", Key: fmt.Sprint(i), Format: "fb2", Location: source.Locator{Path: filepath.Join(root, "Outside", fmt.Sprint(i)+".fb2")}}
	}
	if err := store.UpsertBatch(ctx, outside, 1); err != nil {
		t.Fatal(err)
	}
	from, err = store.facetBookSource(guest)
	if err != nil || from == facetSequentialBooks {
		t.Fatalf("ожидался прежний запрос SQLite: %q %v", from, err)
	}
	prior, err := store.Facets(guest)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(prior, fast) {
		for i, f := range prior.Genres {
			if f != fast.Genres[i] {
				t.Fatalf("порядок или отсечение жанров отличаются на позиции %d: %+v и %+v", i, f, fast.Genres[i])
			}
		}
		t.Fatalf("фасеты отличаются: total %d/%d, статусы %+v/%+v, источники %+v/%+v",
			prior.Total, fast.Total, prior.Statuses, fast.Statuses, prior.Sources, fast.Sources)
	}
}

func TestWideGuestFacetStreamFallsBackWithoutPartialResult(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	store, err := Open(ctx, filepath.Join(root, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	def := source.Definition{ID: "books", Kind: "files", Path: root}
	guest := WithLocalSourceScope(ctx, []source.Definition{def})
	id := ID(def.ID, "large")
	if err := store.UpsertBatch(ctx, []source.Entry{{
		SourceID: def.ID, Key: "large", Format: "fb2", Location: source.Locator{Path: filepath.Join(root, "large.fb2")},
	}}, 1); err != nil {
		t.Fatal(err)
	}
	distinct := make([]string, 8200)
	for i := range distinct {
		distinct[i] = fmt.Sprintf("%04d", i)
	}
	distinctJSON, err := json.Marshal(distinct)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		raw       string
		wantCount int
	}{
		{raw: `[42]`, wantCount: 1},
		{raw: `["\ud800"]`, wantCount: 1},
		{raw: `["` + strings.Repeat("a", 64<<10) + `"]`, wantCount: 1},
		{raw: string(distinctJSON), wantCount: 1000},
	} {
		if _, err := store.db.ExecContext(ctx, `UPDATE books SET genres=? WHERE id=?`, tc.raw, id); err != nil {
			t.Fatal(err)
		}
		var partial Facets
		if ok, err := store.streamBookFacets(guest, &partial); ok || err != nil || partial.Total != 0 || len(partial.Genres) != 0 {
			t.Fatalf("поток вернул неполный результат: %t %v", ok, err)
		}
		out, err := store.Facets(guest)
		if err != nil || out.Total != 1 || len(out.Genres) != tc.wantCount || out.Genres[0].Count != 1 {
			t.Fatalf("резервная агрегация SQLite: total=%d, genre count=%d, %v", out.Total, len(out.Genres), err)
		}
	}
	cancelled, cancel := context.WithCancel(guest)
	cancel()
	var out Facets
	if ok, err := store.streamBookFacets(cancelled, &out); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("отменённый запрос должен завершиться без резервного обхода: %t %v", ok, err)
	}
}
