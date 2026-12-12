package service

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/source"
	"libreshelf/source/files"
	"libreshelf/source/inpx"
)

func TestExportSeparateINPXFromCurrentCatalog(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	app, err := New(ctx, Options{DataDir: filepath.Join(root, "profile")})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	snapshot, err := catalog.OpenSnapshotSource(ctx, filepath.Join(app.DataDir, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	importText := func(ctx context.Context, name, text string) ImportedBook {
		t.Helper()
		value, err := app.ImportBook(ctx, name, strings.NewReader(text))
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	const contents = "Text for the portable catalogue.\n"
	publication := importText(ctx, "example.txt", contents)
	device := catalog.WithProfile(ctx, catalog.NewID())
	private := importText(device, "private.txt", "A synced book for this device profile only.\n")
	collection := filepath.Join(root, "collection")
	if err := os.Mkdir(collection, 0700); err != nil {
		t.Fatal(err)
	}
	looseComic := filepath.Join(collection, "issue.CBZ")
	comicVolume := filepath.Join(collection, "comics.zip")
	writeINPXExportFixture(t, looseComic, "001.png", "comic page fixture")
	writeINPXExportFixture(t, comicVolume, "another.cbr", "comic archive fixture")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("Outside the chosen library."), 0600); err != nil {
		t.Fatal(err)
	}
	def, err := app.SaveSource(source.Definition{Kind: "files", Name: "Comics folder", Path: collection, Enabled: true, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	job, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := app.Jobs.Wait(ctx, job.ID); err != nil || done.State != "completed" {
		t.Fatalf("scan: %+v %v", done, err)
	}
	for _, entry := range []source.Entry{
		{SourceID: "second-index", Key: "same", Location: publication.Location, Format: publication.Format, Metadata: book.Metadata{Title: "Other catalogue entry"}},
		{SourceID: "external", Key: "outside", Location: source.Locator{Path: outside}, Format: "txt", Metadata: book.Metadata{Title: "Outside"}},
		{SourceID: "opds", Key: "remote", Location: source.Locator{URL: "https://example.invalid/book.txt"}, Format: "txt", Metadata: book.Metadata{Title: "Remote"}},
	} {
		if err := app.Catalog.UpsertBatch(ctx, []source.Entry{entry}, 0); err != nil {
			t.Fatal(err)
		}
	}
	edit := func(title string) {
		t.Helper()
		value := book.Metadata{Title: title, Authors: []string{"Example Writer"}, Language: "en", Genres: []string{"science"}, Description: "Edited annotation."}
		if err := app.Catalog.SetMetadata(ctx, publication.ID, value, true); err != nil {
			t.Fatal(err)
		}
	}
	edit("Corrected title")
	export := func(ctx context.Context, kind, name, id string, count int) string {
		t.Helper()
		filename := filepath.Join(root, name)
		value, err := ExportINPX(ctx, snapshot, root, kind, filename, id)
		if err != nil || value != (INPXExportResult{Format: kind, Records: count, Output: filename}) {
			t.Fatalf("export: %+v %v", value, err)
		}
		return filename
	}
	read := func(filename, archiveRoot string) []source.Entry {
		t.Helper()
		var entries []source.Entry
		def := source.Definition{Kind: "inpx", Path: filename, ArchiveRoot: archiveRoot}
		if err := inpx.New().Scan(ctx, def, func(entry source.Entry) error {
			entries = append(entries, entry)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return entries
	}
	index := export(ctx, "books", "Books.inpx", "", 1)
	comics := export(ctx, "comics", "Comics.inpx", def.ID, 2)
	if entries := read(comics, root); len(entries) != 2 ||
		entries[0].Format != "cbz" || entries[0].Location.Path != looseComic ||
		entries[1].Format != "cbr" || entries[1].Location.Archive != comicVolume || entries[1].Location.Member != "another.cbr" {
		t.Fatalf("comics: %+v", entries)
	}
	first := read(index, root)
	if len(first) != 1 || first[0].LibraryID != publication.ID || first[0].Metadata.Title != "Corrected title" {
		t.Fatalf("books: %+v", first)
	}
	fresh := importText(ctx, "new.txt", "A new library book committed before refresh.\n")
	edit("Updated title")
	export(ctx, "books", "Books.inpx", "", 2)
	export(device, "books", "Device.inpx", "", 3)
	moved := t.TempDir()
	rel, err := filepath.Rel(root, publication.Location.Archive)
	if err != nil {
		t.Fatal(err)
	}
	movedVolume := filepath.Join(moved, rel)
	if err := os.MkdirAll(filepath.Dir(movedVolume), 0700); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(publication.Location.Archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(movedVolume, original, 0600); err != nil {
		t.Fatal(err)
	}
	mv := read(index, moved)
	sortByID := map[string]source.Entry{}
	for _, entry := range mv {
		sortByID[entry.LibraryID] = entry
	}
	updated := sortByID[publication.ID]
	if len(mv) != 2 || sortByID[fresh.ID].LibraryID == "" || sortByID[private.ID].LibraryID != "" ||
		updated.Location.Archive != movedVolume || updated.Location.Member != publication.Location.Member ||
		updated.Metadata.Title != "Updated title" || updated.Metadata.Description != "Edited annotation." {
		t.Fatalf("updated portable books: %+v", mv)
	}
	resolver := source.NewResolver(source.ResolveOptions{})
	defer resolver.Close()
	reader, err := resolver.Open(ctx, updated.Location)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(reader)
	if err = errors.Join(err, reader.Close()); err != nil || string(body) != contents {
		t.Fatalf("portable file content: %q %v", body, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExportINPX(cancelled, snapshot, root, "books", index, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled export: %v", err)
	}
	if after, err := os.ReadFile(index); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("cancellation changed the published index: %v", err)
	}
	foreign := filepath.Join(root, "External.inpx")
	writeINPXExportFixture(t, foreign, "legacy.inp", "external catalogue")
	before, err = os.ReadFile(foreign)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExportINPX(ctx, snapshot, root, "books", foreign, ""); err == nil {
		t.Fatal("replaced an external INPX")
	}
	if after, err := os.ReadFile(foreign); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("external INPX changed: %v", err)
	}
}

func TestExportINPXRootAliases(t *testing.T) {
	ctx := t.Context()
	base := t.TempDir()
	parent := filepath.Join(base, "storage")
	root := filepath.Join(parent, "collection")
	alias := filepath.Join(base, "mount")
	aliasRoot := filepath.Join(alias, "collection")
	subdir := filepath.Join("comics", "series")
	if err := os.MkdirAll(filepath.Join(root, subdir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(parent, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	const member = "inside/nested issue.cbr"
	loose := filepath.Join(subdir, "loose.cbz")
	bundle := filepath.Join(subdir, "bundle.zip")
	writeINPXExportFixture(t, filepath.Join(root, loose), "001.png", "loose comic")
	writeINPXExportFixture(t, filepath.Join(root, bundle), member, "archived comic")
	sibling := filepath.Join(parent, "collection-other")
	if err := os.Mkdir(sibling, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(sibling, "outside.cbz")
	writeINPXExportFixture(t, outside, "001.png", "other library")
	if err := os.Symlink(sibling, filepath.Join(root, "outside")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "shortcut.cbz")); err != nil {
		t.Fatal(err)
	}
	lost := filepath.Join("offline", "series", "older.cbz")
	if err := os.Symlink(filepath.Join(sibling, "missing"), filepath.Join(root, "dangling")); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(base, "Comics.inpx")
	for _, pair := range [][2]string{{root, aliasRoot}, {aliasRoot, root}} {
		scannedRoot, archiveRoot := pair[0], pair[1]
		enumerate := func(ctx context.Context, _ string, _ bool, yield func(source.Entry) error) error {
			for _, filename := range []string{
				outside, filepath.Join(scannedRoot, "outside", "outside.cbz"), filepath.Join(scannedRoot, "shortcut.cbz"),
				filepath.Join(scannedRoot, "dangling", "broken.cbz"), filepath.Join(scannedRoot, lost),
			} {
				if err := yield(source.Entry{Location: source.Locator{Path: filename}, Format: "cbz"}); err != nil {
					return err
				}
			}
			return files.New().Scan(ctx, source.Definition{Path: scannedRoot, Recursive: true}, yield)
		}
		result, err := exportINPX(ctx, enumerate, archiveRoot, "comics", index, "", nil)
		if err != nil || result.Records != 3 {
			t.Fatalf("export from %q via %q: %+v %v", scannedRoot, archiveRoot, result, err)
		}
		want := map[source.Locator]bool{
			{Path: filepath.Join(archiveRoot, loose)}:                     true,
			{Path: filepath.Join(archiveRoot, lost)}:                      true,
			{Archive: filepath.Join(archiveRoot, bundle), Member: member}: true,
		}
		err = inpx.New().Scan(ctx, source.Definition{Path: index, ArchiveRoot: archiveRoot}, func(entry source.Entry) error {
			if !want[entry.Location] {
				t.Fatalf("unexpected location: %+v", entry.Location)
			}
			delete(want, entry.Location)
			return nil
		})
		if err != nil || len(want) != 0 {
			t.Fatalf("re-read with missing locations %v: %v", want, err)
		}
	}
	readIndex := func() []byte {
		t.Helper()
		data, err := os.ReadFile(index)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	before := readIndex()
	enumerate := func(context.Context, string, bool, func(source.Entry) error) error {
		if err := os.Rename(root, filepath.Join(parent, "moved")); err != nil {
			t.Fatal(err)
		}
		return os.Mkdir(root, 0700)
	}
	if _, err := exportINPX(ctx, enumerate, aliasRoot, "comics", index, "", nil); err == nil {
		t.Fatal("accepted a root replaced during the export")
	}
	if !bytes.Equal(before, readIndex()) {
		t.Fatal("root change replaced previous index")
	}
	empty := func(context.Context, string, bool, func(source.Entry) error) error { return nil }
	if result, err := exportINPX(ctx, empty, aliasRoot, "comics", index, "", nil); err != nil || result.Records != 0 || bytes.Equal(before, readIndex()) {
		t.Fatalf("legitimate empty export: %+v %v", result, err)
	}
}

func writeINPXExportFixture(t *testing.T, filename, member, value string) {
	t.Helper()
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	w, err := archive.Create(member)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, value); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}
