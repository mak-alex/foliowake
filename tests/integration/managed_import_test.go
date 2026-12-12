package integration

import (
	"archive/zip"
	"bytes"
	"context"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/source"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type managedImportReply struct {
	catalog.Record
	Duplicate bool `json:"duplicate"`
}

func uploadManagedBook(t *testing.T, handler http.Handler, name string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	upload := multipart.NewWriter(&body)
	part, err := upload.CreateFormFile("files", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := upload.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/imports/books", &body)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("X-LibreShelf-Client", "integration")
	req.Header.Set("Content-Type", upload.FormDataContentType())
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, req)
	return out
}

func TestManualAndOPDSShareManagedBooksAndDeduplication(t *testing.T) {
	ctx := context.Background()
	app := newApp(t, t.TempDir())
	handler := httpapi.New(app)
	data := []byte("Книга для импорта\n\nЧитаемый текст из общей коллекции.")
	var first struct {
		Items []managedImportReply `json:"items"`
	}
	decodeResponse(t, uploadManagedBook(t, handler, "Первое имя.txt", data), &first)
	if len(first.Items) != 1 || first.Items[0].Duplicate || first.Items[0].Location.Archive == "" {
		t.Fatalf("нет сохранённого предпросмотра: %+v", first.Items)
	}
	archive := first.Items[0].Location.Archive
	var second struct {
		Items []managedImportReply `json:"items"`
	}
	decodeResponse(t, uploadManagedBook(t, handler, "Другая книга.txt", []byte("Вторая книга\n\nФайл с другим содержимым.")), &second)
	if len(second.Items) != 1 || second.Items[0].Location.Archive != archive {
		t.Fatalf("книги не попали в общий ZIP: %+v", second.Items)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		archive := zip.NewWriter(w)
		part, err := archive.Create("Совсем другое имя.txt")
		if err == nil {
			_, _ = part.Write(data)
		}
		_ = archive.Close()
	}))
	defer server.Close()
	def, err := app.SaveSource(source.Definition{ID: "feed-for-import", Kind: "opds", Name: "OPDS", URL: server.URL, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	entry := source.Entry{Key: "one", Format: "txt", Location: source.Locator{URL: server.URL + "/book"}}
	var duplicate managedImportReply
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/sources/"+def.ID+"/acquire", entry), &duplicate)
	if !duplicate.Duplicate || duplicate.ID != first.Items[0].ID || duplicate.Location.Archive != archive {
		t.Fatalf("совпадение по содержимому не найдено: %+v", duplicate)
	}
	for _, id := range []string{first.Items[0].ID, second.Items[0].ID} {
		if opened, err := app.OpenBook(ctx, id); err != nil || opened.ChapterCount == 0 {
			t.Fatalf("импортированная книга недоступна: %+v, %v", opened, err)
		}
	}
	zipfile, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer zipfile.Close()
	if len(zipfile.File) != 2 || !strings.Contains(zipfile.File[0].Name, "/") {
		t.Fatalf("повтор добавил лишнюю запись или нет каталога авторов: %+v", zipfile.File)
	}
}
