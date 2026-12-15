package integration

import (
	"bytes"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/service"
	"libreshelf/source"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func submitBackup(t *testing.T, api http.Handler, path string, content []byte, target string, mode ...string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("target", target); err != nil {
		t.Fatal(err)
	}
	if len(mode) > 0 {
		if err := form.WriteField("mode", mode[0]); err != nil {
			t.Fatal(err)
		}
	}
	file, err := form.CreateFormFile("backup", "libreshelf-backup.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://localhost"+path, &body)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("X-LibreShelf-Client", "integration")
	response := httptest.NewRecorder()
	api.ServeHTTP(response, req)
	return response
}

func TestBackupHTTPDownloadInspectAndRestore(t *testing.T) {
	root := t.TempDir()
	app := newApp(t, filepath.Join(root, "profile"))
	entry := source.Entry{SourceID: "test", Key: "ref", Format: "txt", Location: source.Locator{Path: filepath.Join(root, "book.txt")}}
	if err := app.Catalog.UpsertBatch(t.Context(), []source.Entry{entry}, 0); err != nil {
		t.Fatal(err)
	}
	id := catalog.ID(entry.SourceID, entry.Key)
	note, err := app.Catalog.AddAnnotation(t.Context(), id, catalog.Annotation{Kind: "note", Text: "Восстанавливаемая заметка"})
	if err != nil {
		t.Fatal(err)
	}
	shelf, err := app.Catalog.SaveCollection(t.Context(), catalog.Collection{Name: "Для учёбы"})
	if err != nil {
		t.Fatal(err)
	}
	notebook, err := app.Catalog.SaveStudyNote(t.Context(), shelf.ID, "", "Конспект", "Сохранённый текст", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	api := httpapi.New(app)
	download := apiRequest(t, api, http.MethodGet, "/api/v1/backup", nil)
	if download.Code != http.StatusOK || !strings.Contains(download.Header().Get("Content-Disposition"), "attachment") || download.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("скачивание копии: HTTP %d, заголовки %v", download.Code, download.Header())
	}
	content := download.Body.Bytes()
	var summary service.BackupSummary
	decodeResponse(t, submitBackup(t, api, "/api/v1/backup/inspect", content, ""), &summary)
	if summary.Annotations != 1 || summary.Books != 1 {
		t.Fatalf("состав копии: %+v", summary)
	}
	target := filepath.Join(root, "restored profile")
	decodeResponse(t, submitBackup(t, api, "/api/v1/backup/restore", content, target), &summary)
	restored := newApp(t, target)
	got, err := restored.Catalog.GetAnnotation(t.Context(), note.ID)
	if err != nil || got.Text != note.Text {
		t.Fatalf("восстановленная заметка: %+v, %v", got, err)
	}
	gotNotebook, err := restored.Catalog.StudyNote(t.Context(), shelf.ID, notebook.ID)
	if err != nil || gotNotebook.Body != notebook.Body || gotNotebook.Revision != notebook.Revision {
		t.Fatalf("восстановленный конспект: %+v, %v", gotNotebook, err)
	}
	if response := submitBackup(t, api, "/api/v1/backup/restore", content, target); response.Code < 400 {
		t.Fatalf("повторная операция заменила существующий профиль: HTTP %d", response.Code)
	}
	got.Text = "Более поздняя запись"
	if _, err := restored.Catalog.UpdateAnnotation(t.Context(), note.ID, got); err != nil {
		t.Fatal(err)
	}
	editedNotebook, err := restored.Catalog.SaveStudyNote(t.Context(), shelf.ID, notebook.ID, notebook.Title, "Правка после восстановления", "", notebook.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err := restored.Close(); err != nil {
		t.Fatal(err)
	}
	var preview service.RestorePreview
	decodeResponse(t, submitBackup(t, api, "/api/v1/backup/inspect", content, target), &preview)
	if !preview.TargetExists || preview.Conflicts.Annotations != 1 {
		t.Fatalf("конфликт не виден в предпросмотре: %+v", preview)
	}
	decodeResponse(t, submitBackup(t, api, "/api/v1/backup/restore", content, target, "merge"), &preview)
	restored = newApp(t, target)
	merged, err := restored.Catalog.GetAnnotation(t.Context(), note.ID)
	if err != nil || merged.Text != got.Text || preview.PreviousProfile == "" {
		t.Fatalf("слияние заметки: %+v, %v, прежний профиль %q", merged, err, preview.PreviousProfile)
	}
	gotNotebook, err = restored.Catalog.StudyNote(t.Context(), shelf.ID, notebook.ID)
	if err != nil || gotNotebook.Body != editedNotebook.Body || gotNotebook.Revision != editedNotebook.Revision {
		t.Fatalf("слияние затёрло текущий конспект: %+v, %v", gotNotebook, err)
	}
}
