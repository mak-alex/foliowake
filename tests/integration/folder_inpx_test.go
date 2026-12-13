package integration

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/source"
	"libreshelf/source/inpx"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeAdjacentINPXZIP(t *testing.T, path, member, body string) []byte {
	t.Helper()
	var data bytes.Buffer
	zw := zip.NewWriter(&data)
	w, err := zw.Create(member)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestFolderScanAppliesAdjacentINPXWithoutAddingSource(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	books := filepath.Join(root, "Books")
	archives := filepath.Join(books, "archives")
	if err := os.MkdirAll(archives, 0700); err != nil {
		t.Fatal(err)
	}
	writeAdjacentINPXZIP(t, filepath.Join(archives, "archive.zip"), "123.fb2", "synthetic member")
	index := filepath.Join(archives, "catalog.inpx")
	writeAdjacentINPXZIP(t, index, "archive.inp", "Автор,Анна\x04sf\x04Книга из индекса\x04Серия\x041\x04123\x0416\x04123\x040\x04fb2\x042026-12-12\x04ru\r\n")
	app := newApp(t, filepath.Join(root, "data"))
	scanSource(t, app, source.Definition{ID: "books", Kind: "files", Name: "Books", Path: books, Recursive: true, Enabled: true})
	page, err := app.Catalog.Search(ctx, catalog.Query{SourceID: "books"})
	if err != nil || page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("каталог: %+v, %v", page, err)
	}
	got := page.Items[0]
	if got.ID != catalog.ID("books", "zip:archives/archive.zip\x00123.fb2") ||
		got.Metadata.Title != "Книга из индекса" || got.Metadata.Language != "ru" || got.MetadataSource != "inpx" {
		t.Fatalf("запись: %+v", got)
	}
	for _, def := range app.SourceDefinitions() {
		if def.Kind != "opds" && def.ID != "books" {
			t.Fatalf("добавлен лишний источник: %+v", def)
		}
	}
}

func TestFolderINPXRechecksVisibleFB2AfterArchiveMemberChanges(t *testing.T) {
	checkINPXRechecksVisibleFB2AfterArchiveMemberChanges(t, false)
}

func TestStandaloneINPXRechecksVisibleFB2AfterArchiveMemberChanges(t *testing.T) {
	checkINPXRechecksVisibleFB2AfterArchiveMemberChanges(t, true)
}

func checkINPXRechecksVisibleFB2AfterArchiveMemberChanges(t *testing.T, standalone bool) {
	t.Helper()
	ctx := t.Context()
	root := t.TempDir()
	archive := filepath.Join(root, "archive.zip")
	index := filepath.Join(root, "catalog.inpx")
	loose := filepath.Join(root, "loose.txt")
	const member = "123.fb2"
	const title = "Книга из индекса"
	const annotation = "Новая аннотация из FB2"
	fb2 := func(details, binary string) string {
		return `<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0" xmlns:l="http://www.w3.org/1999/xlink">
<description><title-info><book-title>Другое название файла</book-title><lang>ru</lang>` + details + `</title-info></description>
<body><section><p>Текст книги.</p></section></body>` + binary + `</FictionBook>`
	}
	original := writeAdjacentINPXZIP(t, archive, member, fb2("", ""))
	if err := os.Chmod(archive, 0444); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(loose, []byte("Loose text."), 0444); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, t.TempDir())
	def := source.Definition{ID: "books", Kind: "files", Name: "Books", Path: root, Recursive: true, Enabled: true}
	wantOrigin, total := catalog.MetadataOriginINPX, int64(2)
	var observed *observedINPX
	var stableArchive string
	if standalone {
		def.Kind, def.Path, def.ArchiveRoot = "inpx", index, root
		wantOrigin, total = "embedded", 3
		observed = &observedINPX{provider: inpx.New()}
		app.Sources = source.NewRegistry(observed)
		stableArchive = filepath.Join(root, "stable.zip")
		writeAdjacentINPXZIP(t, stableArchive, member, fb2("", ""))
		if err := os.Chmod(stableArchive, 0444); err != nil {
			t.Fatal(err)
		}
		var data bytes.Buffer
		err := inpx.Write(ctx, &data, root, "Books", func(yield func(source.Entry) error) error {
			for _, entry := range []source.Entry{
				{LibraryID: "123", Format: "fb2", Location: source.Locator{Archive: archive, Member: member}, Metadata: book.Metadata{Title: title, Language: "ru"}},
				{LibraryID: "124", Format: "fb2", Location: source.Locator{Archive: stableArchive, Member: member}, Metadata: book.Metadata{Title: "Соседняя книга", Language: "ru"}},
				{LibraryID: "125", Format: "txt", Location: source.Locator{Path: loose}, Metadata: book.Metadata{Title: "Отдельный TXT", Language: "en"}},
			} {
				if err := yield(entry); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(index, data.Bytes(), 0444); err != nil {
			t.Fatal(err)
		}
	} else {
		writeAdjacentINPXZIP(t, index, "archive.inp",
			"Автор,Анна\x04sf\x04"+title+"\x04Серия\x041\x04123\x040\x04123\x040\x04fb2\x042026-12-12\x04ru\r\n")
	}
	scanSource(t, app, def)
	page, err := app.Catalog.Search(ctx, catalog.Query{SourceID: def.ID})
	if err != nil || page.Total != total {
		t.Fatalf("в каталоге должны быть ZIP/FB2 и отдельный TXT: %+v, %v", page, err)
	}
	var id, stableID string
	for _, record := range page.Items {
		switch record.Location.Archive {
		case archive:
			id = record.ID
		case stableArchive:
			if stableArchive != "" {
				stableID = record.ID
			}
		}
	}
	if id == "" || standalone && stableID == "" {
		t.Fatalf("отсутствуют архивные записи: %+v", page.Items)
	}
	if stableID != "" {
		job, err := app.EnrichBook(stableID)
		if err != nil {
			t.Fatal(err)
		}
		if done := awaitJob(t, app, job); done.State != "completed" {
			t.Fatal(done)
		}
	}
	get := func() catalog.Record {
		t.Helper()
		record, err := app.Catalog.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if record.Metadata.Title != title || record.Metadata.Language != "ru" {
			t.Fatalf("потерялись сведения из INPX: %+v", record)
		}
		return record
	}
	const address = "192.168.45.20:17410"
	guest := httpapi.NewLANReader(app, netip.MustParseAddrPort(address), netip.MustParsePrefix("192.168.45.0/24"), "")
	cover := func() *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/books/"+id+"/cover", nil).WithContext(ctx)
		r.Host, r.RemoteAddr = address, "192.168.45.21:60000"
		w := httptest.NewRecorder()
		guest.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("обложка: HTTP %d: %s", w.Code, w.Body)
		}
		return w
	}
	awaitEnrichment := func() catalog.Record {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			record := get()
			if record.MetadataState == "enriched" {
				return record
			}
			if time.Now().After(deadline) {
				t.Fatalf("истекло ожидание встроенных сведений: %+v", record)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	position := book.Position{Fraction: .5}
	if _, err := app.Catalog.PatchState(ctx, id, catalog.StatePatch{Position: &position}); err != nil {
		t.Fatal(err)
	}
	note, err := app.Catalog.AddAnnotation(ctx, id, catalog.Annotation{Kind: "note", Text: "Личная заметка"})
	if err != nil {
		t.Fatal(err)
	}
	if mime := cover().Header().Get("Content-Type"); mime != "image/svg+xml" {
		t.Fatalf("ожидалась временная обложка, получено %q", mime)
	}
	if record := awaitEnrichment(); record.Metadata.Description != "" || record.CoverSource != "" {
		t.Fatalf("обновление должно начинаться с книги без обложки и аннотации: %+v", record)
	}
	scanSource(t, app, def)
	if state := get().MetadataState; state != "enriched" {
		t.Fatalf("архив не изменился, повторная проверка не нужна: %s", state)
	}
	if raw, err := os.ReadFile(archive); err != nil || !bytes.Equal(raw, original) {
		t.Fatalf("проверка изменила исходный ZIP: %v", err)
	}
	if standalone {
		removed := archive + ".offline"
		if err := os.Rename(archive, removed); err != nil {
			t.Fatal(err)
		}
		scanSource(t, app, def)
		if got := get(); got.Availability != "missing" {
			t.Fatalf("отключение ZIP не отражено в каталоге: %+v", got)
		}
		if err := os.Rename(removed, archive); err != nil {
			t.Fatal(err)
		}
		scanSource(t, app, def)
		if got := get(); got.Availability != "present" || got.MetadataState != "enriched" {
			t.Fatalf("возврат неизменившегося ZIP сбросил сведения: %+v", got)
		}
		if err := os.Rename(archive, removed); err != nil {
			t.Fatal(err)
		}
		scanSource(t, app, def)
	}

	var data bytes.Buffer
	if err = png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	if !standalone {
		if err = os.Chmod(archive, 0600); err != nil {
			t.Fatal(err)
		}
	}
	replaced := writeAdjacentINPXZIP(t, archive, member, fb2(
		`<annotation><p>`+annotation+`</p></annotation><coverpage><image l:href="#cover"/></coverpage>`,
		`<binary id="cover" content-type="image/png">`+base64.StdEncoding.EncodeToString(data.Bytes())+`</binary>`))
	if err = os.Chmod(archive, 0444); err != nil {
		t.Fatal(err)
	}
	scanSource(t, app, def)
	if standalone {
		stable, err := app.Catalog.Get(ctx, stableID)
		if err != nil || stable.MetadataState != "enriched" || observed.calls.Load() != 1 {
			t.Fatalf("повторно проверен неизменный ZIP или прочитан INPX: %+v, %v; чтений %d", stable, err, observed.calls.Load())
		}
	}
	if state := cover().Header().Get("X-LibreShelf-Metadata-State"); state != "basic" {
		t.Fatalf("изменённый FB2 должен вновь проверяться при просмотре: %s", state)
	}
	got := awaitEnrichment()
	if got.Metadata.Description != annotation || got.CoverSource != "embedded" ||
		got.MetadataSource != wantOrigin || got.State.Position.Fraction != position.Fraction {
		t.Fatalf("сведения или позиция не восстановлены: %+v", got)
	}
	if gotCover := cover(); gotCover.Header().Get("Content-Type") != "image/png" || !bytes.Equal(gotCover.Body.Bytes(), data.Bytes()) {
		t.Fatal("повторная проверка не прочитала обложку из FB2")
	}
	notes, err := app.Catalog.Annotations(ctx, id, "", "")
	if err != nil || len(notes) != 1 || notes[0].ID != note.ID {
		t.Fatalf("потерялась личная заметка: %+v, %v", notes, err)
	}
	if raw, err := os.ReadFile(archive); err != nil || !bytes.Equal(raw, replaced) {
		t.Fatalf("изменён оригинал архива: %v", err)
	}
}
