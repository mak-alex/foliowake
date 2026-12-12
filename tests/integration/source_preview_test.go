package integration

import (
	"archive/zip"
	"context"
	"fmt"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/jobs"
	"libreshelf/source"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
)

type sourcePreviewResponse struct {
	Definition      source.Definition `json:"definition"`
	Type            string            `json:"type"`
	INPXCandidates  []string          `json:"inpx_candidates"`
	Sampled         int               `json:"sampled"`
	Limited         bool              `json:"limited"`
	ArchivesPresent int               `json:"archives_present"`
	ArchivesMissing int               `json:"archives_missing"`
	Checked         int               `json:"checked"`
	Matched         int               `json:"matched"`
	Conflicts       int               `json:"conflicts"`
	CanSave         bool              `json:"can_save"`
	Warnings        []string          `json:"warnings"`
}

func TestSourcePreviewDetectsLocalFormatsWithoutSaving(t *testing.T) {
	root := t.TempDir()
	index := filepath.Join(root, "catalog.inpx")
	makeINPX(t, index, 1)
	if err := os.WriteFile(filepath.Join(root, "._catalog.inpx"), []byte{0, 5, 22, 7}, 0600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(root, "books.zip")
	file, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	entry, err := writer.Create("1.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("Текст из архива")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, filepath.Join(root, "data"))
	handler := httpapi.New(app)
	preview := func(def source.Definition) sourcePreviewResponse {
		t.Helper()
		var value sourcePreviewResponse
		decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/sources/preview", def), &value)
		return value
	}
	indexPreview := preview(source.Definition{Kind: "auto", Path: root})
	if !indexPreview.CanSave || indexPreview.Type != "inpx" || indexPreview.Definition.Kind != "inpx" || indexPreview.Definition.Path != index || indexPreview.Sampled != 1 || indexPreview.ArchivesPresent != 1 || indexPreview.ArchivesMissing != 0 {
		t.Fatalf("обнаружение INPX в папке: %+v", indexPreview)
	}
	archivePreview := preview(source.Definition{Kind: "auto", Path: archive})
	if !archivePreview.CanSave || archivePreview.Type != "zip" || archivePreview.Definition.Kind != "files" || archivePreview.Sampled != 1 || archivePreview.ArchivesPresent != 1 {
		t.Fatalf("предпросмотр ZIP: %+v", archivePreview)
	}
	makeINPX(t, filepath.Join(root, "other.inpx"), 1)
	ambiguous := preview(source.Definition{Kind: "auto", Path: root})
	if ambiguous.CanSave || len(ambiguous.INPXCandidates) != 2 || len(ambiguous.Warnings) == 0 {
		t.Fatalf("неоднозначный выбор INPX: %+v", ambiguous)
	}
	folder := filepath.Join(root, "books")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 180 {
		if err := os.WriteFile(filepath.Join(folder, fmt.Sprintf("%d.txt", i)), []byte("Текст"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	bounded := preview(source.Definition{Kind: "files", Path: folder})
	if !bounded.CanSave || bounded.Type != "directory" || !bounded.Limited || bounded.Sampled < 1 || bounded.Sampled >= 180 {
		t.Fatalf("неограниченная выборка предпросмотра: %+v", bounded)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer server.Close()
	remote := preview(source.Definition{Kind: "opds", URL: server.URL})
	if !remote.CanSave || remote.Type != "opds" || len(remote.Warnings) == 0 || requests.Load() != 0 {
		t.Fatalf("предпросмотр OPDS выполнил сетевое чтение: %+v, запросов: %d", remote, requests.Load())
	}
	if len(app.Config().Sources) != 0 || len(app.Jobs.List()) != 0 {
		t.Fatal("предпросмотр изменил настройки или запустил задачу")
	}
}

func TestSourcePreviewRebindPreservesBookAndRejectsMismatch(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	oldPath := filepath.Join(root, "old")
	badPath := filepath.Join(root, "different")
	for path, text := range map[string]string{oldPath: "Настоящая книга", badPath: "Другой текст с заметно отличающимся размером"} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "book.txt"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dataDir := filepath.Join(root, "data")
	app := newApp(t, dataDir)
	def := source.Definition{Kind: "files", ID: "moved", Name: "Исходная коллекция", Enabled: true, Recursive: true, Path: oldPath}
	scanSource(t, app, def)
	id := catalog.ID(def.ID, "file:book.txt")
	position := book.Position{Chapter: 1, Block: 2, Fraction: .5}
	if _, err := app.Catalog.PatchState(ctx, id, catalog.StatePatch{Position: &position}); err != nil {
		t.Fatal(err)
	}
	note, err := app.Catalog.AddAnnotation(ctx, id, catalog.Annotation{Kind: "note", Text: "Запись остаётся у книги"})
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(app)
	newPath := filepath.Join(root, "moved")
	if err := os.Rename(oldPath, newPath); err != nil {
		t.Fatal(err)
	}
	var mismatch sourcePreviewResponse
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/sources/preview", source.Definition{ID: def.ID, Path: badPath}), &mismatch)
	if mismatch.CanSave || mismatch.Checked != 1 || mismatch.Matched != 0 || mismatch.Conflicts != 1 || len(mismatch.Warnings) == 0 {
		t.Fatalf("предпросмотр подтвердил другой ресурс: %+v", mismatch)
	}
	url := "/api/v1/sources/" + def.ID + "/rebind"
	if result := apiRequest(t, handler, http.MethodPost, url, map[string]string{"path": badPath}); result.Code != http.StatusBadRequest {
		t.Fatalf("перепривязка приняла другой ресурс: HTTP %d, %s", result.Code, result.Body.String())
	}
	if current, err := app.FindSource(def.ID); err != nil || current.Path != oldPath {
		t.Fatalf("отказ изменил настройки источника: %+v, %v", current, err)
	}
	var matched sourcePreviewResponse
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/sources/preview", source.Definition{ID: def.ID, Path: newPath}), &matched)
	if !matched.CanSave || matched.Matched != 1 || matched.Definition.ID != def.ID || matched.Definition.Name != def.Name || !matched.Definition.Recursive {
		t.Fatalf("предпросмотр перенесённого источника: %+v", matched)
	}
	var changed struct {
		Source source.Definition `json:"source"`
		Job    jobs.Snapshot     `json:"job"`
	}
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, url, map[string]string{"path": newPath}), &changed)
	if changed.Source.ID != def.ID || changed.Source.Path != newPath || changed.Job.SourceID != def.ID {
		t.Fatalf("перепривязка создала другой источник: %+v", changed)
	}
	if done := awaitJob(t, app, changed.Job); done.State != "completed" {
		t.Fatal(done)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	app = newApp(t, dataDir)
	book, err := app.Catalog.Get(ctx, id)
	if err != nil || book.Location.Path != filepath.Join(newPath, "book.txt") || !book.IndexPresent || book.State.Position != position {
		t.Fatalf("перепривязка потеряла книгу или позицию: %+v, %v", book, err)
	}
	stored, err := app.Catalog.GetAnnotation(ctx, note.ID)
	if err != nil || stored.BookID != id || stored.Text != note.Text {
		t.Fatalf("перепривязка потеряла заметку: %+v, %v", stored, err)
	}
}

func TestSourcePreviewINPXRebindChecksMemberAndArchiveRoot(t *testing.T) {
	root := t.TempDir()
	index := filepath.Join(root, "catalog.inpx")
	makeINPX(t, index, 1)
	old, bad := filepath.Join(root, "old"), filepath.Join(root, "wrong")
	for folder, member := range map[string]string{old: "1.txt", bad: "unrelated.txt"} {
		if err := os.Mkdir(folder, 0700); err != nil {
			t.Fatal(err)
		}
		file, err := os.Create(filepath.Join(folder, "books.zip"))
		if err != nil {
			t.Fatal(err)
		}
		archive := zip.NewWriter(file)
		entry, err := archive.Create(member)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte("Book text 12")); err != nil {
			t.Fatal(err)
		}
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	app := newApp(t, filepath.Join(root, "data"))
	def := source.Definition{Kind: "inpx", ID: "indexed", Enabled: true, Path: index, ArchiveRoot: old}
	scanSource(t, app, def)
	handler := httpapi.New(app)
	ctx := context.Background()
	page, err := app.Catalog.Search(ctx, catalog.Query{SourceID: def.ID, Availability: "present"})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("исходная книга INPX: %+v, %v", page, err)
	}
	moved := filepath.Join(root, "moved")
	if err := os.Rename(old, moved); err != nil {
		t.Fatal(err)
	}
	preview := func(folder string) sourcePreviewResponse {
		t.Helper()
		var value sourcePreviewResponse
		decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/sources/preview", source.Definition{ID: def.ID, ArchiveRoot: folder}), &value)
		return value
	}
	if p := preview(bad); p.CanSave || p.ArchivesPresent != 1 || p.Matched != 0 {
		t.Fatalf("совпадение названия ZIP скрывает отсутствие нужного члена: %+v", p)
	}
	if runtime.GOOS != "windows" {
		redirected := filepath.Join(root, "redirected")
		if err := os.Mkdir(redirected, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(moved, "books.zip"), filepath.Join(redirected, "books.zip")); err != nil {
			t.Fatal(err)
		}
		if p := preview(redirected); p.CanSave || p.ArchivesMissing != 1 {
			t.Fatalf("предпросмотр принял архив за пределами корня: %+v", p)
		}
	}
	if p := preview(moved); !p.CanSave || p.Matched != 1 {
		t.Fatalf("предпросмотр не подтвердил перенесённый архив: %+v", p)
	}
	var rebound struct {
		Job jobs.Snapshot `json:"job"`
	}
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/sources/"+def.ID+"/rebind", map[string]string{"archive_root": moved}), &rebound)
	if done := awaitJob(t, app, rebound.Job); done.State != "completed" {
		t.Fatal(done)
	}
	current, err := app.Catalog.Get(ctx, page.Items[0].ID)
	if err != nil || current.Location.Archive != filepath.Join(moved, "books.zip") || current.Availability != "present" {
		t.Fatalf("книга не сохранила идентификатор после переноса ZIP: %+v, %v", current, err)
	}
}
