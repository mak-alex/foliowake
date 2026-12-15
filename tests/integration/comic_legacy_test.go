package integration

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/jobs"
	"libreshelf/service"
	"libreshelf/source"
	"libreshelf/source/inpx"
)

func TestLegacyComicFilenameRepairWithoutSourceScan(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	var page bytes.Buffer
	if err := png.Encode(&page, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	zipData := func(name string, data []byte, info string) []byte {
		t.Helper()
		var out bytes.Buffer
		z := zip.NewWriter(&out)
		for name, data := range map[string][]byte{name: data, "ComicInfo.xml": []byte(info)} {
			if len(data) == 0 {
				continue
			}
			w, err := z.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = w.Write(data); err != nil {
				t.Fatal(err)
			}
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	const target = "Injustice - Year Three 002.cbr"
	const tenth = "Injustice - Year Three 010.cbz"
	const otherYear = "Injustice - Year Two 002.cbz"
	const ground = "Injustice - Ground Zero 002.cbz"
	const embedded = "Injustice - Year Three 009.cbz"
	const manual = "Night Coast #003.cbz"
	const alreadyNamed = "Night Coast #007.cbz"
	const authoritativeAlias = "Night Coast #008.cbz"
	const literal = "Orion Vol 2 007.cbz"
	const missingVolume = "Harbor Vol 3/Harbor #2.cbz"
	const annual = "Injustice - Year Three Annual (2015).cbz"
	const arkham = "Arkham Unhinged 004.cbr"
	const comicInfo = `<ComicInfo><Series>Другой цикл</Series><Number>5A</Number></ComicInfo>`
	const authoritativeInfo = `<ComicInfo><Series>Night Coast</Series><Number>008</Number></ComicInfo>`
	plain := zipData("1.png", page.Bytes(), "")
	samples := map[string][]byte{
		target: plain, tenth: plain, otherYear: plain, ground: plain, manual: plain, annual: plain,
		alreadyNamed: plain, literal: plain, missingVolume: plain,
		authoritativeAlias: zipData("1.png", page.Bytes(), authoritativeInfo),
		embedded:           zipData("1.png", page.Bytes(), comicInfo),
		"arkham.zip":       zipData(arkham, plain, ""),
	}
	for name, data := range samples {
		filename := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, data, 0444); err != nil {
			t.Fatal(err)
		}
	}
	app := newApp(t, t.TempDir())
	def := source.Definition{ID: "legacy-comics", Kind: "files", Name: "Комиксы", Path: root, Recursive: true, Enabled: true}
	scanSource(t, app, def)
	pastFirstPage := make([]source.Entry, 130)
	for i := range pastFirstPage {
		name := fmt.Sprintf("A Unconfirmed %03d", i)
		pastFirstPage[i] = source.Entry{
			SourceID: def.ID, Key: "file:" + name + ".cbr", Format: "cbr",
			Location: source.Locator{Path: filepath.Join(root, name+".cbr")}, Metadata: book.Metadata{Title: name},
		}
	}
	if err := app.Catalog.UpsertBatch(ctx, pastFirstPage, 1); err != nil {
		t.Fatal(err)
	}
	api := httpapi.New(app)
	search := func(query string) catalog.Page[catalog.Record] {
		t.Helper()
		var result catalog.Page[catalog.Record]
		decodeResponse(t, apiRequest(t, api, http.MethodGet, "/api/v1/books?q="+url.QueryEscape(query), nil), &result)
		return result
	}
	if result := search("Injustice Year Three #2"); result.Total != 0 {
		t.Fatalf("исходный поиск не должен угадывать номер: %+v", result)
	}
	id := catalog.ID(def.ID, "file:"+target)
	reopened, err := app.OpenBook(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	position := book.Position{ContentID: reopened.ContentID, Page: 1, Fraction: .5}
	if _, err = app.Catalog.PatchState(ctx, id, catalog.StatePatch{Position: &position}); err != nil {
		t.Fatal(err)
	}
	note, err := app.Catalog.AddAnnotation(ctx, id, catalog.Annotation{Kind: "note", Text: "До обновления серий"})
	if err != nil {
		t.Fatal(err)
	}
	shelf, err := app.Catalog.SaveCollection(ctx, catalog.Collection{Name: "Комиксы"})
	if err != nil {
		t.Fatal(err)
	}
	if err = app.Catalog.AddToCollection(ctx, shelf.ID, []string{id}); err != nil {
		t.Fatal(err)
	}
	if _, err = app.OpenBook(ctx, catalog.ID(def.ID, "file:"+embedded)); err != nil {
		t.Fatal(err)
	}
	authoritativeID := catalog.ID(def.ID, "file:"+authoritativeAlias)
	if _, err = app.OpenBook(ctx, authoritativeID); err != nil {
		t.Fatal(err)
	}
	volumeID := catalog.ID(def.ID, "file:"+missingVolume)
	volumeDetails := book.Metadata{Title: "Сохранённый выпуск", Series: "Harbor", SeriesNumber: "002"}
	if err := app.Catalog.SetMetadata(ctx, volumeID, volumeDetails, false); err != nil {
		t.Fatal(err)
	}
	manualID := catalog.ID(def.ID, "file:"+manual)
	if err = app.Catalog.SetMetadata(ctx, manualID, book.Metadata{Title: "Моё название", Series: "Моя серия"}, true); err != nil {
		t.Fatal(err)
	}
	const unindexed = "Injustice - Year Three 008.cbz"
	if err = os.WriteFile(filepath.Join(root, unindexed), plain, 0444); err != nil {
		t.Fatal(err)
	}
	rules := []book.ComicSeriesAlias{
		{Variant: "Injustice - Year Three", Series: "Injustice - Year Three"},
		{Variant: "Injustice - Year Two", Series: "Injustice - Year Two"},
		{Variant: "Injustice - Ground Zero", Series: "Injustice - Ground Zero"},
		{Variant: "Arkham Unhinged", Series: "Arkham Unhinged"},
		{Variant: "Orion Vol 2", Series: "Orion Vol 2"},
		{Variant: "Night Coast", Series: "Берег"},
	}
	memberCtx := catalog.WithProfile(ctx, "member")
	if _, err := app.ScanSourceComicAliases(memberCtx, def.ID); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("гость получил доступ к восстановлению: %v", err)
	}
	route := "/api/v1/sources/" + def.ID + "/comic-aliases"
	decodeResponse(t, apiRequest(t, api, http.MethodPut, route, map[string]any{"comic_series_aliases": rules}), &map[string]any{})
	repair := func() {
		t.Helper()
		var job jobs.Snapshot
		decodeResponse(t, apiRequest(t, api, http.MethodPost, route+"/scan", nil), &job)
		if done := awaitJob(t, app, job); done.State != "completed" {
			t.Fatal(done)
		}
	}
	repair()
	literalID := catalog.ID(def.ID, "file:"+literal)
	want := map[string]string{
		"Injustice Year Three #2":   id,
		"Injustice Year Three #002": id,
		"Injustice Year Two #2":     catalog.ID(def.ID, "file:"+otherYear),
		"Injustice Ground Zero #2":  catalog.ID(def.ID, "file:"+ground),
		"Arkham Unhinged #4":        catalog.ID(def.ID, "zip:arkham.zip\x00"+arkham),
		"Orion Vol 2 #7":            literalID,
		"Orion Vol 2 #007":          literalID,
		"Harbor Vol 3 #2":           volumeID,
		"Берег #7":                  catalog.ID(def.ID, "file:"+alreadyNamed),
		"Night Coast #007":          catalog.ID(def.ID, "file:"+alreadyNamed),
		"Night Coast #8":            authoritativeID,
	}
	for query, id := range want {
		t.Run(query, func(t *testing.T) {
			if result := search(query); result.Total != 1 || len(result.Items) != 1 || result.Items[0].ID != id {
				t.Fatalf("поиск %q: %+v", query, result)
			} else if id == literalID {
				issue, ok := book.ParseComicIssueSearch(query)
				row := result.Items[0]
				if !ok || !issue.Matches(row.Metadata, row.SeriesAliases...) {
					t.Fatalf("офлайн-поиск пропустил подтверждённое название: %+v", row)
				}
			}
		})
	}
	if result := search("Injustice Year Three #8"); result.Total != 0 {
		t.Fatal("обновление описаний не должно добавлять новые файлы")
	}
	record, err := app.Catalog.Get(ctx, id)
	if err != nil || record.Metadata.SeriesNumber != "002" || record.State.Position.ContentID != position.ContentID ||
		record.State.Position.Page != position.Page || record.Metadata.Title != strings.TrimSuffix(target, ".cbr") {
		t.Fatalf("запись выпуска: %+v, %v", record, err)
	}
	order, err := app.Catalog.Search(ctx, catalog.Query{Series: record.Metadata.Series, SeriesGroup: record.SeriesGroup, Sort: "series"})
	if err != nil || len(order.Items) != 2 || order.Items[0].ID != id || order.Items[1].ID != catalog.ID(def.ID, "file:"+tenth) {
		t.Fatalf("порядок серии: %+v, %v", order, err)
	}
	for id, series := range map[string]string{manualID: "Моя серия", authoritativeID: "Night Coast", catalog.ID(def.ID, "file:"+embedded): "Другой цикл", catalog.ID(def.ID, "file:"+annual): ""} {
		row, err := app.Catalog.Get(ctx, id)
		if err != nil || row.Metadata.Series != series {
			t.Fatalf("исходные сведения изменились: %+v, %v", row, err)
		}
	}
	notes, err := app.Catalog.Annotations(ctx, id, "", "")
	if err != nil || len(notes) != 1 || notes[0].ID != note.ID {
		t.Fatalf("заметки изменились: %+v, %v", notes, err)
	}
	members, err := app.Catalog.Search(ctx, catalog.Query{CollectionID: shelf.ID})
	if err != nil || len(members.Items) != 1 || members.Items[0].ID != id {
		t.Fatalf("полка изменилась: %+v, %v", members, err)
	}
	protected := []string{id, volumeID, literalID, authoritativeID, catalog.ID(def.ID, "file:"+alreadyNamed)}
	before := map[string]int64{}
	for _, id := range protected {
		row, err := app.Catalog.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		before[id] = row.UpdatedAt
	}
	repair()
	for id, timestamp := range before {
		if row, err := app.Catalog.Get(ctx, id); err != nil || row.UpdatedAt != timestamp {
			t.Fatalf("повторное применение снова изменило готовую запись: %+v, %v", row, err)
		}
	}
	var read service.ReadingSession
	decodeResponse(t, apiRequest(t, api, http.MethodPost, "/api/v1/books/"+id+"/open", nil), &read)
	if read.Position.Page != position.Page || read.ContentID != position.ContentID || read.Metadata.SeriesNumber != "002" {
		t.Fatalf("открытие восстановленного выпуска: %+v", read)
	}
	index := filepath.Join(t.TempDir(), "comics.inpx")
	if _, err := service.ExportINPX(ctx, app.Catalog, root, "comics", index, def.ID); err != nil {
		t.Fatal(err)
	}
	var exported book.Metadata
	err = inpx.New().Scan(ctx, source.Definition{Path: index, ArchiveRoot: root}, func(entry source.Entry) error {
		if entry.Location == record.Location {
			exported = entry.Metadata
		}
		return nil
	})
	if err != nil || exported.Series != record.Metadata.Series || exported.SeriesNumber != "002" {
		t.Fatalf("сведения о выпуске в INPX: %+v, %v", exported, err)
	}
	for name, data := range samples {
		if got, err := os.ReadFile(filepath.Join(root, name)); err != nil || !bytes.Equal(got, data) {
			t.Fatalf("исходный архив %q изменён: %v", name, err)
		}
	}
}
