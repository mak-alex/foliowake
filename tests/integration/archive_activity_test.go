package integration

import (
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/source"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHTTPForegroundActivityOnlyForInteractiveRequests(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, activity string
		crossSite, unauthenticated   bool
		status, workers              int
	}{
		{name: "фоновый опрос", path: "/jobs", workers: 3},
		{name: "активное чтение", path: "/jobs", activity: "reading", workers: 2},
		{name: "выдача по умолчанию", path: "/books", workers: 3},
		{name: "действие в каталоге", path: "/books", activity: "catalog", workers: 2},
		{name: "поиск книг", path: "/books?q=%D0%9B%D0%B5%D0%BC", workers: 2},
		{name: "формально непустой запрос", path: "/books?q=%23%20", workers: 3},
		{name: "фоновый пересчёт поиска", path: "/books?q=abc", activity: "background", workers: 3},
		{name: "поиск в текстах", path: "/text-search?q=abc", workers: 2},
		{name: "повторный фоновый поиск в текстах", path: "/text-search?q=abc", activity: "background", workers: 3},
		{name: "открытие книги", method: http.MethodPost, path: "/books/{book}/open", workers: 2},
		{name: "получение главы", path: "/reader/{session}/chapters/0", workers: 2},
		{name: "неизвестная глава", path: "/reader/{session}/chapters/999", status: http.StatusBadRequest, workers: 3},
		{name: "отсутствует авторизация", path: "/jobs", activity: "reading", unauthenticated: true, status: http.StatusUnauthorized, workers: 3},
		{name: "запрос другого сайта", path: "/jobs", activity: "reading", crossSite: true, status: http.StatusForbidden, workers: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newApp(t, t.TempDir())
			path := tc.path
			if strings.Contains(path, "{") {
				filename := filepath.Join(t.TempDir(), "Проверка активности.txt")
				if err := os.WriteFile(filename, []byte("Текст проверочной главы."), 0600); err != nil {
					t.Fatal(err)
				}
				location := source.Locator{Path: filename}
				if strings.Contains(path, "{book}") {
					entry := source.Entry{SourceID: "local", Key: "activity", Availability: "present", Format: "txt", Location: location, Metadata: book.Metadata{Title: "Проверка активности"}}
					if err := app.Catalog.UpsertBatch(t.Context(), []source.Entry{entry}, 0); err != nil {
						t.Fatal(err)
					}
					path = strings.Replace(path, "{book}", catalog.ID(entry.SourceID, entry.Key), 1)
				} else {
					session, err := app.Reader.Open(t.Context(), location, "txt")
					if err != nil {
						t.Fatal(err)
					}
					path = strings.Replace(path, "{session}", session.ID, 1)
				}
			}
			if tc.unauthenticated {
				settings := app.Config()
				settings.Server.AllowRemote = true
				settings.Server.Token = "test-archive-activity-token-1234"
				if err := app.SaveSettings(settings); err != nil {
					t.Fatal(err)
				}
			}
			request := httptest.NewRequestWithContext(t.Context(), tc.method, "http://localhost/api/v1"+path, nil)
			request.RemoteAddr = "127.0.0.1:12345"
			request.Header.Set("X-LibreShelf-Client", "integration")
			request.Header.Set("X-LibreShelf-Activity", tc.activity)
			if tc.crossSite {
				request.Header.Set("Sec-Fetch-Site", "cross-site")
			}
			response := httptest.NewRecorder()
			httpapi.New(app).ServeHTTP(response, request)
			status := tc.status
			if status == 0 {
				status = http.StatusOK
			}
			if response.Code != status {
				t.Fatalf("HTTP %d вместо %d: %s", response.Code, status, response.Body)
			}
			job, err := app.EnrichAdaptiveArchives("", 1, 3)
			if err != nil || job.ArchiveWorkers != tc.workers {
				t.Fatalf("состояние активности дало %d исполнителей вместо %d: %v", job.ArchiveWorkers, tc.workers, err)
			}
		})
	}
}
