package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/source"
	"libreshelf/source/inpx"
)

func TestMaintainedFolderINPXLeavesSiblingBytesUnchanged(t *testing.T) {
	ctx := t.Context()
	parent := t.TempDir()
	root := filepath.Join(parent, "исходный каталог")
	for _, folder := range []string{"Север", "Юг"} {
		path := filepath.Join(root, folder)
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		writeINPXExportFixture(t, filepath.Join(path, "Первый выпуск.cbz"), "1.png", "synthetic page")
	}
	app, err := New(ctx, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	def, err := app.SaveSource(source.Definition{Kind: "files", Path: root, Enabled: true, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SetSourceINPXWithFolders(ctx, def.ID, false, []string{"Север", "Юг"}); err != nil {
		t.Fatal(err)
	}
	scan := func() {
		t.Helper()
		job, err := app.ScanSource(def.ID)
		if err != nil {
			t.Fatal(err)
		}
		if finished, err := app.Jobs.Wait(ctx, job.ID); err != nil || finished.State != "completed" {
			t.Fatalf("обход каталога: %+v %v", finished, err)
		}
	}
	refresh := func() {
		t.Helper()
		if err := app.refreshINPX(ctx); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func(folder string, expected int) []byte {
		t.Helper()
		index, err := app.OpenSourceFolderINPX(ctx, def.ID, source.StableKey(folder), "comics")
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		def := source.Definition{Path: index.Name(), ArchiveRoot: filepath.Join(root, folder)}
		if err := inpx.New().Scan(ctx, def, func(source.Entry) error { count++; return nil }); err != nil || count != expected {
			t.Fatalf("публикация %q: %d строк, ожидается %d, ошибка %v", folder, count, expected, err)
		}
		data, err := io.ReadAll(index)
		if err := errors.Join(err, index.Close()); err != nil {
			t.Fatal(err)
		}
		return data
	}
	scan()
	refresh()
	north, south := snapshot("Север", 1), snapshot("Юг", 1)
	southIndex := filepath.Join(app.DataDir, "indices", folderINPXIndexKey(def.ID, filepath.Join(root, "Юг")), "comics.inpx")
	before, err := os.Stat(southIndex)
	if err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(root, "Север", "Второй выпуск.cbz")
	writeINPXExportFixture(t, extra, "1.png", "synthetic page 2")
	scan()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := app.refreshINPX(cancelled); !errors.Is(err, context.Canceled) || !bytes.Equal(north, snapshot("Север", 1)) {
		t.Fatalf("отмена потеряла предыдущую публикацию: %v", err)
	}
	refresh()
	if bytes.Equal(north, snapshot("Север", 2)) || !bytes.Equal(south, snapshot("Юг", 1)) {
		t.Fatal("добавление выпуска должно обновить только индекс его папки")
	}
	north = snapshot("Север", 2)
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	scan()
	refresh()
	if bytes.Equal(north, snapshot("Север", 1)) || !bytes.Equal(south, snapshot("Юг", 1)) {
		t.Fatal("удаление выпуска должно обновить только индекс его папки")
	}
	after, err := os.Stat(southIndex)
	if err != nil {
		t.Fatal(err)
	}
	assertINPXUnchanged(t, before, after)
	id := catalog.ID(def.ID, "file:Север/Первый выпуск.cbz")
	if _, err := app.Catalog.PatchState(ctx, id, catalog.StatePatch{Position: &book.Position{Fraction: .5}}); err != nil {
		t.Fatal(err)
	}
	newRoot := filepath.Join(parent, "новый каталог")
	if err := os.Rename(root, newRoot); err != nil {
		t.Fatal(err)
	}
	def.Path, root = newRoot, newRoot
	if _, err := app.SaveSource(def); err != nil {
		t.Fatal(err)
	}
	if err := app.SetSourceINPXWithFolders(ctx, def.ID, false, []string{"Север", "Юг"}); err != nil {
		t.Fatal(err)
	}
	if previous, err := app.OpenSourceFolderINPX(ctx, def.ID, source.StableKey("Север"), "comics"); !errors.Is(err, os.ErrNotExist) {
		if previous != nil {
			previous.Close()
		}
		t.Fatalf("старый корень доступен после перепривязки: %v", err)
	}
	scan()
	refresh()
	snapshot("Север", 1)
	item, err := app.Catalog.Get(ctx, id)
	if err != nil || item.Location.Path != filepath.Join(root, "Север", "Первый выпуск.cbz") || item.State.Position.Fraction != .5 {
		t.Fatalf("перепривязка потеряла книгу или позицию: %+v %v", item, err)
	}
}

func TestSelectINPXFolderRejectsAliasesOfActualSpelling(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	const parent, decomposed, composed = "Comics", "Cafe\u0301", "Caf\u00e9"
	if err := os.MkdirAll(filepath.Join(root, parent, decomposed), 0700); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(root, parent))
	if err != nil || len(entries) != 1 {
		t.Fatalf("содержимое папки: %v, %v", entries, err)
	}
	actual := parent + "/" + entries[0].Name()
	app, err := New(ctx, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	def, err := app.SaveSource(source.Definition{Kind: "files", Path: root, Enabled: true, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SetSourceINPXWithFolders(ctx, def.ID, false, []string{actual}); err != nil {
		t.Fatal(err)
	}
	alternate := composed
	if entries[0].Name() == composed {
		alternate = decomposed
	}
	for _, alias := range []string{"COMICS/" + entries[0].Name(), parent + "/" + alternate} {
		err := app.SetSourceINPXWithFolders(ctx, def.ID, false, []string{alias})
		if !errors.Is(err, source.ErrINPXFolders) {
			t.Errorf("другое написание %q принято: %v", alias, err)
		}
		aliasRoot := filepath.Join(root, filepath.FromSlash(alias))
		if _, statErr := os.Stat(aliasRoot); statErr == nil {
			if !errors.Is(err, errINPXFolderSpelling) {
				t.Errorf("для %q нет подсказки о точном написании: %v", alias, err)
			}
			if publishErr := app.refreshINPXScope(ctx, def, aliasRoot, alias); !errors.Is(publishErr, errINPXFolderSpelling) {
				t.Errorf("публикация приняла другое написание %q: %v", alias, publishErr)
			}
		}
	}
	saved, err := app.FindSource(def.ID)
	if err != nil || len(saved.INPXFolders) != 1 || saved.INPXFolders[0] != actual {
		t.Fatalf("после отказа изменился сохранённый путь: %v, %v", saved.INPXFolders, err)
	}
}

func TestMaintainINPXRefreshesReadOnlyFolderThroughRestart(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dataDir, mount := t.TempDir(), filepath.Join(t.TempDir(), "mount")
	folder := filepath.Join(mount, "books")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	writeBook := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, name+".txt"), []byte("Тестовый текст"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeBook("first")
	writeINPXExportFixture(t, filepath.Join(folder, "issue.cbz"), "001.png", "comic page fixture")
	setMode := func(mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(folder, mode); err != nil {
			t.Fatal(err)
		}
	}
	setMode(0500)
	t.Cleanup(func() { _ = os.Chmod(folder, 0700) })
	app, err := New(ctx, Options{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	def, err := app.SaveSource(source.Definition{Kind: "files", Path: folder, Enabled: true, MaintainINPX: true})
	if err != nil {
		t.Fatal(err)
	}
	scan := func() {
		t.Helper()
		job, err := app.ScanSource(def.ID)
		if err != nil {
			t.Fatal(err)
		}
		if done, err := app.Jobs.Wait(ctx, job.ID); err != nil || done.State != "completed" {
			t.Fatalf("проверка папки: %+v %v", done, err)
		}
	}
	scan()
	books := waitMaintainedINPX(t, app, def, "books", 1)
	comics := waitMaintainedINPX(t, app, def, "comics", 1)
	scan()
	waitINPXCheck(t)
	assertINPXUnchanged(t, books, waitMaintainedINPX(t, app, def, "books", 1))
	assertINPXUnchanged(t, comics, waitMaintainedINPX(t, app, def, "comics", 1))
	setMode(0700)
	writeBook("second")
	setMode(0500)
	scan()
	books = waitMaintainedINPX(t, app, def, "books", 2)
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(ctx, Options{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	app = restarted
	waitINPXCheck(t)
	assertINPXUnchanged(t, books, waitMaintainedINPX(t, app, def, "books", 2))
	assertINPXUnchanged(t, comics, waitMaintainedINPX(t, app, def, "comics", 1))
	def.MaintainINPX = false
	if _, err := app.SaveSource(def); err != nil {
		t.Fatal(err)
	}
	id := catalog.ID(def.ID, "file:first.txt")
	if err := app.Catalog.SetMetadata(ctx, id, book.Metadata{Title: "Уточнённое название"}, true); err != nil {
		t.Fatal(err)
	}
	waitINPXCheck(t)
	index := filepath.Join(dataDir, "indices", source.StableKey(def.ID), "books.inpx")
	info, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	assertINPXUnchanged(t, books, info)
	offline := mount + "-offline"
	if err := os.Rename(mount, offline); err != nil {
		t.Fatal(err)
	}
	def.MaintainINPX = true
	if _, err := app.SaveSource(def); err != nil {
		t.Fatal(err)
	}
	waitINPXCheck(t)
	info, err = os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	assertINPXUnchanged(t, books, info)
	if err := os.Rename(offline, mount); err != nil {
		t.Fatal(err)
	}
	waitMaintainedINPX(t, app, def, "books", 2)
	entryTitles := []string{}
	if err := inpx.New().Scan(ctx, source.Definition{Path: index, ArchiveRoot: folder}, func(entry source.Entry) error {
		entryTitles = append(entryTitles, entry.Metadata.Title)
		return nil
	}); err != nil || len(entryTitles) != 2 || entryTitles[0] != "Уточнённое название" {
		t.Fatalf("правка метаданных не опубликована: %v, %v", entryTitles, err)
	}
	if contents, err := os.ReadDir(folder); err != nil || len(contents) != 3 {
		t.Fatalf("индекс записан в папку оригиналов: %d записей, %v", len(contents), err)
	}
}

func TestMaintainINPXIncludesSharedImportsOnly(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	app, err := New(ctx, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	importBook := func(ctx context.Context, name string) {
		t.Helper()
		if _, err := app.ImportBook(ctx, name+".txt", strings.NewReader("Пример книги "+name)); err != nil {
			t.Fatal(err)
		}
	}
	importBook(ctx, "первая")
	def, err := app.FindSource(managedSourceID)
	if err != nil {
		t.Fatal(err)
	}
	def.MaintainINPX = true
	if _, err := app.SaveSource(def); err != nil {
		t.Fatal(err)
	}
	first := waitMaintainedINPX(t, app, def, "books", 1)
	importBook(catalog.WithProfile(ctx, catalog.NewID()), "личная")
	waitINPXCheck(t)
	assertINPXUnchanged(t, first, waitMaintainedINPX(t, app, def, "books", 1))
	importBook(ctx, "другая")
	waitMaintainedINPX(t, app, def, "books", 2)
}

func TestMaintainINPXRebuildsPreviousEmptyPublication(t *testing.T) {
	ctx := t.Context()
	base, data := t.TempDir(), t.TempDir()
	root, alias := filepath.Join(base, "collection"), filepath.Join(base, "alias")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "one.txt"), []byte("Тестовая книга"), 0600); err != nil {
		t.Fatal(err)
	}
	app, err := New(ctx, Options{DataDir: data})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	def, err := app.SaveSource(source.Definition{Kind: "files", Path: root, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	job, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := app.Jobs.Wait(ctx, job.ID); err != nil || done.State != "completed" {
		t.Fatalf("initial scan: %+v %v", done, err)
	}
	def.Path = alias
	if _, err := app.SaveSource(def); err != nil {
		t.Fatal(err)
	}
	revisions, err := app.Catalog.INPXRevisions(ctx, def.ID)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(data, "indices", inpxIndexKey(ctx, def.ID))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for kind, revision := range map[string]int64{"books": revisions.Books, "comics": revisions.Comics} {
		file, err := os.Create(filepath.Join(dir, kind+".inpx"))
		if err != nil {
			t.Fatal(err)
		}
		stamp := fmt.Sprintf("%s:%d", source.StableKey(alias), revision)
		err = inpx.WriteManaged(ctx, file, alias, kind, stamp, func(func(source.Entry) error) error { return nil })
		if err := errors.Join(err, file.Close()); err != nil {
			t.Fatal(err)
		}
		if !inpxPublishedCurrent(file.Name(), source.StableKey(alias), revision) {
			t.Fatal("test index does not have the previous publication stamp")
		}
		previous, err := app.OpenSourceINPX(ctx, def.ID, kind)
		if err != nil {
			t.Fatalf("previous publication unavailable before rebuild: %v", err)
		}
		if err := previous.Close(); err != nil {
			t.Fatal(err)
		}
	}
	app.MarkArchiveActivity()
	if err := app.SetSourceINPX(ctx, def.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(ctx, Options{DataDir: data})
	if err != nil {
		t.Fatal(err)
	}
	app = restarted
	books := waitMaintainedINPX(t, app, def, "books", 1)
	comics := waitMaintainedINPX(t, app, def, "comics", 0)
	if err := app.refreshINPX(ctx); err != nil {
		t.Fatal(err)
	}
	assertINPXUnchanged(t, books, waitMaintainedINPX(t, app, def, "books", 1))
	assertINPXUnchanged(t, comics, waitMaintainedINPX(t, app, def, "comics", 0))
	status, err := app.SourceINPXStatus(ctx, def.ID)
	if err != nil || len(status.Items) != 2 || status.Items[0].State != "ready" || status.Items[1].State != "ready" {
		t.Fatalf("rebuilt indices are not ready: %+v %v", status, err)
	}
}

func waitMaintainedINPX(t *testing.T, app *App, def source.Definition, kind string, count int) os.FileInfo {
	t.Helper()
	path := filepath.Join(app.DataDir, "indices", source.StableKey(def.ID), kind+".inpx")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		revisions, err := app.Catalog.INPXRevisions(ctx, def.ID)
		if err != nil {
			t.Fatal(err)
		}
		revision := revisions.Books
		if kind == "comics" {
			revision = revisions.Comics
		}
		if inpxPublishedCurrent(path, inpxPublicationRootKey(def.Path), revision) {
			read := 0
			if err := inpx.New().Scan(ctx, source.Definition{Path: path, ArchiveRoot: def.Path}, func(source.Entry) error {
				read++
				return nil
			}); err == nil && read == count {
				if info, err := os.Stat(path); err == nil {
					return info
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	t.Fatalf("индекс %s для %d книг не опубликован", kind, count)
	return nil
}

func waitINPXCheck(t *testing.T) {
	t.Helper()
	timer := time.NewTimer(inpxCheckInterval + 150*time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
}

func assertINPXUnchanged(t *testing.T, before, after os.FileInfo) {
	t.Helper()
	if !os.SameFile(before, after) || before.ModTime() != after.ModTime() {
		t.Fatal("индекс без изменений был перезаписан")
	}
}
