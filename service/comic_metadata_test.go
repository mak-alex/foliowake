package service

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/jobs"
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

func TestComicSourcePreviewLeavesManualAndComicInfoIntact(t *testing.T) {
	ctx := t.Context()
	app, err := New(ctx, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	root := filepath.Join(t.TempDir(), "Лунный порт")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	var page bytes.Buffer
	if err := png.Encode(&page, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	const manual = "Лунный порт 02-03.cbz"
	const embedded = "Лунный порт #04-05.cbz"
	const review = "Подсерия #06 и #07.cbr"
	writeOverlayZIP(t, filepath.Join(root, manual), map[string]string{"1.png": page.String()})
	writeOverlayZIP(t, filepath.Join(root, embedded), map[string]string{
		"1.png": page.String(), "ComicInfo.xml": "<ComicInfo><Series>Лунный порт</Series><Volume>0</Volume><Number>04A</Number></ComicInfo>",
	})
	writeOverlayZIP(t, filepath.Join(root, "сборник.zip"), map[string]string{review: "проверяется только имя элемента"})

	def := source.Definition{Kind: "files", Path: root, Recursive: true, Enabled: true}
	first, err := app.PreviewSource(ctx, def)
	if err != nil || !first.CanSave || first.ComicAmbiguityCount != 3 || len(first.ComicAmbiguities) != 3 {
		t.Fatalf("неоднозначные имена нового источника: %+v, %v", first, err)
	}
	for _, row := range first.ComicAmbiguities {
		if row.BookID != "" {
			t.Fatalf("в предпросмотре нового источника есть идентификатор книги: %+v", row)
		}
	}
	def, err = app.SaveSource(def)
	if err != nil {
		t.Fatal(err)
	}
	job, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := app.Jobs.Wait(ctx, job.ID); err != nil || done.State != "completed" {
		t.Fatalf("обход источника: %+v, %v", done, err)
	}
	manualID := catalog.ID(def.ID, "file:"+manual)
	if err := app.Catalog.SetMetadata(ctx, manualID, book.Metadata{Title: "Выбранный выпуск", Series: "Подсерия", SeriesVolume: "3", SeriesNumber: "03"}, true); err != nil {
		t.Fatal(err)
	}
	embeddedID := catalog.ID(def.ID, "file:"+embedded)
	if _, err := app.OpenBook(ctx, embeddedID); err != nil {
		t.Fatal(err)
	}
	id := catalog.ID(def.ID, "zip:сборник.zip\x00"+review)
	next, err := app.PreviewSource(ctx, def)
	if err != nil || !next.CanSave || next.ComicAmbiguityCount != 2 || len(next.ComicAmbiguities) != 2 {
		t.Fatalf("предпросмотр записей с подтверждёнными сведениями: %+v, %v", next, err)
	}
	for _, row := range next.ComicAmbiguities {
		switch row.BookID {
		case embeddedID:
			if row.File != embedded || row.Reason != book.ComicIssueRange {
				t.Fatalf("неверная запись из ComicInfo: %+v", row)
			}
		case id:
			if row.Archive != "сборник.zip" || row.File != review || row.Reason != book.ComicMultipleIssues {
				t.Fatalf("неверная запись для ручной правки: %+v", row)
			}
		default:
			t.Fatalf("неожиданная запись: %+v", row)
		}
	}
	for id, issue := range map[string]string{manualID: "03", embeddedID: "04A", id: ""} {
		record, err := app.Catalog.Get(ctx, id)
		if err != nil || record.Metadata.SeriesNumber != issue {
			t.Fatalf("предпросмотр изменил сведения: %+v, %v", record, err)
		}
	}
	moved := filepath.Join(t.TempDir(), "Лунный порт")
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	def.Path = moved
	relocated, err := app.PreviewSource(ctx, def)
	if err != nil || !relocated.CanSave || len(relocated.ComicAmbiguities) != 2 {
		t.Fatalf("для предлагаемого пути доступна ручная правка: %+v, %v", relocated, err)
	}
	for _, row := range relocated.ComicAmbiguities {
		if row.BookID != "" {
			t.Fatalf("предлагаемый путь ссылается на старую запись: %+v", row)
		}
	}

	for i := range sourcePreviewComics + 2 {
		filename := filepath.Join(moved, fmt.Sprintf("Лунный порт #00-%02d.cbz", i+1))
		writeOverlayZIP(t, filename, map[string]string{"1.png": page.String()})
	}
	bounded, err := app.PreviewSource(ctx, source.Definition{Kind: "files", Path: moved})
	if err != nil || bounded.ComicAmbiguityCount != sourcePreviewComics+5 || len(bounded.ComicAmbiguities) != sourcePreviewComics {
		t.Fatalf("нарушен предел предпросмотра: %+v, %v", bounded, err)
	}
}

func TestConfirmedComicAliasRescanPreservesIdentitiesAndPreferredMetadata(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	app, err := New(ctx, Options{DataDir: filepath.Join(dir, "profile")})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	root := filepath.Join(dir, "comics")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	def, err := app.SaveSource(source.Definition{Kind: "files", Path: root, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	for _, volume := range []struct{ title, info string }{
		{"Звёздная стража 002", ""},
		{"Звёздная стража #006", "<ComicInfo><Series>Другая подсерия</Series><Volume>0</Volume><Number>06</Number></ComicInfo>"},
		{"Звёздная стража #007", ""},
	} {
		writeOverlayZIP(t, filepath.Join(root, volume.title+".cbz"), map[string]string{"1.png": imageData.String(), "ComicInfo.xml": volume.info})
	}
	verifyScan := func(job jobs.Snapshot, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if result, err := app.Jobs.Wait(ctx, job.ID); err != nil || result.State != "completed" {
			t.Fatalf("обход источника: %+v, %v", result, err)
		}
	}
	verifyScan(app.ScanSource(def.ID))
	firstID := catalog.ID(def.ID, "file:Звёздная стража 002.cbz")
	if _, err := app.OpenBook(ctx, firstID); err != nil {
		t.Fatal(err)
	}
	firstBefore, err := app.Catalog.Get(ctx, firstID)
	if err != nil || firstBefore.MetadataSource != "embedded" || firstBefore.MetadataState != "enriched" ||
		firstBefore.Metadata.Series != "" || firstBefore.Metadata.SeriesNumber != "" {
		t.Fatalf("обложка из файла без сведений о серии: %+v, %v", firstBefore, err)
	}
	if _, err := app.Catalog.PatchState(ctx, firstID, catalog.StatePatch{Position: &book.Position{Page: 1, Fraction: 0.4}}); err != nil {
		t.Fatal(err)
	}
	embeddedID := catalog.ID(def.ID, "file:Звёздная стража #006.cbz")
	if _, err := app.OpenBook(ctx, embeddedID); err != nil {
		t.Fatal(err)
	}
	manualID := catalog.ID(def.ID, "file:Звёздная стража #007.cbz")
	if err := app.Catalog.SetMetadata(ctx, manualID, book.Metadata{Title: "Моя запись", Series: "Моя серия", SeriesNumber: "7"}, true); err != nil {
		t.Fatal(err)
	}
	def.ComicSeriesAliases = []book.ComicSeriesAlias{{Variant: "Звёздная стража", Series: "Star Guard"}}
	if _, err := app.SaveSource(def); err != nil {
		t.Fatal(err)
	}
	def.ComicSeriesAliases = nil
	if saved, err := app.SaveSource(def); err != nil || len(saved.ComicSeriesAliases) != 1 {
		t.Fatalf("повторная регистрация источника потеряла подтверждённый вариант: %+v, %v", saved, err)
	}
	settings := app.Config()
	settings.Sources[0].ComicSeriesAliases = nil
	if err := app.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if saved, err := app.FindSource(def.ID); err != nil || len(saved.ComicSeriesAliases) != 1 {
		t.Fatalf("общие настройки потеряли подтверждённый вариант: %+v, %v", saved, err)
	}
	moved := filepath.Join(dir, "renamed")
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	rebound, err := app.RebindSource(ctx, def.ID, moved, "")
	if err != nil || rebound.Job == nil {
		t.Fatalf("перепривязка источника: %+v, %v", rebound, err)
	}
	verifyScan(*rebound.Job, nil)
	result, err := app.Catalog.Search(ctx, catalog.Query{Q: "Звёздная стража #2"})
	if err != nil || result.Total != 1 || len(result.Items) != 1 {
		t.Fatalf("подтверждённый вариант названия: %+v, %v", result, err)
	}
	first := result.Items[0]
	if first.ID != firstID || first.Metadata.Series != "Star Guard" || first.Metadata.SeriesNumber != "002" || first.State.Position.Fraction != 0.4 ||
		first.Location.Path != filepath.Join(moved, "Звёздная стража 002.cbz") || len(first.SeriesAliases) != 1 ||
		first.MetadataSource != firstBefore.MetadataSource || first.CoverSource != firstBefore.CoverSource {
		t.Fatalf("изменены идентификатор или прогресс выпуска: %+v", first)
	}
	for id, want := range map[string]string{manualID: "Моя серия", embeddedID: "Другая подсерия"} {
		record, err := app.Catalog.Get(ctx, id)
		if err != nil || record.Metadata.Series != want || len(record.SeriesAliases) != 0 {
			t.Fatalf("вариант названия заменил подтверждённые сведения: %+v, %v", record, err)
		}
	}
}
