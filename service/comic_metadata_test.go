package service

import (
	"bytes"
	"image"
	"image/png"
	"path/filepath"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/source"
)

func TestComicSeriesBackfillAndEmbeddedPriority(t *testing.T) {
	ctx := t.Context()
	app, err := New(ctx, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	root := t.TempDir()
	def, err := app.SaveSource(source.Definition{Kind: "files", Path: root, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var page bytes.Buffer
	if err := png.Encode(&page, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	const embedded = `<ComicInfo><Title>Ночное небо</Title><Series>Звёзды</Series><Volume>0</Volume><Number>0A</Number></ComicInfo>`
	cases := []struct {
		name, info, series, volume, number string
		legacy                             book.Metadata
		manual                             bool
		index                              float64
	}{
		{name: "Moon Keep Vol 2 #003.cbz", info: embedded, series: "Звёзды", volume: "0", number: "0A"},
		{name: "Moon Keep Vol 2 #004.cbz", legacy: book.Metadata{Title: "Старый выпуск", Authors: []string{"Автор"}, Description: "Описание"}, series: "Moon Keep", volume: "2", number: "004", index: 4},
		{name: "Moon Keep Vol 2 #005.cbz", info: embedded, legacy: book.Metadata{Title: "Мой выпуск", Series: "Моя полка", SeriesVolume: "7", SeriesNumber: "5B"}, manual: true, series: "Моя полка", volume: "7", number: "5B"},
		{name: "Moon Keep Vol 2 #006.cbz", info: `<ComicInfo><Number>0B</Number></ComicInfo>`, series: "Moon Keep", volume: "2", number: "0B"},
		{name: "Moon Keep Vol 2 #007.cbz", legacy: book.Metadata{Title: "Старое издание", Series: "Архивная серия", SeriesVolume: "0", SeriesIndex: 3}, series: "Архивная серия", volume: "0", index: 3},
	}
	for _, tc := range cases {
		path := filepath.Join(root, tc.name)
		writeOverlayZIP(t, path, map[string]string{"001.png": page.String(), "ComicInfo.xml": tc.info})
	}
	scan := func() {
		t.Helper()
		job, err := app.ScanSource(def.ID)
		if err != nil {
			t.Fatal(err)
		}
		done, err := app.Jobs.Wait(ctx, job.ID)
		if err != nil || done.State != "completed" {
			t.Fatalf("scan: %+v %v", done, err)
		}
	}
	scan()
	legacyID := catalog.ID(def.ID, "file:Moon Keep Vol 2 #004.cbz")
	const fraction = 0.5
	for _, tc := range cases {
		if tc.legacy.Title == "" {
			continue
		}
		id := catalog.ID(def.ID, "file:"+tc.name)
		if err := app.Catalog.SetMetadata(ctx, id, tc.legacy, tc.manual); err != nil {
			t.Fatal(err)
		}
		if _, err := app.Catalog.PatchState(ctx, id, catalog.StatePatch{Position: &book.Position{Fraction: fraction}}); err != nil {
			t.Fatal(err)
		}
	}
	before, err := app.Catalog.Get(ctx, legacyID)
	if err != nil {
		t.Fatal(err)
	}
	scan()
	after, err := app.Catalog.Get(ctx, legacyID)
	if err != nil || after.UpdatedAt <= before.UpdatedAt {
		t.Fatalf("изменение не отмечено для синхронизации: %d → %d, %v", before.UpdatedAt, after.UpdatedAt, err)
	}
	scan()
	pageResult, err := app.Catalog.Search(ctx, catalog.Query{Q: "Moon Keep", Series: "Moon Keep"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range pageResult.Items {
		if row.ID == legacyID && row.UpdatedAt == after.UpdatedAt {
			found = true
		}
	}
	if !found {
		t.Fatal("повторный обход изменил запись или поиск не находит её по серии")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := catalog.ID(def.ID, "file:"+tc.name)
			if tc.info != "" {
				opened, err := app.OpenBook(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if opened.Metadata.Series != tc.series || opened.Metadata.SeriesNumber != tc.number || (tc.manual && opened.Metadata.Title != tc.legacy.Title) {
					t.Fatalf("сведения в читалке: %+v", opened.Metadata)
				}
			}
			row, err := app.Catalog.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			m := row.Metadata
			if m.Series != tc.series || m.SeriesVolume != tc.volume || m.SeriesNumber != tc.number || m.SeriesIndex != tc.index {
				t.Fatalf("сведения в каталоге: %+v", m)
			}
			if tc.legacy.Title != "" && (row.Location.Path != filepath.Join(root, tc.name) || row.State.Position.Fraction != fraction || m.Title != tc.legacy.Title || m.Description != tc.legacy.Description) {
				t.Fatalf("утрачены прежние сведения или прогресс: %+v", row)
			}
		})
	}
}
