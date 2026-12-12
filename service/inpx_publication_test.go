package service

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"libreshelf/source"
	"libreshelf/source/inpx"
)

func TestINPXPublicationPreservesSnapshotUntilAtomicCommit(t *testing.T) {
	ctx := t.Context()
	app, err := New(ctx, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.MarkArchiveActivity()
	folder := t.TempDir()
	def, err := app.SaveSource(source.Definition{Kind: "files", Path: folder, Enabled: true, MaintainINPX: true})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(app.DataDir, "indices", inpxIndexKey(ctx, def.ID))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "books.inpx")
	if _, err := ExportINPX(ctx, app.Catalog, folder, "books", output, def.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(output+".json", 0700); err != nil {
		t.Fatal(err)
	}
	snapshot := func() []byte {
		t.Helper()
		index, err := app.OpenSourceINPX(ctx, def.ID, "books")
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(index)
		if err := errors.Join(err, index.Close()); err != nil {
			t.Fatal(err)
		}
		return body
	}
	legacy := snapshot()
	rootKey := inpxPublicationRootKey(folder)
	control := inpxExportControl{checkpoint: ctx.Err, stamp: rootKey + ":0"}
	export := func() error {
		t.Helper()
		_, err := exportINPX(ctx, app.Catalog.EnumerateINPX, folder, "books", output, def.ID, &control)
		return err
	}
	failed := errors.New("ошибка публикации")
	control.publish = func(func() error) error { return failed }
	if err := export(); !errors.Is(err, failed) || !bytes.Equal(snapshot(), legacy) {
		t.Fatalf("при сбое потеряна прежняя публикация: %v", err)
	}
	for _, change := range []struct {
		name  string
		apply func() error
	}{
		{"отключение", func() error { return app.SetSourceINPX(ctx, def.ID, false) }},
		{"перепривязка", func() error {
			rebound := def
			rebound.Path = t.TempDir()
			_, err := app.SaveSource(rebound)
			return err
		}},
	} {
		t.Run(change.name, func(t *testing.T) {
			atCommit := make(chan struct{})
			commitAllowed := make(chan struct{})
			done := make(chan error, 1)
			control.publish = func(commit func() error) error {
				close(atCommit)
				<-commitAllowed
				return app.publishSourceINPX(ctx, def, commit)
			}
			go func() { done <- export() }()
			select {
			case <-atCommit:
			case err := <-done:
				t.Fatalf("архив не дошёл до публикации: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			err := change.apply()
			close(commitAllowed)
			if err != nil {
				t.Fatal(err)
			}
			if err := <-done; !errors.Is(err, errINPXSourceChanged) || !bytes.Equal(snapshot(), legacy) {
				t.Fatalf("устаревший экспорт заменил последнюю публикацию: %v", err)
			}
			if _, err := app.SaveSource(def); err != nil {
				t.Fatal(err)
			}
		})
	}

	openBeforeCommit, err := app.OpenSourceINPX(ctx, def.ID, "books")
	if err != nil {
		t.Fatal(err)
	}
	defer openBeforeCommit.Close()
	control.publish = func(commit func() error) error { return app.publishSourceINPX(ctx, def, commit) }
	if err := export(); err != nil || bytes.Equal(snapshot(), legacy) || !inpxPublishedCurrent(output, rootKey, 0) {
		t.Fatalf("не удалось опубликовать единый архив без файла рядом: %v", err)
	}
	latest := snapshot()
	archive, err := zip.NewReader(bytes.NewReader(latest), int64(len(latest)))
	if err != nil || archive.Comment != "foliowake-managed-inpx-v1" {
		t.Fatalf("старый генератор не сможет обновить опубликованный INPX: %v", err)
	}
	entries := 0
	for _, file := range archive.File {
		if file.Name == inpx.PublicationEntry {
			entries++
			if file.UncompressedSize64 > inpx.MaxPublicationBytes {
				t.Fatal("служебная отметка INPX превышает допустимый размер")
			}
		}
	}
	if entries != 1 {
		t.Fatalf("ожидалась одна публикационная отметка, найдено %d", entries)
	}
	if err := inpx.New().Scan(ctx, source.Definition{Path: output, ArchiveRoot: folder}, func(source.Entry) error {
		return errors.New("служебная отметка прочитана как книга")
	}); err != nil {
		t.Fatal(err)
	}
	stillReadable, err := io.ReadAll(openBeforeCommit)
	if err != nil || !bytes.Equal(stillReadable, legacy) {
		t.Fatalf("замена индекса прервала скачивание прежней версии: %v", err)
	}
}

func TestINPXCommitSerializesWithSourceChanges(t *testing.T) {
	ctx := t.Context()
	app, err := New(ctx, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.MarkArchiveActivity()
	def, err := app.SaveSource(source.Definition{Kind: "files", Path: t.TempDir(), Enabled: true, MaintainINPX: true})
	if err != nil {
		t.Fatal(err)
	}
	committing, release := make(chan struct{}), make(chan struct{})
	published, disabled := make(chan error, 1), make(chan error, 1)
	go func() {
		published <- app.publishSourceINPX(ctx, def, func() error {
			close(committing)
			<-release
			return nil
		})
	}()
	<-committing
	setting := make(chan struct{})
	go func() {
		close(setting)
		disabled <- app.SetSourceINPX(ctx, def.ID, false)
	}()
	<-setting
	select {
	case err := <-disabled:
		close(release)
		t.Fatalf("отключение вернулось до завершения публикации: %v", err)
	case <-time.After(50 * time.Millisecond):
		close(release)
	}
	if err := <-published; err != nil {
		t.Fatal(err)
	}
	if err := <-disabled; err != nil {
		t.Fatal(err)
	}
}
