package service

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/source"
)

func TestScanAppliesINPXBeforeOpeningExistingArchives(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	app, err := New(ctx, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	root := t.TempDir()
	collection := filepath.Join(root, "collection")
	zipPath := filepath.Join(collection, "volume.zip")
	writeOverlayZIP(t, zipPath, map[string]string{"1.fb2": "Первый файл"})
	def, err := app.SaveSource(source.Definition{Kind: "files", Path: root, Enabled: true, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	wait := func(id string) {
		t.Helper()
		done, err := app.Jobs.Wait(ctx, id)
		if err != nil || done.State != "completed" {
			t.Fatalf("scan: %+v %v", done, err)
		}
	}
	initial, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	wait(initial.ID)
	newTitle := "Название новой книги"
	knownTitle := "Название известной книги"
	writeOverlayZIP(t, zipPath, map[string]string{"1.fb2": "Первый файл", "2.fb2": "Второй файл"})
	writeOverlayZIP(t, filepath.Join(collection, "books.inpx"), map[string]string{
		"structure.info": "TITLE;FILE;EXT;LANG",
		"volume.inp":     knownTitle + "\x041\x04fb2\x04ru\x04\n" + newTitle + "\x042\x04fb2\x04ru\x04\n",
	})
	provider, err := app.Sources.Get("files")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	resume := make(chan struct{})
	app.Sources = source.NewRegistry(&inpxSweepGate{Provider: provider, started: started, resume: resume})
	second, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	assertIndexed := func(member, title string) {
		t.Helper()
		id := catalog.ID(def.ID, "zip:collection/volume.zip\x00"+member)
		record, err := app.Catalog.Get(ctx, id)
		if err != nil || record.Metadata.Title != title || record.MetadataSource != catalog.MetadataOriginINPX || record.Metadata.Language != "ru" {
			t.Fatalf("metadata for %s: %+v %v", member, record, err)
		}
	}
	assertIndexed("1.fb2", knownTitle)
	close(resume)
	wait(second.ID)
	assertIndexed("1.fb2", knownTitle)
	assertIndexed("2.fb2", newTitle)
}

type inpxSweepGate struct {
	source.Provider
	started chan<- struct{}
	resume  <-chan struct{}
}

func (p *inpxSweepGate) Scan(ctx context.Context, def source.Definition, yield func(source.Entry) error) error {
	close(p.started)
	select {
	case <-p.resume:
		return p.Provider.Scan(ctx, def, yield)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestOverlayINPXPreservesBookAndReaderState(t *testing.T) {
	ctx := t.Context()
	app, err := New(ctx, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	root := t.TempDir()
	nested := filepath.Join(root, "collection")
	alternate := filepath.Join(root, "alternate")
	const fb2 = `<?xml version="1.0" encoding="UTF-8"?>
<FictionBook xmlns:xlink="http://www.w3.org/1999/xlink">
<description><title-info><book-title>Название в файле</book-title><lang>ru</lang>
<annotation><p>Аннотация из книги.</p></annotation><coverpage><image xlink:href="#cover.gif"/></coverpage>
</title-info></description><body><section><p>Текст книги.</p></section></body>
<binary id="cover.gif" content-type="image/gif">R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7</binary>
</FictionBook>`
	writeOverlayZIP(t, filepath.Join(nested, "volume.zip"), map[string]string{"4242.fb2": fb2, "4243.fb2": fb2, "4244.fb2": fb2, "4245.fb2": fb2, "4246.fb2": fb2})
	writeOverlayZIP(t, filepath.Join(alternate, "volume.zip"), map[string]string{"4242.fb2": fb2})
	def, err := app.SaveSource(source.Definition{Kind: "files", Name: "Test books", Path: root, Enabled: true, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	scan := func() {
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
	get := func(dir, member string) catalog.Record {
		t.Helper()
		id := catalog.ID(def.ID, "zip:"+dir+"/volume.zip\x00"+member)
		record, err := app.Catalog.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	initial := get("collection", "4242.fb2")
	manual := get("collection", "4243.fb2")
	if initial.Metadata.Title != "4242" || initial.Metadata.Language != "und" {
		t.Fatalf("unexpected initial placeholder: %+v", initial.Metadata)
	}
	if err := app.Catalog.SetMetadata(ctx, manual.ID, book.Metadata{Title: "Ручное исправление"}, true); err != nil {
		t.Fatal(err)
	}
	profile := catalog.WithProfile(ctx, "reader")
	position := book.Position{Fraction: 0.5}
	if _, err := app.Catalog.PatchState(profile, initial.ID, catalog.StatePatch{Position: &position}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Catalog.AddAnnotation(profile, initial.ID, catalog.Annotation{Kind: "note", Text: "Сохранить"}); err != nil {
		t.Fatal(err)
	}
	shelf, err := app.Catalog.SaveCollection(profile, catalog.Collection{Name: "Работа"})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Catalog.AddToCollection(profile, shelf.ID, []string{initial.ID}); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(nested, "books.inpx")
	writeIndex := func(title string) {
		const fields = "AUTHOR;GENRE;TITLE;SERIES;SERNO;FILE;LIBID;DEL;EXT;LANG;SIZE"
		row := func(name, number, deleted, size string) string {
			return strings.Join([]string{"Лесная,Ирина:", "sf:", name, "Пример", "3", number, number, deleted, "fb2", "ru", size}, "\x04") + "\x04\n"
		}
		writeOverlayZIP(t, index, map[string]string{
			"structure.info": fields,
			"volume.inp": row(title, "4242", "0", "") + row("Чужое исправление", "4243", "0", "") +
				row("Файл из архива с отметкой DEL", "4244", "1", "") + row("Старая версия файла", "4245", "0", "1") +
				row("", "4246", "0", ""),
			"unmatched.inp": row("Другая книга", "4242", "0", ""),
		})
	}
	const title = "Настоящее название из индекса"
	writeIndex(title)
	checkOverlay := func(dry bool, changed int) {
		t.Helper()
		got, err := app.OverlayINPX(ctx, def.ID, index, "", dry)
		if err != nil || got != (INPXOverlayResult{Scanned: 6, Matched: 4, Changed: changed, Conflicts: 1, Skipped: 1, DryRun: dry}) {
			t.Fatalf("overlay: %+v %v", got, err)
		}
	}
	checkOverlay(true, 3)
	if record := get("collection", "4242.fb2"); record.Metadata.Title != initial.Metadata.Title {
		t.Fatalf("dry-run edited a record: %+v", record.Metadata)
	}
	checkOverlay(false, 3)
	checkOverlay(false, 0)
	scan()
	record := get("collection", "4242.fb2")
	if record.ID != initial.ID || record.Location != initial.Location || record.MetadataState != "basic" ||
		record.MetadataSource != catalog.MetadataOriginINPX || record.Metadata.Title != title || record.Metadata.Language != "ru" ||
		strings.Join(record.Metadata.Authors, ",") != "Лесная Ирина" || strings.Join(record.Metadata.Genres, ",") != "sf" ||
		record.Metadata.Series != "Пример" || record.Metadata.SeriesIndex != 3 {
		t.Fatalf("INPX metadata did not survive rescan: %+v", record)
	}
	if record := get("collection", "4243.fb2"); record.Metadata.Title != "Ручное исправление" || record.MetadataState != "manual" {
		t.Fatalf("manual record was changed: %+v", record)
	}
	if record := get("collection", "4244.fb2"); record.Metadata.Title != "Файл из архива с отметкой DEL" || record.IndexDeleted {
		t.Fatalf("метаданные и доступность архивного файла: %+v", record)
	}
	if record := get("collection", "4245.fb2"); record.Metadata.Title != "4245" || record.MetadataSource != "catalog" {
		t.Fatalf("применены сведения к записи с другим размером файла: %+v", record)
	}
	if record := get("alternate", "4242.fb2"); record.Metadata.Title != "4242" {
		t.Fatalf("different physical archive was edited: %+v", record)
	}
	page, err := app.Catalog.Search(profile, catalog.Query{Q: title, SourceID: def.ID})
	if err != nil || page.Total != 1 || page.Items[0].ID != initial.ID || page.Items[0].State.Position.Fraction != position.Fraction {
		t.Fatalf("search or reading state: %+v %v", page, err)
	}
	notes, err := app.Catalog.Annotations(profile, initial.ID, "note", "")
	if err != nil || len(notes) != 1 || notes[0].Text != "Сохранить" {
		t.Fatalf("notes: %+v %v", notes, err)
	}
	members, err := app.Catalog.CollectionMembers(profile)
	if err != nil || strings.Join(members[shelf.ID], ",") != initial.ID {
		t.Fatalf("collection: %+v %v", members, err)
	}
	job, err := app.EnrichArchives(def.ID, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	done, err := app.Jobs.Wait(ctx, job.ID)
	if err != nil || done.State != "completed" {
		t.Fatalf("embedding: %+v %v", done, err)
	}
	if record := get("collection", "4246.fb2"); record.Metadata.Title != "Название в файле" || record.MetadataSource != catalog.MetadataOriginINPX {
		t.Fatalf("название из FB2 не дополнило INPX: %+v", record)
	}
	const updatedTitle = "Уточнённое название из индекса"
	writeIndex(updatedTitle)
	checkOverlay(false, 1)
	updated := get("collection", "4242.fb2")
	if updated.Metadata.Title != updatedTitle || updated.Metadata.Description != "Аннотация из книги." ||
		updated.CoverSource != "embedded" || updated.CoverPath == "" || updated.MetadataState != "enriched" {
		t.Fatalf("index update lost embedded fields: %+v", updated)
	}
	if _, err := os.Stat(updated.CoverPath); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := app.OverlayINPX(cancelled, def.ID, index, "", false); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestOverlayINPXValidatesWholeIndexAndSkipsConflictingRows(t *testing.T) {
	ctx := t.Context()
	dataDir := t.TempDir()
	app, err := New(ctx, Options{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	root := t.TempDir()
	books := make(map[string]string)
	var rows strings.Builder
	for n := 1; n <= 130; n++ {
		books[fmt.Sprintf("%d.fb2", n)] = "<FictionBook/>"
		fmt.Fprintf(&rows, "Книга %d\x04%d\x04fb2\x04\x04\n", n, n)
	}
	writeOverlayZIP(t, filepath.Join(root, "volume.zip"), books)
	def, err := app.SaveSource(source.Definition{Kind: "files", Path: root, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	job, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := app.Jobs.Wait(ctx, job.ID); err != nil || done.State != "completed" {
		t.Fatalf("обход: %+v %v", done, err)
	}
	get := func(member string) string {
		t.Helper()
		entry, err := app.Catalog.Get(ctx, catalog.ID(def.ID, "zip:volume.zip\x00"+member+".fb2"))
		if err != nil {
			t.Fatal(err)
		}
		return entry.Metadata.Title
	}
	index := filepath.Join(root, "books.inpx")
	writeIndex := func(tail string) {
		t.Helper()
		writeOverlayZIP(t, index, map[string]string{"structure.info": "TITLE;FILE;EXT;SIZE", "volume.inp": rows.String() + tail})
	}
	writeIndex("Некорректная строка\x04131\x04fb2\x04не число\x04\n")
	if _, err := app.OverlayINPX(ctx, def.ID, index, "", false); err == nil || get("2") != "2" {
		t.Fatalf("частично применён повреждённый индекс: %v", err)
	}
	writeIndex("Противоречивое название\x041\x04fb2\x04\x04\nКнига 2\x042\x04fb2\x04\x04\n")
	_, err = app.overlayINPX(ctx, def.ID, index, "", false, func(processed, total int) error {
		if total == 0 {
			return nil
		}
		if processed != 0 || total != 129 {
			t.Fatalf("первая отметка применения: %d из %d", processed, total)
		}
		return context.Canceled
	})
	if !errors.Is(err, context.Canceled) || get("2") != "2" {
		t.Fatalf("книга изменилась до контрольной точки: %v", err)
	}
	want := INPXOverlayResult{Scanned: 132, Matched: 129, Changed: 129, Conflicts: 1, Duplicates: 2, DryRun: true}
	if got, err := app.OverlayINPX(ctx, def.ID, index, "", true); err != nil || got != want || get("2") != "2" {
		t.Fatalf("предпросмотр: %+v %v", got, err)
	}
	profile := catalog.WithProfile(ctx, "reader")
	sourceKey := "zip:volume.zip\x00130.fb2"
	bookID := catalog.ID(def.ID, sourceKey)
	if _, err := app.Catalog.PatchState(profile, bookID, catalog.StatePatch{Position: &book.Position{Fraction: .42}}); err != nil {
		t.Fatal(err)
	}
	partial, err := app.overlayINPX(ctx, def.ID, index, "", false, func(processed, total int) error {
		if total != 0 && processed >= 128 {
			return context.Canceled
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) || partial.Changed != 128 || get("2") != "Книга 2" || get("130") != "130" {
		t.Fatalf("отмена после сохранения первой порции: %+v %v", partial, err)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(ctx, Options{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	app = restarted
	if get("2") != "Книга 2" || get("130") != "130" {
		t.Fatal("после перезапуска потеряна граница сохранённой порции")
	}
	want.DryRun, want.Changed = false, 1
	if got, err := app.OverlayINPX(ctx, def.ID, index, "", false); err != nil || got != want {
		t.Fatalf("повторное применение: %+v %v", got, err)
	}
	want.Changed = 0
	if got, err := app.OverlayINPX(ctx, def.ID, index, "", false); err != nil || got != want {
		t.Fatalf("повторное применение изменило каталог: %+v %v", got, err)
	}
	if get("1") != "1" || get("2") != "Книга 2" {
		t.Fatal("неправильно применены повторные строки")
	}
	page, err := app.Catalog.Search(profile, catalog.Query{SourceID: def.ID, Q: "Книга 130"})
	if err != nil || page.Total != 1 || page.Items[0].ID != bookID || page.Items[0].SourceID != def.ID ||
		page.Items[0].Location.Member != "130.fb2" || page.Items[0].State.Position.Fraction != .42 {
		t.Fatalf("после восстановления изменились ключ книги или позиция: %+v %v", page, err)
	}
}

func writeOverlayZIP(t *testing.T, filename string, members map[string]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	archive := zip.NewWriter(file)
	for name, value := range members {
		member, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := member.Write([]byte(value)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
}
