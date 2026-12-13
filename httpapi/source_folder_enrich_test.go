package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/jobs"
	"libreshelf/service"
	"libreshelf/source"
	"libreshelf/source/inpx"
)

func TestOwnerEnrichesOnlyConfiguredFolderFromOriginalArchives(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	data, library := t.TempDir(), t.TempDir()
	const folder = "Первая подборка"
	root := filepath.Join(library, folder)
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	app, err := service.New(ctx, service.Options{DataDir: data})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	const fb2 = `<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><description><title-info><genre>sf</genre><author><first-name>Ирина</first-name><last-name>Лесная</last-name></author><book-title>Встроенная книга</book-title><annotation><p>Текст аннотации.</p></annotation><lang>ru</lang></title-info></description><body><section><p>Страница книги.</p></section></body></FictionBook>`
	const comicInfo = `<ComicInfo><Title>Встроенный выпуск</Title><Series>Обсерватория</Series><Volume>2</Volume><Number>17</Number></ComicInfo>`
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+XQ4cAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	originals := map[string][]byte{}
	writeArchive := func(filename string, members map[string][]byte) {
		t.Helper()
		var data bytes.Buffer
		archive := zip.NewWriter(&data)
		for name, body := range members {
			out, err := archive.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := out.Write(body); err != nil {
				t.Fatal(err)
			}
		}
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
		originals[filename] = data.Bytes()
		if err := os.WriteFile(filename, data.Bytes(), 0400); err != nil {
			t.Fatal(err)
		}
	}
	bookArchive := filepath.Join(root, "books.zip")
	comicArchive := filepath.Join(root, "Test #002.cbz")
	manualArchive := filepath.Join(root, "Manual #003.cbz")
	siblingArchive := filepath.Join(library, "Sibling #004.cbz")
	writeArchive(bookArchive, map[string][]byte{"indexed.fb2": []byte(fb2)})
	comicMembers := map[string][]byte{"ComicInfo.xml": []byte(comicInfo), "1.png": png}
	for _, filename := range []string{comicArchive, manualArchive, siblingArchive} {
		writeArchive(filename, comicMembers)
	}
	def, err := app.SaveSource(source.Definition{Kind: "files", Path: library, Enabled: true, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	wait := func(jobID string, state string) jobs.Snapshot {
		t.Helper()
		job, err := app.Jobs.Wait(ctx, jobID)
		if err != nil || job.State != state {
			t.Fatalf("задача %s не перешла в %s: %+v %v", jobID, state, job, err)
		}
		return job
	}
	scan, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	wait(scan.ID, "completed")
	if err := app.SetSourceINPXWithFolders(ctx, def.ID, false, []string{folder}); err != nil {
		t.Fatal(err)
	}
	list, err := app.Catalog.Search(ctx, catalog.Query{SourceID: def.ID})
	if err != nil || len(list.Items) != 4 {
		t.Fatalf("первичный обход: %+v %v", list, err)
	}
	ids := map[string]string{}
	for _, item := range list.Items {
		if item.MetadataState != "basic" {
			t.Fatalf("запись уже обработана до запуска задачи: %+v", item)
		}
		path := item.Location.Path
		if item.Location.Archive != "" {
			path = item.Location.Archive
		}
		ids[path] = item.ID
	}
	if err := app.Catalog.SetMetadata(ctx, ids[manualArchive], book.Metadata{Title: "Ручное название"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Catalog.PatchState(ctx, ids[comicArchive], catalog.StatePatch{Position: &book.Position{Page: 1, Fraction: .5}}); err != nil {
		t.Fatal(err)
	}
	ctxOwner := "folder-inpx-owner-authorization-test"
	secure := NewMobile(app, ctxOwner)
	device, err := app.Catalog.ConnectDevice(ctx, base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	basePath := "/api/v1/sources/" + def.ID + "/inpx"
	folderID := source.StableKey(folder)
	path := basePath + "/folders/" + folderID + "/enrich"
	request := func(method, path, token string, status int) []byte {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, method, "https://example.test"+path, nil)
		req.RemoteAddr = "192.168.45.11:40118"
		req.Header.Set("X-LibreShelf-Client", "web")
		req.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		secure.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s %s: HTTP %d, ожидалось %d: %s", method, path, response.Code, status, response.Body)
		}
		return response.Body.Bytes()
	}
	request(http.MethodGet, basePath+"?counts=all", device.Token, http.StatusForbidden)
	request(http.MethodGet, basePath+"?counts=synthetic", ctxOwner, http.StatusNotFound)
	folderCatalog := func(query string) *service.FolderINPXCatalog {
		t.Helper()
		var view service.SourceINPXView
		if err := json.Unmarshal(request(http.MethodGet, basePath+query, ctxOwner, http.StatusOK), &view); err != nil {
			t.Fatal(err)
		}
		if len(view.Folders) != 1 || view.Folders[0].ID != folderID {
			t.Fatalf("потеряна выбранная папка: %+v", view.Folders)
		}
		return view.Folders[0].Catalog
	}
	checkCounts := func(query string, want service.FolderINPXCatalog) {
		t.Helper()
		if counts := folderCatalog(query); counts == nil || *counts != want {
			t.Fatalf("счётчики %s: %+v, ожидались %+v", query, counts, want)
		}
	}
	if counts := folderCatalog(""); counts != nil {
		t.Fatalf("обычный запрос вернул ненужные счётчики: %+v", counts)
	}
	checkCounts("?counts=all", service.FolderINPXCatalog{Available: true, Indexed: 3, NeedsMetadata: 2})
	request(http.MethodPost, path, device.Token, http.StatusForbidden)
	request(http.MethodDelete, path+"?job_id=synthetic", device.Token, http.StatusForbidden)
	request(http.MethodPost, basePath+"/folders/synthetic/enrich", ctxOwner, http.StatusNotFound)
	request(http.MethodDelete, path+"?job_id=synthetic", ctxOwner, http.StatusNotFound)
	requestJob := func(method, path string) jobs.Snapshot {
		t.Helper()
		var job jobs.Snapshot
		if err := json.Unmarshal(request(method, path, ctxOwner, http.StatusOK), &job); err != nil {
			t.Fatal(err)
		}
		return job
	}
	hold, release := context.WithCancel(ctx)
	defer release()
	for range app.Config().Indexing.Workers {
		if _, err := app.Jobs.Submit("test", "Проверка очереди", "", func(ctx context.Context, _ *jobs.Progress) error {
			select {
			case <-hold.Done():
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	pending := requestJob(http.MethodPost, path)
	if again := requestJob(http.MethodPost, path); again.ID != pending.ID || again.State != "queued" {
		t.Fatalf("повторный запрос добавил работу в очередь: %+v, %+v", pending, again)
	}
	requestJob(http.MethodDelete, path+"?job_id="+pending.ID)
	if done := wait(pending.ID, "cancelled"); done.Processed != 0 {
		t.Fatalf("отменённая задача прочитала книги: %+v", done)
	}
	release()
	job := requestJob(http.MethodPost, path)
	if done := wait(job.ID, "completed"); done.Processed != 2 || done.Total != 2 {
		t.Fatalf("извлечён неверный объём записей: %+v", done)
	}
	for path, metadata := range map[string]struct{ title, state, cover string }{
		bookArchive:    {"Встроенная книга", "enriched", ""},
		comicArchive:   {"Встроенный выпуск", "enriched", "embedded"},
		manualArchive:  {"Ручное название", "manual", ""},
		siblingArchive: {"Sibling #004", "basic", ""},
	} {
		item, err := app.Catalog.Get(ctx, ids[path])
		if err != nil || item.Metadata.Title != metadata.title || item.MetadataState != metadata.state || item.CoverSource != metadata.cover {
			t.Fatalf("неверные сведения для %s: %+v %v", filepath.Base(path), item, err)
		}
		if path == comicArchive && (item.Metadata.Series != "Обсерватория" || item.Metadata.SeriesNumber != "17" || item.State.Position.Fraction != .5) {
			t.Fatalf("неверный выпуск, серия или позиция чтения: %+v", item)
		}
		if current, err := os.ReadFile(path); err != nil || !bytes.Equal(current, originals[path]) {
			t.Fatalf("изменён оригинал %s: %v", filepath.Base(path), err)
		}
	}
	for {
		var view service.SourceINPXView
		if err := json.Unmarshal(request(http.MethodGet, basePath, ctxOwner, http.StatusOK), &view); err != nil {
			t.Fatal(err)
		}
		if len(view.Folders) != 1 || view.Folders[0].MetadataJob == nil || view.Folders[0].MetadataJob.State != "completed" || view.Items[0].State != "disabled" {
			t.Fatalf("потеряно независимое состояние задачи: %+v", view)
		}
		items := view.Folders[0].Items
		if len(items) == 2 && items[0].State == "ready" && items[1].State == "ready" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("индексы не опубликованы: %+v", view.Folders)
		case <-time.After(100 * time.Millisecond):
		}
	}
	for kind, expected := range map[string]map[string]string{
		"books":  {"indexed.fb2": "Встроенная книга"},
		"comics": {filepath.Base(comicArchive): "Встроенный выпуск", filepath.Base(manualArchive): "Ручное название"},
	} {
		index := filepath.Join(t.TempDir(), kind+".inpx")
		body := request(http.MethodGet, basePath+"/"+kind+"?folder="+folderID, ctxOwner, http.StatusOK)
		if err := os.WriteFile(index, body, 0600); err != nil {
			t.Fatal(err)
		}
		err := inpx.New().Scan(ctx, source.Definition{Path: index, ArchiveRoot: root}, func(entry source.Entry) error {
			filename := filepath.Base(entry.Location.Path)
			if entry.Location.Archive != "" {
				filename = entry.Location.Member
			}
			if entry.Metadata.Title != expected[filename] || expected[filename] == "" {
				t.Fatalf("запись в опубликованном %s: %+v", kind, entry)
			}
			delete(expected, filename)
			return nil
		})
		if err != nil || len(expected) != 0 {
			t.Fatalf("публикация %s потеряла записи: %v %v", kind, expected, err)
		}
	}
	checkCounts("?counts="+folderID, service.FolderINPXCatalog{Available: true, Indexed: 3, NeedsMetadata: 0})
	disconnected := root + " offline"
	if err := os.Rename(root, disconnected); err != nil {
		t.Fatal(err)
	}
	checkCounts("?counts="+folderID, service.FolderINPXCatalog{Available: false, Indexed: 3, NeedsMetadata: 0})
	if err := os.Rename(disconnected, root); err != nil {
		t.Fatal(err)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := service.New(ctx, service.Options{DataDir: data})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	item, err := restarted.Catalog.Get(ctx, ids[comicArchive])
	if err != nil || item.Metadata.SeriesNumber != "17" || item.State.Position.Fraction != .5 {
		t.Fatalf("перезапуск потерял выпуск или прогресс: %+v %v", item, err)
	}
	index, err := restarted.OpenSourceFolderINPX(ctx, def.ID, folderID, "comics")
	if err != nil {
		t.Fatalf("перезапуск потерял опубликованный индекс: %v", err)
	}
	index.Close()

}
