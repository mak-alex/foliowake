package service

import (
	"os"
	"path/filepath"
	"testing"

	"libreshelf/catalog"
	"libreshelf/source"
)

func TestFolderEnrichmentDuringSourceScan(t *testing.T) {
	ctx := t.Context()
	app, err := New(ctx, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	base := t.TempDir()
	const folder = "Подборка"
	root := filepath.Join(base, folder)
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	const fb2Start = `<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><description><title-info><book-title>`
	const fb2End = `</book-title><lang>ru</lang></title-info></description><body><section><p>Страница книги.</p></section></body></FictionBook>`
	const title = "Старое содержимое"
	const keep, move, archive, member = "stay.fb2", "move.fb2", "books.zip", "inside.fb2"
	for _, name := range []string{keep, move} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(fb2Start+title+fb2End), 0600); err != nil {
			t.Fatal(err)
		}
	}
	archivePath := filepath.Join(root, archive)
	writeOverlayZIP(t, archivePath, map[string]string{member: fb2Start + title + fb2End})
	def, err := app.SaveSource(source.Definition{Path: base, Kind: "files", Enabled: true, Recursive: true, INPXFolders: []string{folder}})
	if err != nil {
		t.Fatal(err)
	}
	scan := func(t *testing.T) {
		t.Helper()
		job, err := app.ScanSource(def.ID)
		if err != nil {
			t.Fatal(err)
		}
		if done, err := app.Jobs.Wait(ctx, job.ID); err != nil || done.State != "completed" {
			t.Fatalf("обход источника: %+v %v", done, err)
		}
	}
	scan(t)
	for _, tc := range []struct {
		name, key, state, availability string
		action                         func(*testing.T)
	}{
		{name: "неизменный обход", key: "file:" + folder + "/" + keep, state: "enriched", availability: "present"},
		{name: "переименование", key: "file:" + folder + "/" + move, state: "basic", availability: "missing", action: func(t *testing.T) {
			if err := os.Rename(filepath.Join(root, move), filepath.Join(root, "renamed.fb2")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "замена книги внутри ZIP", key: "zip:" + folder + "/" + archive + "\x00" + member, state: "basic", availability: "present", action: func(t *testing.T) {
			writeOverlayZIP(t, archivePath, map[string]string{member: fb2Start + "Второе содержимое" + fb2End})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := catalog.ID(def.ID, tc.key)
			interleave := func(commit func() error) error {
				if tc.action != nil {
					tc.action(t)
				}
				scan(t)
				return commit()
			}
			if failed, err := app.enrichFolderBook(ctx, def.ID, root, id, interleave); err != nil || failed {
				t.Fatalf("извлечение сведений: %t %v", failed, err)
			}
			record, err := app.Catalog.Get(ctx, id)
			if err != nil || record.IndexPresent != (tc.availability == "present") || record.Availability != tc.availability ||
				record.MetadataState != tc.state || (record.Metadata.Title == title) != (tc.state == "enriched") {
				t.Fatalf("сведения после обхода: present=%t, availability=%s, state=%s, title=%q, err=%v",
					record.IndexPresent, record.Availability, record.MetadataState, record.Metadata.Title, err)
			}
		})
	}
}
