package integration

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/jobs"
	"libreshelf/source"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHTTPMixedUploadCanRetrySavedSource(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	root := t.TempDir()
	indexPath := filepath.Join(root, "catalog.inpx")
	makeINPX(t, indexPath, 1)
	index, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	book, err := writer.Create("1.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := book.Write([]byte("Книга из архива")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	standalone := []byte("Отдельная книга")
	app := newApp(t, filepath.Join(root, "data"))
	workerStarted := make(chan struct{})
	releaseWorkers := make(chan struct{})
	for range app.Config().Indexing.Workers {
		if _, err := app.Jobs.Submit("test", "Занять исполнителя", "", func(jobCtx context.Context, _ *jobs.Progress) error {
			select {
			case workerStarted <- struct{}{}:
			case <-jobCtx.Done():
				return jobCtx.Err()
			}
			select {
			case <-releaseWorkers:
				return nil
			case <-jobCtx.Done():
				return jobCtx.Err()
			}
		}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-workerStarted:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	queued := []string{}
	for range 1000 {
		job, err := app.Jobs.Submit("test", "Заполнить очередь", "", func(context.Context, *jobs.Progress) error { return nil })
		if errors.Is(err, jobs.ErrQueueFull) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		queued = append(queued, job.ID)
	}
	if len(queued) < 2 || len(queued) == 1000 {
		t.Fatalf("не удалось подготовить заполненную очередь: %d заданий", len(queued))
	}
	if err := app.Jobs.Control(queued[0], "cancel"); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(app)
	response := multipartRequest(t, handler, map[string][]byte{"catalog.inpx": index, "books.zip": archive.Bytes(), "loose.txt": standalone})
	if response.Code != http.StatusAccepted {
		t.Fatalf("частично запущенный импорт: HTTP %d, %s", response.Code, response.Body.String())
	}
	var imported struct {
		Source  source.Definition   `json:"source"`
		Job     jobs.Snapshot       `json:"job"`
		Sources []source.Definition `json:"sources"`
		Jobs    []jobs.Snapshot     `json:"jobs"`
		Pending []struct {
			SourceID string `json:"source_id"`
			Error    string `json:"error"`
			RetryURL string `json:"retry_url"`
		} `json:"pending_scans"`
	}
	decodeResponse(t, response, &imported)
	if len(imported.Sources) != 2 || len(imported.Jobs) != 1 || len(imported.Pending) != 1 || imported.Source.ID != imported.Sources[0].ID || imported.Job.ID != imported.Jobs[0].ID {
		t.Fatalf("ответ не различает сохранённые источники и запущенные задания: %+v", imported)
	}
	pending := imported.Pending[0]
	if pending.SourceID != imported.Sources[1].ID || pending.Error == "" || pending.RetryURL != "/api/v1/sources/"+pending.SourceID+"/scan" {
		t.Fatalf("неполное описание повторного запуска: %+v", pending)
	}
	if err := app.Jobs.Control(queued[1], "cancel"); err != nil {
		t.Fatal(err)
	}
	var restarted, repeated jobs.Snapshot
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, pending.RetryURL, nil), &restarted)
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, pending.RetryURL, nil), &repeated)
	if restarted.SourceID != pending.SourceID || restarted.ID == "" || restarted.ID != repeated.ID {
		t.Fatalf("повтор создал другой источник или задание: %+v / %+v", restarted, repeated)
	}
	close(releaseWorkers)
	for _, job := range []jobs.Snapshot{imported.Job, restarted} {
		if state := awaitJob(t, app, job); state.State != "completed" {
			t.Fatal(state)
		}
	}
	page, err := app.Catalog.Search(ctx, catalog.Query{Availability: "present"})
	if err != nil || page.Total != 2 {
		t.Fatalf("книги после восстановления импорта: %+v, %v", page, err)
	}
	imports, err := os.ReadDir(filepath.Join(app.DataDir, "imports"))
	if err != nil || len(imports) != 1 || len(app.Config().Sources) != 2 {
		t.Fatalf("повтор создал новые копии или источники: %+v, %v", imports, err)
	}
	saved, err := os.ReadFile(filepath.Join(imported.Sources[1].Path, "loose.txt"))
	if err != nil || !bytes.Equal(saved, standalone) {
		t.Fatalf("отдельная книга не сохранилась до повторного запуска: %v", err)
	}
}
