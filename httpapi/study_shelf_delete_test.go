package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"libreshelf/catalog"
	"libreshelf/service"
)

func TestDeferredShelfDeleteProtectsStudyNotes(t *testing.T) {
	ctx := t.Context()
	app, err := service.New(ctx, service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	handler := New(app)
	for _, hadSnapshot := range []bool{true, false} {
		name := "новая полка без подтверждённого снимка"
		if hadSnapshot {
			name = "полка с прежним снимком"
		}
		t.Run(name, func(t *testing.T) {
			shelf, err := app.Catalog.SaveCollection(ctx, catalog.Collection{Name: "Полка"})
			if err != nil {
				t.Fatal(err)
			}
			var base *catalog.Collection
			if hadSnapshot {
				base = &shelf
			}
			queued, err := json.Marshal(map[string]*catalog.Collection{"base": base})
			if err != nil {
				t.Fatal(err)
			}
			note, err := app.Catalog.SaveStudyNote(ctx, shelf.ID, "", "Новый конспект", "Появился, пока устройство было офлайн", "", 0)
			if err != nil {
				t.Fatal(err)
			}
			remove := func(body string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				r := httptest.NewRequest(http.MethodDelete, "http://127.0.0.1/api/v1/collections/"+shelf.ID, strings.NewReader(body))
				r.RemoteAddr = "127.0.0.1:49150"
				r.Header.Set("X-LibreShelf-Client", "web")
				r.Header.Set("Content-Type", "application/json")
				handler.ServeHTTP(w, r)
				return w
			}
			w := remove(string(queued))
			got, readErr := app.Catalog.StudyNote(ctx, shelf.ID, note.ID)
			if w.Code != 409 || !strings.Contains(w.Body.String(), `"code":"shelf_delete_study_notes"`) || readErr != nil || got.Body != note.Body || got.Revision != note.Revision {
				t.Fatalf("Отложенное удаление не защитило конспект: %d %s, конспект %+v (%v)", w.Code, w.Body, got, readErr)
			}
			w = remove("")
			if w.Code != 200 {
				t.Fatalf("Штатное удаление не прошло: %d %s", w.Code, w.Body)
			}
			if _, err := app.Catalog.StudyNote(ctx, shelf.ID, note.ID); !catalog.IsNotFound(err) {
				t.Fatalf("Явное удаление не затронуло конспект: %v", err)
			}
		})
	}
}
