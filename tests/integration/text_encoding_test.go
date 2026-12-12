package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/jobs"
	"libreshelf/service"
	"libreshelf/source"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBookTextEncodingPreviewIsReadOnlyAndSavedOverrideSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	path := filepath.Join(root, "source.text")
	const original = "Привет из книги.\n\n    Следующая  строка."
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(root, "data")
	app := newApp(t, dataDir)
	scanSource(t, app, source.Definition{Kind: "files", ID: "text", Enabled: true, Path: path})
	id := catalog.ID("text", "file:source.text")
	handler := httpapi.New(app)
	base := "/api/v1/books/" + id
	var preview struct {
		Encoding         string `json:"encoding"`
		ResolvedEncoding string `json:"resolved_encoding"`
		Sample           string `json:"sample"`
		ContentID        string `json:"content_id"`
	}
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, base+"/text-encoding/preview", map[string]string{"encoding": "utf-8"}), &preview)
	if preview.Sample != original {
		t.Fatalf("предпросмотр изменил пробелы и переносы: %q", preview.Sample)
	}
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, base+"/text-encoding/preview", map[string]string{"encoding": "windows-1251"}), &preview)
	if preview.Encoding != "windows-1251" || preview.ResolvedEncoding != "windows-1251" || preview.Sample == "" || strings.Contains(preview.Sample, "Привет") || preview.ContentID == "" {
		t.Fatalf("предпросмотр не использует выбранную кодировку: %+v", preview)
	}
	initial, err := app.Catalog.Get(ctx, id)
	if err != nil || initial.State.Status != "unread" || initial.State.Position.ContentID != "" {
		t.Fatalf("предпросмотр изменил состояние чтения: %+v, %v", initial.State, err)
	}
	var untouched map[string]any
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, base, nil), &untouched)
	if stored := untouched["text_encoding"]; stored != nil && stored != "" {
		t.Fatalf("предпросмотр сохранил выбор: %v", stored)
	}
	var earlier service.ReadingSession
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, base+"/open", nil), &earlier)
	if earlier.ContentID == preview.ContentID {
		t.Fatal("разный результат декодирования получил один ContentID")
	}
	position := book.Position{ContentID: earlier.ContentID, Offset: 7, Fraction: 0.2, Quote: "из книги"}
	var saved catalog.Record
	decodeResponse(t, apiRequest(t, handler, http.MethodPatch, base+"/state", catalog.StatePatch{Position: &position}), &saved)
	var indexing jobs.Snapshot
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/text-index", map[string][]string{"book_ids": {id}}), &indexing)
	if done := awaitJob(t, app, indexing); done.State != "completed" {
		t.Fatal(done)
	}
	if page, err := app.SearchText(ctx, "привет", catalog.TextScope{}, 20, 0); err != nil || page.Total != 1 {
		t.Fatalf("исходный текст отсутствует в индексе: %+v, %v", page, err)
	}
	if invalid := apiRequest(t, handler, http.MethodPut, base+"/text-encoding", map[string]string{"encoding": "unsupported"}); invalid.Code != http.StatusBadRequest {
		t.Fatalf("сохранена неверная кодировка: HTTP %d, %s", invalid.Code, invalid.Body.String())
	}
	var applied map[string]any
	decodeResponse(t, apiRequest(t, handler, http.MethodPut, base+"/text-encoding", map[string]string{"encoding": "windows-1251"}), &applied)
	if applied["text_encoding"] != "windows-1251" {
		t.Fatalf("сохранённая кодировка не добавлена в книгу: %+v", applied)
	}
	if page, err := app.SearchText(ctx, "привет", catalog.TextScope{}, 20, 0); err != nil || page.Total != 0 {
		t.Fatalf("поиск выдаёт прежнее декодирование: %+v, %v", page, err)
	}
	var later service.ReadingSession
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, base+"/open", nil), &later)
	if later.ContentID != preview.ContentID || later.Position.ContentID != later.ContentID {
		t.Fatalf("повторное открытие использовало прежнюю схему текста: %+v", later)
	}
	var chapter book.Chapter
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/reader/"+earlier.ID+"/chapters/0", nil), &chapter)
	if len(chapter.Blocks) == 0 || !strings.Contains(chapter.Blocks[0].Text, "Привет") {
		t.Fatalf("изменилось содержимое прежней сессии: %+v", chapter)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	app = newApp(t, dataDir)
	handler = httpapi.New(app)
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, base+"/open", nil), &later)
	if later.ContentID != preview.ContentID {
		t.Fatalf("настройка книги потеряна при перезапуске: %+v", later)
	}
	var portable bytes.Buffer
	if _, err := app.WriteBackup(ctx, &portable); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(t.TempDir(), "restored")
	if _, err := service.RestoreBackup(ctx, bytes.NewReader(portable.Bytes()), profile); err != nil {
		t.Fatal(err)
	}
	copy := newApp(t, profile)
	if restored, err := copy.OpenBook(ctx, id); err != nil || restored.ContentID != preview.ContentID {
		t.Fatalf("копия потеряла выбор кодировки: %+v, %v", restored, err)
	}
	decodeResponse(t, apiRequest(t, handler, http.MethodPut, base+"/text-encoding", map[string]string{"encoding": ""}), &applied)
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, base+"/open", nil), &later)
	if later.ContentID != earlier.ContentID {
		t.Fatalf("сброс не вернул кодировку профиля: %+v", later)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, []byte(original)) {
		t.Fatalf("исходный файл изменён: %v", err)
	}
}

func TestBookTextEncodingPreservesLegacyPositionForAutoDecoder(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	documents := []struct {
		name, encoding string
		raw            []byte
	}{
		{"legacy-cp.txt", "windows-1251", []byte{0xcf, 0xf0, 0xe8, 0xe2, 0xe5, 0xf2}},
		{"legacy-le.txt", "utf-16le", []byte{0xff, 0xfe, 0x1f, 0x04, 0x40, 0x04, 0x38, 0x04, 0x32, 0x04, 0x35, 0x04, 0x42, 0x04}},
	}
	folder := filepath.Join(root, "books")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	for _, doc := range documents {
		if err := os.WriteFile(filepath.Join(folder, doc.name), doc.raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	app := newApp(t, filepath.Join(root, "data"))
	scanSource(t, app, source.Definition{Kind: "files", ID: "legacy", Enabled: true, Path: folder})
	for _, doc := range documents {
		t.Run(doc.encoding, func(t *testing.T) {
			id := catalog.ID("legacy", "file:"+doc.name)
			legacy := book.Position{ContentID: fmt.Sprintf("sha256:%x", sha256.Sum256(doc.raw)), Offset: 1, Page: 1, Quote: "ривет"}
			if _, err := app.Catalog.PatchState(ctx, id, catalog.StatePatch{Position: &legacy}); err != nil {
				t.Fatal(err)
			}
			verify := func() {
				t.Helper()
				session, err := app.OpenBook(ctx, id)
				if err != nil || session.ContentID != legacy.ContentID || session.Position != legacy || session.ResolvedEncoding != doc.encoding {
					t.Fatalf("прежняя позиция потерялась при той же кодировке: %+v, %v", session, err)
				}
			}
			verify()
			if _, err := app.SetTextEncoding(ctx, id, doc.encoding); err != nil {
				t.Fatal(err)
			}
			verify()
		})
	}
}
