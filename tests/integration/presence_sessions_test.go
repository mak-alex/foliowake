package integration

import (
	"archive/zip"
	"bytes"
	"context"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/httpapi"
	"libreshelf/service"
	"libreshelf/source"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestFilesScanReconcilesMissingPublications(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	folder := filepath.Join(root, "books")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(folder, "nested")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(nested, "nested.txt"), filepath.Join(folder, "older.md")} {
		if err := os.WriteFile(path, []byte("Книга за границей изменённой области обхода"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	loose := filepath.Join(folder, "loose.txt")
	writeArchive := func(names ...string) {
		t.Helper()
		var data bytes.Buffer
		archive := zip.NewWriter(&data)
		for _, name := range names {
			entry, err := archive.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = entry.Write([]byte(name)); err != nil {
				t.Fatal(err)
			}
		}
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "books.zip"), data.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeLoose := func() {
		t.Helper()
		if err := os.WriteFile(loose, []byte("Отдельная книга"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeLoose()
	writeArchive("keep.txt", "remove.txt")
	dataDir := filepath.Join(root, "data")
	app := newApp(t, dataDir)
	def := source.Definition{ID: "files", Kind: "files", Path: folder, Enabled: true, Recursive: true}
	scanSource(t, app, def)
	page, err := app.Catalog.Search(ctx, catalog.Query{Availability: "present"})
	if err != nil || page.Total != 5 {
		t.Fatalf("первичный каталог: %+v, %v", page, err)
	}
	var affected []string
	for _, record := range page.Items {
		if record.Location.Path == loose || record.Location.Member == "remove.txt" {
			affected = append(affected, record.ID)
		}
	}
	if len(affected) != 2 {
		t.Fatalf("импортированные книги: %v", affected)
	}
	favorite := true
	position := book.Position{Chapter: 1, Fraction: 0.4}
	for _, id := range affected {
		if _, err := app.Catalog.PatchState(ctx, id, catalog.StatePatch{Favorite: &favorite, Position: &position}); err != nil {
			t.Fatal(err)
		}
		if _, err := app.Catalog.AddAnnotation(ctx, id, catalog.Annotation{Kind: "note", Text: "Сохранить после сверки"}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(availability string, indexPresent bool, presentTotal int64) {
		t.Helper()
		page, err := app.Catalog.Search(ctx, catalog.Query{Availability: "present"})
		if err != nil || page.Total != presentTotal {
			t.Errorf("число доступных книг: %d, требуется %d, ошибка %v", page.Total, presentTotal, err)
		}
		for _, id := range affected {
			record, err := app.Catalog.Get(ctx, id)
			if err != nil || record.Availability != availability || record.IndexPresent != indexPresent || record.IndexDeleted || !record.State.Favorite || record.State.Position != position {
				t.Errorf("состояние книги %s после сверки: %+v, %v", id, record, err)
			}
			notes, err := app.Catalog.Annotations(ctx, id, "note", "")
			if err != nil || len(notes) != 1 || notes[0].Text != "Сохранить после сверки" {
				t.Errorf("состояние заметки книги %s: %+v, %v", id, notes, err)
			}
		}
	}
	if err := os.Remove(loose); err != nil {
		t.Fatal(err)
	}
	writeArchive("keep.txt")
	narrow := def
	narrow.Recursive = false
	narrow.Extensions = []string{"txt"}
	scanSource(t, app, narrow)
	check("missing", false, 3)
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	app = newApp(t, dataDir)
	check("missing", false, 3)
	writeLoose()
	writeArchive("keep.txt", "remove.txt")
	scanSource(t, app, def)
	check("present", true, 5)
	if err := os.Rename(folder, folder+"-offline"); err != nil {
		t.Fatal(err)
	}
	job, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done := awaitJob(t, app, job); done.State != "failed" || app.SourceHealth(def.ID) != "offline" {
		t.Fatalf("состояние отключённого источника: %+v", done)
	}
	check("present", true, 5)
}

func TestHTTPReaderSessionsKeepIndependentLifetimes(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "books")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first.txt", "copy.txt", "different.txt"} {
		text := "Одинаковое содержание в двух книгах."
		if name == "different.txt" {
			text = "Другое содержание."
		}
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dataDir := filepath.Join(root, "data")
	settings, err := config.Open(filepath.Join(dataDir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Update(func(c *config.Config) error {
		c.Storage.MaxOpenDocuments = 1
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, dataDir)
	scanSource(t, app, source.Definition{ID: "files", Kind: "files", Path: folder, Enabled: true})
	handler := httpapi.New(app)
	open := func(name string) service.ReadingSession {
		t.Helper()
		id := catalog.ID("files", "file:"+name)
		var value service.ReadingSession
		decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/books/"+id+"/open", nil), &value)
		return value
	}
	first, second, copy := open("first.txt"), open("first.txt"), open("copy.txt")
	if first.BookID != second.BookID || first.BookID == copy.BookID || first.ContentID == "" || first.ContentID != copy.ContentID {
		t.Fatal("подготовка двух записей с одинаковым содержимым нарушена")
	}
	if first.ID == second.ID || first.ID == copy.ID || second.ID == copy.ID {
		t.Errorf("независимые открытия разделяют идентификатор: %s, %s, %s", first.ID, second.ID, copy.ID)
	}
	initial, err := app.Reader.Get(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, session := range []service.ReadingSession{first, second, copy} {
		if result := apiRequest(t, handler, http.MethodGet, "/api/v1/reader/"+session.ID+"/chapters/0", nil); result.Code != http.StatusOK {
			t.Fatalf("сессия одного документа вытеснена: %d %s", result.Code, result.Body.String())
		}
		shared, err := app.Reader.Get(session.ID)
		if err != nil || shared.Document != initial.Document {
			t.Fatalf("сессия повторно разобрала тот же документ: %v", err)
		}
	}
	if result := apiRequest(t, handler, http.MethodDelete, "/api/v1/reader/"+first.ID, nil); result.Code != http.StatusOK {
		t.Fatalf("закрытие первой сессии: %d %s", result.Code, result.Body.String())
	}
	for _, session := range []service.ReadingSession{second, copy} {
		var chapter book.Chapter
		decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/reader/"+session.ID+"/chapters/0", nil), &chapter)
		if len(chapter.Blocks) != 1 || chapter.Blocks[0].Text != "Одинаковое содержание в двух книгах." {
			t.Fatalf("другая сессия потеряла содержание: %+v", chapter)
		}
	}
	different := open("different.txt")
	if result := apiRequest(t, handler, http.MethodGet, "/api/v1/reader/"+different.ID+"/chapters/0", nil); result.Code != http.StatusOK {
		t.Fatalf("новый документ не открылся: %d %s", result.Code, result.Body.String())
	}
	for _, session := range []service.ReadingSession{second, copy} {
		if result := apiRequest(t, handler, http.MethodGet, "/api/v1/reader/"+session.ID+"/chapters/0", nil); result.Code == http.StatusOK {
			t.Fatalf("сессия старого документа %s удерживается сверх квоты", session.ID)
		}
	}
}
