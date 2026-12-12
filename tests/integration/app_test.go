// Package integration проверяет сквозные пользовательские сценарии на настоящих файлах и SQLite.
package integration

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"io"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/demo"
	"libreshelf/jobs"
	"libreshelf/reader"
	"libreshelf/service"
	"libreshelf/source"
	"libreshelf/source/inpx"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newApp(t *testing.T, dataDir string) *service.App {
	t.Helper()
	app, err := service.New(context.Background(), service.Options{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})
	return app
}

func awaitJob(t *testing.T, app *service.App, job jobs.Snapshot) jobs.Snapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	result, err := app.Jobs.Wait(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func scanSource(t *testing.T, app *service.App, def source.Definition) jobs.Snapshot {
	t.Helper()
	if _, err := app.SaveSource(def); err != nil {
		t.Fatal(err)
	}
	job, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	result := awaitJob(t, app, job)
	if result.State != "completed" {
		t.Fatalf("обход %s: %+v", def.ID, result)
	}
	return result
}

func TestDemoImportReadFourFormatsAndPersistentReaderState(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	definitions, err := demo.Generate(ctx, filepath.Join(root, "fixture"))
	if err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(root, "data")
	app := newApp(t, dataDir)
	for _, def := range definitions {
		scanSource(t, app, def)
	}
	page, err := app.Catalog.Search(ctx, catalog.Query{IncludeDeleted: true, Limit: 100, Sort: "title"})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 20 || len(page.Items) != 20 {
		t.Fatalf("демонстрационный каталог: %d/%d", page.Total, len(page.Items))
	}
	var deletedPresent, activeMissing bool
	formats := map[string]catalog.Record{}
	var archiveBook catalog.Record
	for _, record := range page.Items {
		if record.IndexDeleted && record.Availability == "present" {
			deletedPresent = true
		}
		if !record.IndexDeleted && record.Availability == "missing" {
			activeMissing = true
		}
		if record.Availability == "present" && !record.IndexDeleted {
			if _, ok := formats[record.Format]; !ok {
				formats[record.Format] = record
			}
			if record.Location.Archive != "" && record.Format == "fb2" {
				archiveBook = record
			}
		}
	}
	if !deletedPresent || !activeMissing {
		t.Fatal("пометка индекса и физическое наличие не представлены независимо")
	}
	var progressBookID string
	var savedPosition book.Position
	for _, kind := range []string{"fb2", "epub", "txt", "pdf"} {
		t.Run(kind, func(t *testing.T) {
			if kind == "pdf" {
				for _, command := range []string{"pdfinfo", "pdftotext", "pdftoppm"} {
					if _, err := exec.LookPath(command); err != nil {
						t.Skip("не установлен обязательный PDF-адаптер: " + command)
					}
				}
			}
			record, ok := formats[kind]
			if !ok {
				t.Fatalf("формат %s отсутствует", kind)
			}
			session, err := app.OpenBook(ctx, record.ID)
			if err != nil {
				t.Fatal(err)
			}
			if session.ContentID == "" || session.ChapterCount == 0 || !session.Capabilities.Text {
				t.Fatalf("пустой документ: %+v", session)
			}
			internal, err := app.Reader.Get(session.ID)
			if err != nil {
				t.Fatal(err)
			}
			query := ""
			for _, chapter := range internal.Document.Chapters {
				for _, block := range chapter.Blocks {
					words := strings.Fields(block.Text)
					if len(words) > 0 {
						query = words[0]
						break
					}
				}
				if query != "" {
					break
				}
			}
			if query == "" {
				t.Fatal("документ не содержит текста")
			}
			hits, total, err := reader.Search(ctx, internal.Document, query, 20)
			if err != nil || total == 0 || len(hits) == 0 {
				t.Fatalf("поиск в документе %q: %d %v", query, total, err)
			}
			if kind == "pdf" {
				data, mime, err := app.Reader.RenderPage(ctx, session.ID, 1, 96)
				if err != nil {
					t.Fatal(err)
				}
				cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
				if err != nil || mime != "image/png" || format != "png" || cfg.Width < 300 || cfg.Height < 300 {
					t.Fatalf("графическая PDF-страница: %s %s %+v %v", mime, format, cfg, err)
				}
			}
			if kind == "fb2" {
				progressBookID = record.ID
				savedPosition = book.Position{ContentID: session.ContentID, Chapter: hits[0].Chapter, Block: hits[0].Block, Offset: hits[0].Offset, Page: 1, Fraction: 0.42, Quote: query}
				favorite := true
				if _, err := app.Catalog.PatchState(ctx, record.ID, catalog.StatePatch{Favorite: &favorite, Position: &savedPosition}); err != nil {
					t.Fatal(err)
				}
				if _, err := app.Catalog.AddAnnotation(ctx, record.ID, catalog.Annotation{Kind: "bookmark", Title: "Вернуться к мысли", Text: "Сохранённая заметка", Position: savedPosition}); err != nil {
					t.Fatal(err)
				}
				collection, err := app.Catalog.SaveCollection(ctx, catalog.Collection{Name: "Для повторного чтения"})
				if err != nil {
					t.Fatal(err)
				}
				if err := app.Catalog.AddToCollection(ctx, collection.ID, []string{record.ID}); err != nil {
					t.Fatal(err)
				}
				metadata := session.Metadata
				metadata.Title = "Название, исправленное читателем"
				if err := app.Catalog.SetMetadata(ctx, record.ID, metadata, true); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	if progressBookID == "" {
		t.Fatal("не проверено состояние чтения")
	}
	if archiveBook.ID == "" {
		t.Fatal("нет книги FB2 внутри ZIP")
	}
	if _, err := app.OpenBook(ctx, archiveBook.ID); err != nil {
		t.Fatalf("чтение из ZIP: %v", err)
	}
	for _, def := range definitions {
		scanSource(t, app, def)
	}
	stats, err := app.Catalog.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Books != 20 || stats.Notes != 1 || stats.Favorites != 1 {
		t.Fatalf("повторный импорт изменил пользовательские данные: %+v", stats)
	}
	if err := app.Catalog.Integrity(ctx); err != nil {
		t.Fatal(err)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := newApp(t, dataDir)
	record, err := reopened.Catalog.Get(ctx, progressBookID)
	if err != nil {
		t.Fatal(err)
	}
	if !record.State.Favorite || record.State.Position != savedPosition || record.Metadata.Title != "Название, исправленное читателем" || record.MetadataState != "manual" {
		t.Fatalf("состояние после перезапуска: %+v", record)
	}
	notes, err := reopened.Catalog.Annotations(ctx, progressBookID, "", "")
	if err != nil || len(notes) != 1 || notes[0].Position != savedPosition {
		t.Fatalf("заметки после перезапуска: %+v %v", notes, err)
	}
	collections, err := reopened.Catalog.Collections(ctx)
	if err != nil || len(collections) != 1 || collections[0].Count != 1 {
		t.Fatalf("полка после перезапуска: %+v %v", collections, err)
	}
	session, err := reopened.OpenBook(ctx, progressBookID)
	if err != nil {
		t.Fatal(err)
	}
	if session.Position.ContentID != savedPosition.ContentID || session.Position.Fraction != savedPosition.Fraction || session.Position.Quote != savedPosition.Quote {
		t.Fatalf("место чтения не восстановлено: %+v", session.Position)
	}
}

type observedINPX struct {
	provider  source.Provider
	calls     atomic.Int64
	stopAfter atomic.Int64
	entered   chan struct{}
}

func (p *observedINPX) Kind() string { return "inpx" }
func (p *observedINPX) Scan(ctx context.Context, def source.Definition, yield func(source.Entry) error) error {
	p.calls.Add(1)
	count := int64(0)
	return p.provider.Scan(ctx, def, func(entry source.Entry) error {
		count++
		if stop := p.stopAfter.Load(); stop > 0 && count == stop {
			p.entered <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}
		return yield(entry)
	})
}

func makeINPX(t *testing.T, filename string, count int) {
	t.Helper()
	f, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, err := z.Create("books.inp")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < count; i++ {
		id := fmt.Sprint(i + 1)
		row := []string{"Автор,Имя,:", "science:", "Книга " + id, "", "0", id, "12", id, "0", "txt", "2026-12-10", "ru", "0", ""}
		if _, err := io.WriteString(w, strings.Join(row, "\x04")+"\x04\n"); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestUnchangedINPXSkipsParsingAndCancelledScanKeepsPriorRecords(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	filename := filepath.Join(root, "catalog.inpx")
	makeINPX(t, filename, 100)
	app := newApp(t, filepath.Join(root, "state"))
	observed := &observedINPX{provider: inpx.New(), entered: make(chan struct{}, 1)}
	app.Sources = source.NewRegistry(observed)
	settings := app.Config()
	settings.Indexing.BatchSize = 32
	if err := app.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	def := source.Definition{ID: "controlled-inpx", Kind: "inpx", Path: filename, Enabled: true}
	scanSource(t, app, def)
	scanSource(t, app, def)
	if observed.calls.Load() != 1 {
		t.Fatalf("неизменный INPX прочитан повторно: %d", observed.calls.Load())
	}
	before, err := app.Catalog.Search(ctx, catalog.Query{SourceID: def.ID, IncludeDeleted: true, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if before.Total != 100 {
		t.Fatal(before.Total)
	}
	observed.stopAfter.Store(33)
	stamp := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(filename, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	job, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-observed.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("не достигнута точка отмены реального парсера")
	}
	if err := app.Jobs.Control(job.ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	result := awaitJob(t, app, job)
	if result.State != "cancelled" {
		t.Fatalf("отмена: %+v", result)
	}
	if health := app.SourceHealth(def.ID); health == "scanning" {
		t.Error("источник продолжает отображаться как сканируемый после отмены задачи")
	}
	for _, old := range before.Items {
		current, err := app.Catalog.Get(ctx, old.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !current.IndexPresent {
			t.Fatalf("неувиденная запись ошибочно удалена: %s", old.ID)
		}
	}
	if observed.calls.Load() != 2 {
		t.Fatal("изменённый индекс не был прочитан")
	}
}

func TestINPXReplacementWithPreservedTimestampIsDetected(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	filename := filepath.Join(root, "catalog.inpx")
	writeIndex := func(title string) {
		t.Helper()
		var archive bytes.Buffer
		z := zip.NewWriter(&archive)
		w, err := z.CreateHeader(&zip.FileHeader{Name: "books.inp", Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		row := []string{"Автор,Имя,:", "science:", title, "", "0", "1", "12", "1", "0", "txt", "2026-12-10", "ru", "0", ""}
		if _, err := io.WriteString(w, strings.Join(row, "\x04")+"\x04\n"); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, archive.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeIndex("Альфа")
	before, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	app := newApp(t, filepath.Join(root, "data"))
	observed := &observedINPX{provider: inpx.New()}
	app.Sources = source.NewRegistry(observed)
	def := source.Definition{ID: "replaced-inpx", Kind: "inpx", Path: filename, Enabled: true}
	scanSource(t, app, def)
	writeIndex("Бетта")
	if err := os.Chtimes(filename, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("фикстура должна сохранять размер и время изменения исходного INPX")
	}
	scanSource(t, app, def)
	page, err := app.Catalog.Search(ctx, catalog.Query{SourceID: def.ID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].Metadata.Title != "Бетта" {
		t.Fatalf("изменение содержимого INPX не обнаружено: %+v", page)
	}
	if observed.calls.Load() != 2 {
		t.Fatalf("изменённое содержимое не передано парсеру: %d", observed.calls.Load())
	}
}

func TestUnavailableArchiveRootPreservesLastKnownPresence(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	archiveRoot := filepath.Join(root, "volume")
	if err := os.Mkdir(archiveRoot, 0700); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(root, "catalog.inpx")
	makeINPX(t, filename, 1)
	f, err := os.Create(filepath.Join(archiveRoot, "books.zip"))
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, err := z.Create("1.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("A real book")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, filepath.Join(root, "data"))
	def := source.Definition{ID: "volume", Kind: "inpx", Path: filename, ArchiveRoot: archiveRoot, Enabled: true}
	scanSource(t, app, def)
	page, err := app.Catalog.Search(ctx, catalog.Query{SourceID: def.ID, Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("запись: %+v %v", page, err)
	}
	if page.Items[0].Availability != "present" {
		t.Fatal("файл не подтверждён")
	}
	if err := os.Rename(archiveRoot, archiveRoot+"-offline"); err != nil {
		t.Fatal(err)
	}
	job, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	result := awaitJob(t, app, job)
	if result.State != "failed" || app.SourceHealth(def.ID) != "offline" {
		t.Fatalf("отключённый источник: %+v", result)
	}
	record, err := app.Catalog.Get(ctx, page.Items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if record.Availability != "present" || !record.IndexPresent {
		t.Fatal("отключённый носитель объявлен массовым отсутствием")
	}
}

func TestArchiveReplacementUpdatesPresenceWithoutReparsingINPX(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	filename := filepath.Join(root, "catalog.inpx")
	archivePath := filepath.Join(root, "books.zip")
	makeINPX(t, filename, 2)
	writeArchive := func(member string) {
		t.Helper()
		var data bytes.Buffer
		z := zip.NewWriter(&data)
		w, err := z.CreateHeader(&zip.FileHeader{Name: member, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, "A real book"); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(archivePath, data.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeArchive("1.txt")
	initialStat, err := os.Stat(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	app := newApp(t, filepath.Join(root, "data"))
	observed := &observedINPX{provider: inpx.New()}
	app.Sources = source.NewRegistry(observed)
	def := source.Definition{ID: "replaced-archive", Kind: "inpx", Path: filename, Enabled: true}
	scanSource(t, app, def)
	assertPresence := func(member, want string) {
		t.Helper()
		page, err := app.Catalog.Search(ctx, catalog.Query{SourceID: def.ID, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		for _, record := range page.Items {
			if record.Location.Member == member {
				if record.Availability != want {
					t.Fatalf("%s: наличие %q, ожидается %q", member, record.Availability, want)
				}
				return
			}
		}
		t.Fatalf("не найдена запись %s", member)
	}
	assertPresence("1.txt", "present")
	assertPresence("2.txt", "missing")
	openMember := func(member string) {
		t.Helper()
		page, err := app.Catalog.Search(ctx, catalog.Query{SourceID: def.ID, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		for _, record := range page.Items {
			if record.Location.Member == member {
				if _, err = app.OpenBook(ctx, record.ID); err != nil {
					t.Fatalf("открытие %s после проверки ZIP: %v", member, err)
				}
				return
			}
		}
		t.Fatalf("запись %s не найдена", member)
	}
	openMember("1.txt")
	writeArchive("2.txt")
	if err := os.Chtimes(archivePath, initialStat.ModTime(), initialStat.ModTime()); err != nil {
		t.Fatal(err)
	}
	currentStat, err := os.Stat(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	if currentStat.Size() != initialStat.Size() || !currentStat.ModTime().Equal(initialStat.ModTime()) {
		t.Fatal("фикстура должна сохранять размер и время исходного ZIP")
	}
	scanSource(t, app, def)
	assertPresence("1.txt", "missing")
	assertPresence("2.txt", "present")
	openMember("2.txt")
	if observed.calls.Load() != 1 {
		t.Fatalf("неизменный INPX прочитан при замене ZIP: %d", observed.calls.Load())
	}
}

func TestHostileResourceDoesNotEscapePreparationDirectory(t *testing.T) {
	app := newApp(t, t.TempDir())
	archive := filepath.Join(t.TempDir(), "unsafe.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, err := z.Create("../escape.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("bad"))
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := app.Reader.Prepare(context.Background(), source.Locator{Archive: archive, Member: "../escape.txt"}, "txt"); err == nil {
		t.Fatal("небезопасная запись открыта")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := app.Reader.Prepare(ctx, source.Locator{Archive: archive, Member: "book.txt"}, "txt"); !errors.Is(err, context.Canceled) {
		t.Fatalf("отмена подготовки: %v", err)
	}
	if _, err := os.Stat(filepath.Join(app.DataDir, "cache", "escape.txt")); !os.IsNotExist(err) {
		t.Fatal("запись вышла за каталог подготовки")
	}
}

func TestReaderCacheDetectsAtomicReplacementWithPreservedTimestamp(t *testing.T) {
	for _, reopen := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart_%t", reopen), func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			filename := filepath.Join(root, "book.txt")
			if err := os.WriteFile(filename, []byte("Title\n\nfirst chapter.\n"), 0600); err != nil {
				t.Fatal(err)
			}
			stamp, err := os.Stat(filename)
			if err != nil {
				t.Fatal(err)
			}
			dataDir := filepath.Join(root, "data")
			app := newApp(t, dataDir)
			loc := source.Locator{Path: filename}
			initial, err := app.Reader.Open(ctx, loc, "txt")
			if err != nil {
				t.Fatal(err)
			}
			if reopen {
				if err := app.Close(); err != nil {
					t.Fatal(err)
				}
			}
			replacement := filename + ".new"
			if err := os.WriteFile(replacement, []byte("Title\n\nother chapter.\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(replacement, stamp.ModTime(), stamp.ModTime()); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(replacement, filename); err != nil {
				t.Fatal(err)
			}
			current, err := os.Stat(filename)
			if err != nil {
				t.Fatal(err)
			}
			if current.Size() != stamp.Size() || !current.ModTime().Equal(stamp.ModTime()) {
				t.Fatal("фикстура должна сохранять размер и время исходного файла")
			}
			if reopen {
				app = newApp(t, dataDir)
			}
			updated, err := app.Reader.Open(ctx, loc, "txt")
			if err != nil {
				t.Fatal(err)
			}
			if updated.Document.ContentID == initial.Document.ContentID {
				t.Fatal("кэш возвращает прежнее содержимое после атомарной замены файла")
			}
			_, total, err := reader.Search(ctx, updated.Document, "other", 10)
			if err != nil || total != 1 {
				t.Fatalf("новое содержимое недоступно: совпадений %d, ошибка %v", total, err)
			}
		})
	}
}
