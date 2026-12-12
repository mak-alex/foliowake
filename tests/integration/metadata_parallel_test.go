package integration

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/format"
	"libreshelf/format/fb2"
	"libreshelf/httpapi"
	"libreshelf/jobs"
	"libreshelf/metadata"
	"libreshelf/reader"
	"libreshelf/registry"
	"libreshelf/source"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type gatedArchiveMetadata struct {
	*fb2.Handler
	started chan string
	release chan struct{}
}

func (g *gatedArchiveMetadata) ReadMetadata(ctx context.Context, input io.Reader) (*book.Document, error) {
	doc, err := g.Handler.ReadMetadata(ctx, input)
	if err != nil {
		return nil, err
	}
	select {
	case g.started <- doc.Metadata.Title:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-g.release:
		return doc, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type archiveMetadataProvider struct{ calls atomic.Int64 }

func (*archiveMetadataProvider) ID() string { return "archive-test" }
func (p *archiveMetadataProvider) Search(context.Context, book.Metadata) ([]metadata.Candidate, error) {
	p.calls.Add(1)
	return nil, nil
}
func (*archiveMetadataProvider) Cover(context.Context, metadata.Candidate) ([]byte, string, error) {
	return nil, "", nil
}

func TestHTTPArchiveMetadataPausesAndCancelsParallelLocalLanes(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	app := newApp(t, filepath.Join(root, "profile"))
	settings := app.Config()
	settings.Network.AllowRemoteMetadata = true
	if err := app.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	provider := &archiveMetadataProvider{}
	app.Metadata = registry.New[metadata.Provider]()
	if err := app.Metadata.Register(provider); err != nil {
		t.Fatal(err)
	}
	gate := &gatedArchiveMetadata{Handler: fb2.New(format.Options{}), started: make(chan string, 10), release: make(chan struct{}, 10)}
	formats := format.NewRegistry()
	if err := formats.Register(gate); err != nil {
		t.Fatal(err)
	}
	manager, err := reader.New(formats, app.Resolver, reader.Options{CacheDir: filepath.Join(root, "documents")})
	if err != nil {
		t.Fatal(err)
	}
	app.Reader.Close()
	app.Reader = manager
	const sourceID = "archives"
	var entries []source.Entry
	for _, area := range []string{"a", "b"} {
		var data bytes.Buffer
		writer := zip.NewWriter(&data)
		path := filepath.Join(root, area+".zip")
		for _, leaf := range []string{"0-del", "1-first", "2-next"} {
			key := area + leaf
			member := key + ".fb2"
			body, err := writer.Create(member)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(body, `<FictionBook><description><title-info><book-title>`+key+`</book-title><lang>ru</lang><annotation><p>Описание.</p></annotation></title-info><publish-info><isbn>9780140328721</isbn></publish-info></description><body><section><p>Текст.</p></section></body></FictionBook>`); err != nil {
				t.Fatal(err)
			}
			entries = append(entries, source.Entry{SourceID: sourceID, Key: key, Format: "fb2", Availability: "present", Location: source.Locator{Archive: path, Member: member}, IndexDeleted: leaf == "0-del"})
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Catalog.UpsertBatch(ctx, entries, 1); err != nil {
		t.Fatal(err)
	}
	api := httpapi.New(app)
	start := func() jobs.Snapshot {
		t.Helper()
		var job jobs.Snapshot
		decodeResponse(t, apiRequest(t, api, http.MethodPost, "/api/v1/maintenance/enrich", map[string]int{"limit": 4, "archive_workers": 2}), &job)
		return job
	}
	control := func(job jobs.Snapshot, action string) {
		t.Helper()
		var state jobs.Snapshot
		decodeResponse(t, apiRequest(t, api, http.MethodPost, "/api/v1/jobs/"+job.ID+"/"+action, nil), &state)
	}
	started := func(suffix string) {
		t.Helper()
		seen := map[string]bool{}
		for range 2 {
			select {
			case title := <-gate.started:
				seen[title] = true
			case <-time.After(3 * time.Second):
				t.Fatalf("два архива не обрабатываются параллельно: %v", seen)
			}
		}
		if !seen["a"+suffix] || !seen["b"+suffix] {
			t.Fatalf("порядок внутри архивов нарушен: %v", seen)
		}
	}
	for _, invalid := range []any{4, 0, nil, 2.5} {
		if bad := apiRequest(t, api, http.MethodPost, "/api/v1/maintenance/enrich", map[string]any{"archive_workers": invalid}); bad.Code != http.StatusBadRequest {
			t.Fatalf("недопустимое число архивов %v: HTTP %d", invalid, bad.Code)
		}
	}
	job := start()
	started("1-first")
	if duplicate := start(); duplicate.ID != job.ID {
		t.Fatalf("повторный запрос создал задачу %s вместо %s", duplicate.ID, job.ID)
	}
	control(job, "pause")
	gate.release <- struct{}{}
	gate.release <- struct{}{}
	deadline := time.Now().Add(3 * time.Second)
	for {
		paused, err := app.Jobs.Get(job.ID)
		if err != nil || time.Now().After(deadline) {
			t.Fatalf("пауза не дождалась завершения начатых книг: %+v, %v", paused, err)
		}
		if paused.State == "paused" && paused.Processed == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case title := <-gate.started:
		t.Fatalf("во время паузы начата обработка %s", title)
	case <-time.After(150 * time.Millisecond):
	}
	control(job, "resume")
	started("2-next")
	control(job, "cancel")
	if done := awaitJob(t, app, job); done.State != "cancelled" || done.Processed != 2 || done.Total != 4 {
		t.Fatalf("подтверждённые результаты отменённой задачи: %+v", done)
	}
	job = start()
	started("2-next")
	gate.release <- struct{}{}
	gate.release <- struct{}{}
	if done := awaitJob(t, app, job); done.State != "completed" || done.Processed != 2 || done.Total != 2 {
		t.Fatalf("результат повторного запуска: %+v", done)
	}
	if provider.calls.Load() != 0 {
		t.Fatal("архивная задача обратилась к сетевому поставщику")
	}
	for _, entry := range entries {
		record, err := app.Catalog.Get(ctx, catalog.ID(sourceID, entry.Key))
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(entry.Key, "0-del") {
			if record.MetadataState != "basic" || record.Metadata.Description != "" {
				t.Fatalf("помеченная DEL книга обогащена: %+v", record)
			}
		} else if record.MetadataState != "enriched" || record.Metadata.Description != "Описание." {
			t.Fatalf("описание не зафиксировано: %+v", record)
		}
	}
}

func TestHTTPAdaptiveArchiveMetadataReportsInitialEffectiveLimit(t *testing.T) {
	app := newApp(t, t.TempDir())
	api := httpapi.New(app)
	for _, options := range []map[string]any{
		{"adaptive_archive_workers": true},
		{"archive_workers": 1, "adaptive_archive_workers": true},
		{"archive_workers": 2, "adaptive_archive_workers": true},
		{"archive_workers": 3, "adaptive_archive_workers": nil},
		{"archive_workers": 3, "adaptive_archive_workers": "true"},
	} {
		response := apiRequest(t, api, http.MethodPost, "/api/v1/maintenance/enrich", options)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("принят недопустимый режим %v: HTTP %d", options, response.Code)
		}
	}
	start := func(adaptive bool, wantLimit int) {
		t.Helper()
		var snapshot jobs.Snapshot
		decodeResponse(t, apiRequest(t, api, http.MethodPost, "/api/v1/maintenance/enrich", map[string]any{
			"archive_workers": 3, "adaptive_archive_workers": adaptive,
		}), &snapshot)
		if snapshot.ArchiveWorkers != wantLimit || snapshot.AdaptiveArchiveWorkers != adaptive || snapshot.ArchiveWorkersActive != 0 {
			t.Fatalf("начальный предел архивной задачи: %+v", snapshot)
		}
		if done := awaitJob(t, app, snapshot); done.State != "completed" {
			t.Fatalf("пустая архивная задача: %+v", done)
		}
	}
	start(true, 3)
	app.MarkArchiveActivity()
	start(true, 2)
	start(false, 3)
}
