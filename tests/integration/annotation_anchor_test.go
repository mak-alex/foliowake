package integration

import (
	"fmt"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/service"
	"libreshelf/source"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestHTTPAnnotationAnchorAfterDocumentReplacement(t *testing.T) {
	const unique = "Устойчивый фрагмент"
	const repeated = "Повторяемый фрагмент"
	const removed = "Исчезнувший фрагмент"
	for _, test := range []struct {
		format         string
		before, after  string
		chapter, block int
	}{
		{
			format: "txt",
			before: unique + "\n\n" + repeated + "\n\n" + removed,
			after:  "Новый первый абзац.\n\n中🙂 " + unique + "\n\n" + repeated + " «" + repeated + "».",
			block:  1,
		},
		{
			format:  "fb2",
			before:  anchorFB2("<section><p>" + unique + "</p><p>" + repeated + "</p><p>" + removed + "</p></section>"),
			after:   anchorFB2("<section><p>Новый первый раздел.</p><p>" + repeated + "</p></section><section><p>中🙂 " + unique + "</p><p>" + repeated + "</p></section>"),
			chapter: 1,
		},
	} {
		t.Run(test.format, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "Аннотации."+test.format)
			if err := os.WriteFile(path, []byte(test.before), 0600); err != nil {
				t.Fatal(err)
			}
			app := newApp(t, filepath.Join(root, "data"))
			def, err := app.SaveSource(source.Definition{Kind: "files", Path: path, Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			job, err := app.ScanSource(def.ID)
			if err != nil {
				t.Fatal(err)
			}
			if done := awaitJob(t, app, job); done.State != "completed" {
				t.Fatal(done)
			}
			page, err := app.Catalog.Search(t.Context(), catalog.Query{SourceID: def.ID})
			if err != nil || len(page.Items) != 1 {
				t.Fatalf("каталог: %+v, %v", page, err)
			}
			id := page.Items[0].ID
			handler := httpapi.New(app)
			var oldSession, newSession service.ReadingSession
			decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/books/"+id+"/open", nil), &oldSession)
			notes := make([]catalog.Annotation, 0, 4)
			for index, quote := range []string{unique, repeated, removed, ""} {
				stored, err := app.Catalog.AddAnnotation(t.Context(), id, catalog.Annotation{
					Kind: "note", Text: "Личный текст", Title: fmt.Sprintf("Запись %d", index),
					Position: book.Position{ContentID: oldSession.ContentID, Block: index % 3, Quote: quote},
				})
				if err != nil {
					t.Fatal(err)
				}
				notes = append(notes, stored)
			}
			type location struct {
				Status   string        `json:"status"`
				Position book.Position `json:"position"`
			}
			var exact location
			decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/reader/"+oldSession.ID+"/locate", notes[0].Position), &exact)
			if exact.Status != "exact" || exact.Position != notes[0].Position {
				t.Fatalf("совпадающая версия: %+v", exact)
			}
			updated := filepath.Join(root, "new."+test.format)
			if err := os.WriteFile(updated, []byte(test.after), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(updated, path); err != nil {
				t.Fatal(err)
			}
			decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/books/"+id+"/open", nil), &newSession)
			if newSession.ContentID == "" || newSession.ContentID == oldSession.ContentID {
				t.Fatal("замена файла не обнаружена")
			}
			endpoint := "/api/v1/reader/" + newSession.ID + "/locate"
			for i, note := range notes {
				var linked catalog.Annotation
				decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/annotations/"+note.ID, nil), &linked)
				var found location
				decodeResponse(t, apiRequest(t, handler, http.MethodPost, endpoint, linked.Position), &found)
				if i == 0 {
					p := found.Position
					if found.Status != "reattached" || p.ContentID != newSession.ContentID || p.Chapter != test.chapter || p.Block != test.block || p.Offset != 3 || p.Quote != unique {
						t.Fatalf("привязка однозначной Unicode-цитаты: %+v", found)
					}
				} else if found.Status != "unresolved" || found.Position != note.Position {
					t.Fatalf("неоднозначная или отсутствующая цитата %q изменилась: %+v", note.Position.Quote, found)
				}
				stored, err := app.Catalog.GetAnnotation(t.Context(), note.ID)
				if err != nil || stored.Position != note.Position || stored.Text != note.Text {
					t.Fatalf("поиск позиции изменил запись: %+v, %v", stored, err)
				}
			}
		})
	}
}

func anchorFB2(sections string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><description><title-info><book-title>Аннотации</book-title><lang>ru</lang></title-info></description><body>` + sections + `</body></FictionBook>`
}
