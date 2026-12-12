package integration

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/format"
	"libreshelf/format/txt"
	"libreshelf/httpapi"
	"libreshelf/instance"
	"libreshelf/jobs"
	"libreshelf/reader"
	"libreshelf/service"
	"libreshelf/source"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Прикладной сервис удерживает системную блокировку до полного завершения работы.
func TestAppExclusiveOwnershipAndConstructorCleanup(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	app := newApp(t, root)
	if other, err := service.New(ctx, service.Options{DataDir: root}); !errors.Is(err, instance.ErrInUse) {
		if other != nil {
			other.Close()
		}
		t.Fatalf("второй владелец принят: %v", err)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(root, "settings.json")
	if err := os.WriteFile(settings, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if other, err := service.New(ctx, service.Options{DataDir: root}); err == nil {
		other.Close()
		t.Fatal("повреждённые настройки приняты")
	}
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	newApp(t, root)
}

func multipartRequest(t *testing.T, handler http.Handler, files map[string][]byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for name, data := range files {
		part, err := writer.CreateFormFile("files", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/imports", &body)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("X-LibreShelf-Client", "integration")
	req.Header.Set("Content-Type", writer.FormDataContentType())
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	return response
}

// Импорт INPX вместе с ZIP и отдельной книгой не должен потерять ни один вид источника.
func TestHTTPMixedINPXUpload(t *testing.T) {
	root := t.TempDir()
	indexPath := filepath.Join(root, "catalog.inpx")
	makeINPX(t, indexPath, 1)
	index, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	part, err := zw.Create("1.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write([]byte("Текст в архиве\n\nНаблюдение за звёздами.")); err != nil {
		t.Fatal(err)
	}
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, filepath.Join(root, "data"))
	handler := httpapi.New(app)
	var reply struct {
		Sources []source.Definition `json:"sources"`
		Jobs    []jobs.Snapshot     `json:"jobs"`
	}
	decodeResponse(t, multipartRequest(t, handler, map[string][]byte{"catalog.inpx": index, "books.zip": archive.Bytes(), "Отдельная.txt": []byte("Отдельная книга\n\nТекст вне архива.")}), &reply)
	if len(reply.Sources) != 2 || len(reply.Jobs) != 2 || reply.Sources[0].Kind != "inpx" || reply.Sources[1].Kind != "files" {
		t.Fatalf("маршрутизация импорта: %+v", reply)
	}
	for _, job := range reply.Jobs {
		if result := awaitJob(t, app, job); result.State != "completed" {
			t.Fatal(result)
		}
	}
	page, err := app.Catalog.Search(context.Background(), catalog.Query{IncludeDeleted: true, Limit: 100})
	if err != nil || page.Total != 2 {
		t.Fatalf("смешанный каталог: %+v; %v", page, err)
	}
	for _, record := range page.Items {
		if record.Availability != "present" {
			t.Fatalf("доступная книга не найдена: %+v", record)
		}
		if _, err = app.OpenBook(context.Background(), record.ID); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.ReadDir(filepath.Join(app.DataDir, "imports"))
	if err != nil {
		t.Fatal(err)
	}
	failed := multipartRequest(t, handler, map[string][]byte{"first.inpx": index, "second.inpx": index})
	if failed.Code != http.StatusBadRequest {
		t.Fatalf("неоднозначный импорт: %d", failed.Code)
	}
	after, err := os.ReadDir(filepath.Join(app.DataDir, "imports"))
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != len(after) || len(app.Config().Sources) != 2 {
		t.Fatal("ошибочный импорт оставил частичные данные")
	}
}

type delayedCoverFormat struct {
	entered chan struct{}
	release chan struct{}
	image   []byte
}

func (f *delayedCoverFormat) ID() string                      { return "slow" }
func (f *delayedCoverFormat) Extensions() []string            { return []string{".slow"} }
func (f *delayedCoverFormat) Capabilities() book.Capabilities { return book.Capabilities{} }
func (f *delayedCoverFormat) Inspect(ctx context.Context, path string) (book.Metadata, error) {
	d, err := f.Open(ctx, path)
	if err != nil {
		return book.Metadata{}, err
	}
	return d.Metadata, nil
}
func (f *delayedCoverFormat) Open(ctx context.Context, _ string) (*book.Document, error) {
	select {
	case f.entered <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-f.release:
	}
	return &book.Document{Format: "slow", ContentID: "delayed-cover", Metadata: book.Metadata{Title: "Найденная обложка", CoverID: "cover"}, Resources: map[string]book.Resource{"cover": {MIME: "image/png", Data: f.image}}}, nil
}

// Запрос обложки возвращает временное изображение независимо от длительности разбора книги.
func TestVisibleCoverExtractionIsAsynchronous(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	filename := filepath.Join(root, "Обложка.slow")
	if err := os.WriteFile(filename, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, filepath.Join(root, "data"))
	im := image.NewRGBA(image.Rect(0, 0, 3, 3))
	im.Set(1, 1, color.RGBA{R: 90, G: 140, B: 200, A: 255})
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, im); err != nil {
		t.Fatal(err)
	}
	plugin := &delayedCoverFormat{entered: make(chan struct{}, 1), release: make(chan struct{}), image: pngData.Bytes()}
	if err := app.Formats.Register(plugin); err != nil {
		t.Fatal(err)
	}
	scanSource(t, app, source.Definition{ID: "slow-cover", Kind: "files", Path: filename, Enabled: true, Extensions: []string{"slow"}})
	page, err := app.Catalog.Search(ctx, catalog.Query{Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("каталог: %+v; %v", page, err)
	}
	id := page.Items[0].ID
	response := apiRequest(t, httpapi.New(app), http.MethodGet, "/api/v1/books/"+id+"/cover", nil)
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("временная обложка: %d; %+v", response.Code, response.Header())
	}
	select {
	case <-plugin.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("фоновый разбор не запущен")
	}
	favorite := true
	if _, err = app.Catalog.PatchState(ctx, id, catalog.StatePatch{Favorite: &favorite}); err != nil {
		t.Fatal(err)
	}
	close(plugin.release)
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatal("обложка не появилась после завершения разбора")
		case <-ticker.C:
			data, mime, err := app.Cover(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if mime == "image/png" {
				if !bytes.Equal(data, pngData.Bytes()) {
					t.Fatal("получено другое изображение")
				}
				if app.Covers.Stats().Entries != 1 {
					t.Fatal("обложка не попала в ограниченный кэш")
				}
				return
			}
		}
	}
}

// Сумма закреплённых файлов не должна отменять ограничение дискового кэша ридера.
func TestReaderEvictsPinnedSessionsByByteBudget(t *testing.T) {
	root := t.TempDir()
	reg := format.NewRegistry()
	if err := reg.Register(txt.New(format.Options{MaxFileBytes: 512})); err != nil {
		t.Fatal(err)
	}
	resolver := source.NewResolver(source.ResolveOptions{MaxBytes: 512})
	defer resolver.Close()
	manager, err := reader.New(reg, resolver, reader.Options{CacheDir: filepath.Join(root, "cache"), MaxFileBytes: 512, MaxCacheBytes: 600, MaxDocuments: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	paths := []string{filepath.Join(root, "a.txt"), filepath.Join(root, "b.txt")}
	var sessions []*reader.Session
	for i, path := range paths {
		if err = os.WriteFile(path, []byte(strings.Repeat(string(rune('a'+i)), 350)), 0600); err != nil {
			t.Fatal(err)
		}
		session, err := manager.Open(context.Background(), source.Locator{Path: path}, "txt")
		if err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, session)
	}
	if _, err = manager.Get(sessions[0].ID); err == nil {
		t.Fatal("старый документ удерживается сверх квоты")
	}
	if _, err = manager.Get(sessions[1].ID); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(root, "cache"))
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		total += info.Size()
	}
	if total > 600 {
		t.Fatalf("кэш превышает квоту: %d", total)
	}
}

// Длительный экспорт закрепляет свой файл, но не мешает вытеснять результаты фонового разбора.
func TestExportLeaseDoesNotDisableCacheEviction(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	reg := format.NewRegistry()
	if err := reg.Register(txt.New(format.Options{MaxFileBytes: 512})); err != nil {
		t.Fatal(err)
	}
	resolver := source.NewResolver(source.ResolveOptions{MaxBytes: 512})
	defer resolver.Close()
	manager, err := reader.New(reg, resolver, reader.Options{CacheDir: filepath.Join(root, "cache"), MaxFileBytes: 512, MaxCacheBytes: 600, MaxDocuments: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	held := filepath.Join(root, "held.txt")
	if err = os.WriteFile(held, []byte(strings.Repeat("a", 350)), 0600); err != nil {
		t.Fatal(err)
	}
	lease, err := manager.Acquire(ctx, source.Locator{Path: held}, "txt")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	for i := range 20 {
		path := filepath.Join(root, "background.txt")
		if err = os.WriteFile(path, []byte(strings.Repeat(string(rune('b'+i)), 200)), 0600); err != nil {
			t.Fatal(err)
		}
		if err = manager.Inspect(ctx, source.Locator{Path: path}, "txt", func(*book.Document) error { return nil }); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(filepath.Join(root, "cache"))
		if err != nil {
			t.Fatal(err)
		}
		var total int64
		for _, entry := range entries {
			info, err := entry.Info()
			if err != nil {
				t.Fatal(err)
			}
			total += info.Size()
		}
		if total > 600 {
			t.Fatalf("экспорт блокирует квоту после документа %d: %d", i, total)
		}
		if _, err = os.Stat(lease.Path); err != nil {
			t.Fatal("экспортируемый файл вытеснен", err)
		}
	}
	other := filepath.Join(root, "other.txt")
	if err = os.WriteFile(other, []byte(strings.Repeat("z", 350)), 0600); err != nil {
		t.Fatal(err)
	}
	if extra, err := manager.Acquire(ctx, source.Locator{Path: other}, "txt"); !errors.Is(err, reader.ErrCacheBusy) {
		if extra != nil {
			extra.Close()
		}
		t.Fatalf("экспорты превысили закреплённый бюджет: %v", err)
	}
	lease.Close()
	extra, err := manager.Acquire(ctx, source.Locator{Path: other}, "txt")
	if err != nil {
		t.Fatal(err)
	}
	extra.Close()
}

// План фонового чтения сохраняет соседство книг одного архива и откладывает ошибочные записи.
func TestMetadataPlanGroupsZIPMembers(t *testing.T) {
	ctx := context.Background()
	app := newApp(t, t.TempDir())
	entries := []source.Entry{}
	for i, path := range []string{"B.zip", "A.zip", "B.zip", "A.zip"} {
		key := string(rune('a' + i))
		entries = append(entries, source.Entry{Key: key, SourceID: "grouped", Format: "txt", Availability: "present", Location: source.Locator{Archive: path, Member: key + ".txt"}, Metadata: book.Metadata{Title: key}})
	}
	generation, err := app.Catalog.BeginScan(ctx, "grouped")
	if err != nil {
		t.Fatal(err)
	}
	if err = app.Catalog.UpsertBatch(ctx, entries, generation); err != nil {
		t.Fatal(err)
	}
	ids, err := app.Catalog.Unenriched(ctx, "grouped", 10)
	if err != nil || len(ids) != 4 {
		t.Fatalf("план: %v; %v", ids, err)
	}
	want := []string{"b", "d", "a", "c"}
	for i, key := range want {
		if ids[i] != catalog.ID("grouped", key) {
			t.Fatalf("разорвана группа архива: %v", ids)
		}
	}
	if err = app.Catalog.MarkMetadataFailed(ctx, ids[0]); err != nil {
		t.Fatal(err)
	}
	ids, err = app.Catalog.Unenriched(ctx, "grouped", 10)
	if err != nil || ids[len(ids)-1] != catalog.ID("grouped", "b") {
		t.Fatalf("ошибка вытеснила новые книги: %v; %v", ids, err)
	}
}

// Зарегистрированное расширение формата остаётся читаемым через файловый источник и сервис.
func TestTextExtensionAliasThroughService(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Alias.text")
	if err := os.WriteFile(path, []byte("Проверка дополнительного расширения текстовой книги."), 0600); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, filepath.Join(root, "data"))
	scanSource(t, app, source.Definition{ID: "text-alias", Kind: "files", Path: path, Enabled: true})
	page, err := app.Catalog.Search(context.Background(), catalog.Query{Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("TEXT не перечислен: %+v; %v", page, err)
	}
	session, err := app.OpenBook(context.Background(), page.Items[0].ID)
	if err != nil || session.Format != "txt" || session.ChapterCount != 1 {
		t.Fatalf("TEXT не открыт: %+v; %v", session, err)
	}
}
