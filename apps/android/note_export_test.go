package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"libreshelf/book"
)

func TestSaveNotesExportChecksServerMediaType(t *testing.T) {
	const legacy = "# Заметки LibreShelf\n\n## Маяк\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/annotations/export" || r.URL.Query().Get("format") != "markdown" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("q") == "login" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<p>Войдите в систему</p>")
			return
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		_, _ = io.WriteString(w, legacy)
	}))
	defer server.Close()

	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	session := newReaderSession(t.Context(), pairing{origin: origin}, server.Client())
	session.syncReady = make(chan struct{})
	if _, err := openOfflineSession(session, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer session.close()
	session.online.Store(true)

	for _, incoming := range []struct {
		query  string
		status int
	}{
		{"legacy", http.StatusNoContent},
		{"login", http.StatusBadGateway},
	} {
		request := httptest.NewRequest(http.MethodPost, session.androidOrigin()+"/api/v1/android/notes-export?format=markdown&q="+incoming.query, nil)
		recorder := httptest.NewRecorder()
		saved := false
		session.saveNotesExport(recorder, request, func(path, name string) (string, error) {
			saved = true
			if body, err := os.ReadFile(path); err != nil || string(body) != legacy {
				t.Fatalf("системное сохранение получило подмену Markdown: %q, %v", body, err)
			}
			return "content://mock/" + name, nil
		})
		if recorder.Code != incoming.status || saved != (incoming.status == http.StatusNoContent) {
			t.Fatalf("%s: HTTP %d, системное сохранение %v", incoming.query, recorder.Code, saved)
		}
	}
}

func TestSaveFilteredNotesFromDevice(t *testing.T) {
	session, err := newOfflineSession(t.Context(), pairing{}, http.DefaultClient, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.close)
	const citedID = "1732aac37bf643cea012790bb5cbce63"
	fixtures := map[string][]localAnnotation{
		"book-1": {
			{ID: citedID, BookID: "book-1", Kind: "note", Text: "Маяк на берегу", Tags: []string{"экспедиция"}, Position: book.Position{Chapter: 7, Quote: "Порт"}},
			{Kind: "bookmark", Text: "Маяк в закладке", Tags: []string{"экспедиция"}},
		},
		"book-2": {{Kind: "note", Text: "Маяк на карте", Tags: []string{"экспедиция"}}, {Kind: "note", Text: "Маяк в личных записях", Tags: []string{"личное"}}, {Kind: "note", Text: "Другой материал", Tags: []string{"экспедиция"}}},
	}
	session.local.mu.Lock()
	for key, notes := range fixtures {
		raw, err := json.Marshal(annotationPage{Items: notes})
		if err != nil {
			session.local.mu.Unlock()
			t.Fatal(err)
		}
		session.local.books[key] = localBook{
			Notes: raw, Record: localRecord{ID: key, Format: "pdf", Metadata: book.Metadata{Title: "Карта", Authors: []string{"Анна Лесная"}}},
		}
	}
	session.local.mu.Unlock()
	for format, ext := range map[string]string{"markdown": "md", "json": "json"} {
		t.Run(format, func(t *testing.T) {
			query := url.Values{"format": {format}, "q": {"МАЯК"}, "kind": {"note"}, "tag": {" ЭКСПЕДИЦИЯ "}}
			req := httptest.NewRequest(http.MethodPost, session.androidOrigin()+"/api/v1/android/notes-export?"+query.Encode(), nil)
			w := httptest.NewRecorder()
			var tempFile string
			session.saveNotesExport(w, req, func(source, name string) (string, error) {
				tempFile = source
				if name != "foliowake-notes."+ext {
					t.Fatalf("имя файла %q", name)
				}
				data, err := os.ReadFile(source)
				if err != nil {
					t.Fatal(err)
				}
				body := string(data)
				if !strings.Contains(body, "Маяк на берегу") || !strings.Contains(body, "Маяк на карте") || strings.Contains(body, "в закладке") || strings.Contains(body, "личных") || strings.Contains(body, "Другой материал") {
					t.Fatalf("в файл попала другая подборка: %s", body)
				}
				if format == "markdown" {
					request := httptest.NewRequest(http.MethodGet, session.androidOrigin()+"/api/v1/annotations/"+citedID+"?format=markdown", nil)
					recorder := httptest.NewRecorder()
					if !session.readLocalNote(recorder, request, citedID) || recorder.Code != http.StatusOK {
						t.Fatalf("копирование локальной цитаты: HTTP %d\n%s", recorder.Code, recorder.Body)
					}
					single := recorder.Body.String()
					for _, fragment := range []string{"> Порт", "Анна Лесная · Карта · Страница 8", "libreshelf://annotation/" + citedID} {
						if !strings.Contains(single, fragment) || !strings.Contains(body, single) {
							t.Fatalf("копирование и выгрузка цитаты: %q, %s", fragment, body)
						}
					}
				}
				return "content://mock/" + name, nil
			})
			if w.Code != http.StatusNoContent || tempFile == "" {
				t.Fatalf("системное сохранение не вызвано: HTTP %d\n%s", w.Code, w.Body.String())
			}
			if _, err := os.Stat(tempFile); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("временный файл после экспорта: %v", err)
			}
		})
	}
}
