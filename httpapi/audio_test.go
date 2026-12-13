package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/service"
)

func TestAudiobookImportRangeAndResume(t *testing.T) {
	ctx := t.Context()
	app, err := service.New(ctx, service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	one, err := app.Catalog.ConnectDevice(ctx, base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0xab}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	two, err := app.Catalog.ConnectDevice(ctx, base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0xcd}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(NewMobile(app, "owner-token-test-for-audiobook"))
	t.Cleanup(server.Close)

	request := func(method, path, token, rangeHeader string, payload []byte) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, server.URL+"/api/v1"+path, bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		if method == http.MethodGet {
			req.AddCookie(&http.Cookie{Name: profileCookie, Value: token})
		} else {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("X-LibreShelf-Client", "test")
		req.Header.Set("Content-Type", "application/json")
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
		}
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res, data
	}
	for _, example := range []struct {
		name, mime, secondChapter string
		startMS                   int64
	}{
		{"audiobook-sine.mp3", "audio/mpeg", "", 0},
		{"audiobook-id3.mp3", "audio/mpeg", "Second chapter", 1500},
		{"audiobook-chapters.m4b", "audio/mp4", "Chapter Two", 1600},
	} {
		t.Run(example.name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("..", "tests", "testdata", example.name))
			if err != nil {
				t.Fatal(err)
			}
			first, err := app.ImportBook(ctx, example.name, bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			chapters := 1
			if example.secondChapter != "" {
				chapters = 2
				if first.Metadata.Narrator != "Synthetic Speaker" || first.CoverSource != "embedded" || first.Metadata.CoverID == "" {
					t.Fatalf("встроенные сведения не сохранены: %+v", first.Metadata)
				}
			} else if first.Metadata.Narrator != "" {
				t.Fatal("диктор без тега выведен из других сведений")
			}
			if duration := first.Metadata.DurationMS; duration < 3900 || duration > 4200 {
				t.Fatalf("длительность аудиокниги: %d мс", duration)
			}
			repeat, err := app.ImportBook(ctx, example.name, bytes.NewReader(raw))
			if err != nil || !repeat.Duplicate || repeat.ID != first.ID {
				t.Fatalf("повторный импорт: %#v, %v", repeat, err)
			}
			id := "/books/" + first.ID
			open := func(token string) service.ReadingSession {
				t.Helper()
				res, data := request(http.MethodPost, id+"/open", token, "", nil)
				var session service.ReadingSession
				if err := json.Unmarshal(data, &session); err != nil || res.StatusCode != 200 || session.Audio == nil ||
					len(session.Audio.Tracks) != 1 || len(session.Audio.Chapters) != chapters {
					t.Fatalf("открытие аудиокниги: HTTP %d, %s (%v)", res.StatusCode, data, err)
				}
				return session
			}
			session := open(one.Token)
			chapter := chapters - 1
			if chapter == 1 && (session.Audio.Chapters[1].Title != example.secondChapter || session.Audio.Chapters[1].StartMS != example.startMS) {
				t.Fatalf("встроенные главы: %#v", session.Audio.Chapters)
			}
			if chapter == 1 {
				cover, _ := request(http.MethodGet, id+"/cover", one.Token, "", nil)
				if cover.StatusCode != 200 || cover.Header.Get("Content-Type") != "image/png" {
					t.Fatalf("обложка недоступна: HTTP %d, %s", cover.StatusCode, cover.Header.Get("Content-Type"))
				}
			}
			audio := "/reader/" + session.ID + "/audio/0"
			res, data := request(http.MethodGet, audio, one.Token, "bytes=32-63", nil)
			if res.StatusCode != http.StatusPartialContent || res.Header.Get("Content-Type") != example.mime || !bytes.Equal(data, raw[32:64]) {
				t.Fatalf("диапазон аудио: HTTP %d, тип %s, размер %d", res.StatusCode, res.Header.Get("Content-Type"), len(data))
			}
			if res, _ := request(http.MethodGet, audio, two.Token, "bytes=32-63", nil); res.StatusCode < 400 {
				t.Fatal("чужой профиль получил исходное аудио")
			}
			position := book.Position{ContentID: session.ContentID, Chapter: chapter, Offset: 2500, Fraction: .625}
			payload, err := json.Marshal(map[string]book.Position{"position": position})
			if err != nil {
				t.Fatal(err)
			}
			if res, data := request(http.MethodPatch, id+"/state", one.Token, "", payload); res.StatusCode != 200 {
				t.Fatalf("сохранение позиции: HTTP %d, %s", res.StatusCode, data)
			}
			if saved := open(one.Token).Position; saved != position {
				t.Fatalf("восстановлена другая позиция: %#v", saved)
			}
			if saved := open(two.Token).Position; saved.Offset != 0 {
				t.Fatal("чужой профиль получил позицию")
			}
		})
	}
	if _, err := app.ImportBook(ctx, "broken.m4b", strings.NewReader("не аудио")); err == nil {
		t.Fatal("повреждённый файл импортирован")
	}
}
