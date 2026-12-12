package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/service"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type recordedMetadataRevision struct {
	ID           string `json:"id"`
	SourceBefore string `json:"source_before"`
	SourceAfter  string `json:"source_after"`
	CoverChanged bool   `json:"cover_changed"`
	UndoneAt     int64  `json:"undone_at"`
	Fields       []struct {
		Name   string          `json:"name"`
		Before json.RawMessage `json:"before"`
		After  json.RawMessage `json:"after"`
	} `json:"fields"`
}

func TestMetadataUndoPreservesIndependentChangesAndRejectsOverlap(t *testing.T) {
	app, id := newMetadataTestApp(t)
	handler := httpapi.New(app)
	api := "/api/v1/books/" + id + "/metadata"
	patch := func(fields map[string]string) {
		t.Helper()
		var record catalog.Record
		decodeResponse(t, apiRequest(t, handler, http.MethodPatch, api, fields), &record)
	}
	history := func(query string) catalog.Page[recordedMetadataRevision] {
		t.Helper()
		var revisions catalog.Page[recordedMetadataRevision]
		decodeResponse(t, apiRequest(t, handler, http.MethodGet, api+"/history"+query, nil), &revisions)
		return revisions
	}
	patch(map[string]string{"title": "Ручное название", "description": "Ручное описание"})
	patch(map[string]string{"publisher": "Независимое издательство"})
	previous := history("?limit=1&offset=1")
	if previous.Total != 2 || len(previous.Items) != 1 || len(previous.Items[0].Fields) != 2 || previous.Items[0].SourceBefore != "embedded" || previous.Items[0].SourceAfter != "manual" {
		t.Fatalf("неверная история полей и происхождения: %+v", previous)
	}
	first := previous.Items[0]
	if first.Fields[0].Name != "description" || string(first.Fields[0].Before) != "null" || string(first.Fields[0].After) != `"Ручное описание"` {
		t.Fatalf("история описания: %+v", first.Fields[0])
	}
	var updated catalog.Record
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, api+"/history/"+first.ID+"/undo", nil), &updated)
	if updated.Metadata.Title != "Исходная книга" || updated.Metadata.Description != "" || updated.Metadata.Publisher != "Независимое издательство" {
		t.Fatalf("отмена изменила независимое поле: %+v", updated.Metadata)
	}
	if same := apiRequest(t, handler, http.MethodPost, api+"/history/"+first.ID+"/undo", nil); same.Code != http.StatusConflict {
		t.Fatalf("повторная отмена: HTTP %d, %s", same.Code, same.Body.String())
	}
	patch(map[string]string{"title": "Первая правка", "description": "Оставить это описание"})
	original := history("?limit=1").Items[0]
	patch(map[string]string{"title": "Более новое название"})
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	app = newApp(t, app.DataDir)
	handler = httpapi.New(app)
	conflict := apiRequest(t, handler, http.MethodPost, api+"/history/"+original.ID+"/undo", nil)
	if conflict.Code != http.StatusConflict || !strings.Contains(conflict.Body.String(), "title") {
		t.Fatalf("пересекающаяся отмена принята или не объяснила конфликт: HTTP %d, %s", conflict.Code, conflict.Body.String())
	}
	current, err := app.Catalog.Get(context.Background(), id)
	if err != nil || current.Metadata.Title != "Более новое название" || current.Metadata.Description != "Оставить это описание" {
		t.Fatalf("конфликт частично отменил сохранённые поля: %+v, %v", current.Metadata, err)
	}
}

func TestMetadataUndoRestoresPinnedCoverAfterReopen(t *testing.T) {
	ctx := context.Background()
	app, id := newMetadataTestApp(t)
	fixture := newMetadataFixture(t)
	registerMetadataFixture(t, app, fixture)
	if _, err := app.MetadataCandidates(ctx, id); err != nil {
		t.Fatal(err)
	}
	first, err := app.ApplyMetadata(ctx, id, "manual", []string{"cover"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.ApplyMetadata(ctx, id, "replacement", []string{"cover", "description"}); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(app)
	api := "/api/v1/books/" + id + "/metadata"
	var history catalog.Page[recordedMetadataRevision]
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, api+"/history", nil), &history)
	if history.Total != 2 || len(history.Items) != 2 || !history.Items[0].CoverChanged || !history.Items[1].CoverChanged {
		t.Fatalf("история замен обложек: %+v", history)
	}
	var renamed catalog.Record
	decodeResponse(t, apiRequest(t, handler, http.MethodPatch, api, map[string]string{"title": "Название после обложки"}), &renamed)
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	app = newApp(t, app.DataDir)
	handler = httpapi.New(app)
	old := apiRequest(t, handler, http.MethodPost, api+"/history/"+history.Items[1].ID+"/undo", nil)
	if old.Code != http.StatusConflict || !strings.Contains(old.Body.String(), "cover") {
		t.Fatalf("конфликт двух обложек: HTTP %d, %s", old.Code, old.Body.String())
	}
	var restored catalog.Record
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, api+"/history/"+history.Items[0].ID+"/undo", nil), &restored)
	if restored.Metadata.Title != renamed.Metadata.Title || restored.Metadata.Description != "" || restored.CoverSource != first.CoverSource {
		t.Fatalf("отмена замены обложки нарушила другие сведения: %+v", restored)
	}
	data, mime, err := app.Cover(ctx, id)
	if err != nil || mime != "image/png" || !bytes.Equal(data, fixture.images["manual"]) {
		t.Fatalf("закреплённая обложка не восстановлена: %s, %v", mime, err)
	}
	var backup bytes.Buffer
	if _, err := app.WriteBackup(ctx, &backup); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(t.TempDir(), "restored")
	if _, err := service.RestoreBackup(ctx, bytes.NewReader(backup.Bytes()), profile); err != nil {
		t.Fatal(err)
	}
	copy := newApp(t, profile)
	data, mime, err = copy.Cover(ctx, id)
	if err != nil || mime != "image/png" || !bytes.Equal(data, fixture.images["manual"]) {
		t.Fatalf("копия потеряла восстановленную обложку: %s, %v", mime, err)
	}
}

func TestMetadataHistoryRetainsOnlyReferencedPinnedCovers(t *testing.T) {
	ctx := context.Background()
	app, id := newMetadataTestApp(t)
	fixture := newMetadataFixture(t)
	registerMetadataFixture(t, app, fixture)
	if _, err := app.MetadataCandidates(ctx, id); err != nil {
		t.Fatal(err)
	}
	apply := func() catalog.Record {
		t.Helper()
		value, err := app.ApplyMetadata(ctx, id, "manual", []string{"cover"})
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	first := apply()
	for range 24 {
		apply()
	}
	if _, err := os.Stat(first.CoverPath); err != nil {
		t.Fatalf("обложка удалена при наличии ссылки в истории: %v", err)
	}
	current := apply()
	if _, err := os.Stat(first.CoverPath); !os.IsNotExist(err) {
		t.Fatalf("устаревший файл обложки сохранился после вытеснения последней ссылки: %v", err)
	}
	if _, err := os.Stat(current.CoverPath); err != nil {
		t.Fatalf("действующая обложка удалена: %v", err)
	}
	if history, err := app.Catalog.MetadataHistory(ctx, id, 48, 0); err != nil || history.Total != 24 {
		t.Fatalf("история обложек превышает предел: %+v, %v", history, err)
	}
}
