package integration

import (
	"bytes"
	"context"
	"database/sql"
	"image"
	"image/color"
	"image/png"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/metadata"
	"libreshelf/registry"
	"libreshelf/service"
	"libreshelf/source"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type metadataFixture struct {
	started chan struct{}
	resume  chan struct{}
	images  map[string][]byte
}

func (p *metadataFixture) ID() string { return "fixture" }

func (p *metadataFixture) Search(context.Context, book.Metadata) ([]metadata.Candidate, error) {
	results := []metadata.Candidate{}
	for _, name := range []string{"auto", "manual", "replacement"} {
		results = append(results, metadata.Candidate{
			ID: name, Provider: p.ID(), SourceURL: "https://example.invalid/" + name,
			Metadata: book.Metadata{Title: "Заголовок · " + name, Description: "Описание · " + name},
			CoverURL: "https://example.invalid/cover/" + name, ExactISBN: name == "auto", Confidence: 1,
		})
	}
	return results, nil
}

func (p *metadataFixture) Cover(ctx context.Context, candidate metadata.Candidate) ([]byte, string, error) {
	if candidate.ID == "auto" && p.started != nil {
		close(p.started)
		select {
		case <-p.resume:
		case <-ctx.Done():
			return nil, "", ctx.Err()
		}
	}
	return p.images[candidate.ID], "image/png", nil
}

func newMetadataFixture(t *testing.T) *metadataFixture {
	t.Helper()
	p := &metadataFixture{images: map[string][]byte{}}
	for name, shade := range map[string]uint8{"auto": 64, "manual": 128, "replacement": 192} {
		pixel := image.NewRGBA(image.Rect(0, 0, 1, 1))
		pixel.SetRGBA(0, 0, color.RGBA{R: shade, A: 255})
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, pixel); err != nil {
			t.Fatal(err)
		}
		p.images[name] = encoded.Bytes()
	}
	return p
}

func registerMetadataFixture(t *testing.T, app *service.App, fixture *metadataFixture) {
	t.Helper()
	app.Metadata = registry.New[metadata.Provider]()
	if err := app.Metadata.Register(fixture); err != nil {
		t.Fatal(err)
	}
}

func newMetadataTestApp(t *testing.T) (*service.App, string) {
	t.Helper()
	root := t.TempDir()
	file := filepath.Join(root, "book.txt")
	if err := os.WriteFile(file, []byte("Книга для проверки сохранения метаданных."), 0600); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, filepath.Join(root, "data"))
	settings := app.Config()
	settings.Network.AllowRemoteMetadata = true
	settings.Indexing.ExtractVisibleCovers = false
	if err := app.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	scanSource(t, app, source.Definition{ID: "fixture", Kind: "files", Path: file, Enabled: true})
	id := catalog.ID("fixture", "file:book.txt")
	if err := app.Catalog.SetMetadata(context.Background(), id, book.Metadata{Title: "Исходная книга", ISBN: "9780140328721"}, false); err != nil {
		t.Fatal(err)
	}
	return app, id
}

func TestBackgroundMetadataPreservesLaterManualEdits(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	app, id := newMetadataTestApp(t)
	fixture := newMetadataFixture(t)
	fixture.started, fixture.resume = make(chan struct{}), make(chan struct{})
	registerMetadataFixture(t, app, fixture)
	job, err := app.EnrichBook(id)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-fixture.started:
	case <-ctx.Done():
		t.Fatal("фоновая загрузка обложки не началась")
	}
	manual, err := app.ApplyMetadata(ctx, id, "manual", []string{"title", "description", "cover"})
	if err != nil {
		t.Fatal(err)
	}
	manual.Metadata.Title = "Ручное название"
	if err := app.Catalog.SetMetadata(ctx, id, manual.Metadata, true); err != nil {
		t.Fatal(err)
	}
	close(fixture.resume)
	if done, err := app.Jobs.Wait(ctx, job.ID); err != nil || done.State != "completed" {
		t.Fatalf("фоновое обогащение завершилось ошибкой: %+v, %v", done, err)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	app = newApp(t, app.DataDir)
	current, err := app.Catalog.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	data, mime, err := app.Cover(ctx, id)
	if err != nil || mime != "image/png" || !bytes.Equal(data, fixture.images["manual"]) {
		t.Errorf("фоновая операция заменила явно принятую обложку: %s, %v", mime, err)
	}
	if current.Metadata.Title != "Ручное название" || current.Metadata.Description != "Описание · manual" || current.MetadataSource != "manual" || current.CoverSource != "https://example.invalid/manual" || current.CoverPath != manual.CoverPath {
		t.Errorf("фоновая операция заменила ручные сведения или их происхождение: %+v", current)
	}
}

func TestRejectedMetadataApplyPreservesPublishedCover(t *testing.T) {
	ctx := context.Background()
	app, id := newMetadataTestApp(t)
	fixture := newMetadataFixture(t)
	registerMetadataFixture(t, app, fixture)
	if _, err := app.MetadataCandidates(ctx, id); err != nil {
		t.Fatal(err)
	}
	basis, err := app.ApplyMetadata(ctx, id, "manual", []string{"title", "description", "cover"})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	dir := app.DataDir
	db, err := sql.Open("sqlite", filepath.Join(dir, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, triggerErr := db.ExecContext(ctx, `CREATE TRIGGER reject_metadata_replacement
		BEFORE UPDATE OF metadata_source ON books
		WHEN NEW.metadata_source = 'https://example.invalid/replacement'
		BEGIN SELECT RAISE(ABORT, 'проверочный отказ фиксации метаданных'); END`)
	if closeErr := db.Close(); triggerErr != nil || closeErr != nil {
		t.Fatalf("подготовка отказа: %v, %v", triggerErr, closeErr)
	}
	app = newApp(t, dir)
	registerMetadataFixture(t, app, fixture)
	if _, err := app.MetadataCandidates(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := app.ApplyMetadata(ctx, id, "replacement", []string{"title", "description", "cover"}); err == nil || !strings.Contains(err.Error(), "проверочный отказ") {
		t.Fatalf("запись должна завершиться отказом базы: %v", err)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	app = newApp(t, dir)
	current, err := app.Catalog.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if current.Metadata.Title != basis.Metadata.Title || current.Metadata.Description != basis.Metadata.Description || current.MetadataSource != basis.MetadataSource || current.CoverSource != basis.CoverSource || current.CoverPath != basis.CoverPath {
		t.Errorf("отклонённое изменение частично применено: %+v", current)
	}
	data, mime, err := app.Cover(ctx, id)
	if err != nil || mime != "image/png" || !bytes.Equal(data, fixture.images["manual"]) {
		t.Errorf("отклонённое изменение заменило опубликованный файл: %s, %v", mime, err)
	}
}
