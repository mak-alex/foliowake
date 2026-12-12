package integration

import (
	"context"
	"libreshelf/catalog"
	"libreshelf/source"
	"libreshelf/source/inpx"
	"path/filepath"
	"testing"
)

type interruptedINPX struct {
	*inpx.Provider
	stop    int
	started source.ScanCursor
}

func (p *interruptedINPX) Scan(ctx context.Context, def source.Definition, yield func(source.Entry) error) error {
	seen := 0
	return p.Provider.Scan(ctx, def, func(entry source.Entry) error {
		if p.stop != 0 && seen >= p.stop {
			return context.Canceled
		}
		seen++
		return yield(entry)
	})
}

func (p *interruptedINPX) ScanFrom(ctx context.Context, def source.Definition, cursor source.ScanCursor, yield func(source.Entry, source.ScanCursor) error) error {
	p.started = cursor
	resumable := any(p.Provider).(source.ResumableProvider)
	return resumable.ScanFrom(ctx, def, cursor, func(entry source.Entry, progress source.ScanCursor) error {
		if p.stop != 0 && progress.Entries > p.stop {
			return context.Canceled
		}
		return yield(entry, progress)
	})
}

func TestInterruptedINPXResumesCommittedBatchAfterReopen(t *testing.T) {
	root := t.TempDir()
	index := filepath.Join(root, "catalog.inpx")
	makeINPX(t, index, 97)
	dir := filepath.Join(root, "profile")
	app := newApp(t, dir)
	settings := app.Config()
	settings.Indexing.BatchSize = 32
	if err := app.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	def := source.Definition{ID: "resume-inpx", Kind: "inpx", Path: index, Enabled: true}
	if _, err := app.SaveSource(def); err != nil {
		t.Fatal(err)
	}
	app.Sources = source.NewRegistry(&interruptedINPX{Provider: inpx.New(), stop: 35})
	job, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	if job = awaitJob(t, app, job); job.State != "cancelled" {
		t.Fatal(job)
	}
	page, err := app.Catalog.Search(t.Context(), catalog.Query{IncludeDeleted: true})
	if err != nil || page.Total != 32 {
		t.Fatalf("зафиксированная порция: %d, %v", page.Total, err)
	}
	if err = app.Close(); err != nil {
		t.Fatal(err)
	}
	app = newApp(t, dir)
	provider := &interruptedINPX{Provider: inpx.New()}
	app.Sources = source.NewRegistry(provider)
	job, err = app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	if job = awaitJob(t, app, job); job.State != "completed" {
		t.Fatal(job)
	}
	if provider.started.Entries != 32 || provider.started.Line != 32 {
		t.Fatalf("обход должен начаться после сохранённой порции: %+v", provider.started)
	}
	page, err = app.Catalog.Search(t.Context(), catalog.Query{IncludeDeleted: true, Limit: 100})
	if err != nil || page.Total != 97 {
		t.Fatalf("полный каталог: %d, %v", page.Total, err)
	}
	for _, record := range page.Items {
		if !record.IndexPresent {
			t.Fatalf("возобновление ошибочно исключило запись %s", record.ID)
		}
	}
}
