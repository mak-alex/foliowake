package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"libreshelf/book"
	"libreshelf/format/audio"
)

func TestOfflineAudiobookDownloadAndRestore(t *testing.T) {
	fixture := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", "tests", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	mp3 := fixture("audiobook-sine.mp3")
	m4b := fixture("audiobook-chapters.m4b")
	soloID, albumID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	folder := t.TempDir()
	for name, data := range map[string][]byte{"2 First.mp3": fixture("audiobook-id3.mp3"), "10 Last.mp3": mp3} {
		if err := os.WriteFile(filepath.Join(folder, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	plan, err := audio.PlanFolder(t.Context(), root, "Two tracks", "", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	var album bytes.Buffer
	if err := audio.WriteFolder(t.Context(), root, plan, &album, 1<<20); err != nil {
		t.Fatal(err)
	}

	owner := strings.Repeat("a", 43)
	var stateMu sync.Mutex
	var remote book.Position
	writes := 0
	reachable := true
	albumRecord := func() map[string]any {
		return map[string]any{
			"id": albumID, "format": "audiobook", "size": album.Len(),
			"state": map[string]any{"position": remote},
		}
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stateMu.Lock()
		defer stateMu.Unlock()
		if !reachable {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/health":
			fmt.Fprint(w, `{"version":"test","ready":true,"offline_writes":true}`)
		case "/api/v1/books/" + soloID:
			fmt.Fprintf(w, `{"id":%q,"format":"m4b","size":%d}`, soloID, len(m4b))
		case "/api/v1/books/" + albumID:
			json.NewEncoder(w).Encode(albumRecord())
		case "/api/v1/books/" + albumID + "/state":
			var patch localPatch
			if err := json.NewDecoder(r.Body).Decode(&patch); err != nil || patch.Position == nil ||
				patch.Base != nil && *patch.Base != remote {
				w.WriteHeader(http.StatusConflict)
				return
			}
			writes++
			remote = *patch.Position
			json.NewEncoder(w).Encode(albumRecord())
		case "/api/v1/books/" + soloID + "/download":
			_, _ = w.Write(m4b)
		case "/api/v1/books/" + albumID + "/download":
			_, _ = w.Write(album.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	pair := pairing{origin: origin, token: owner}
	data := t.TempDir()
	start := func(pair pairing) *readerSession {
		t.Helper()
		s, err := newOfflineSession(t.Context(), pair, server.Client(), data)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.close)
		return s
	}
	s := start(pair)
	if err := s.probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body, extent string, code int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, s.androidOrigin()+"/api/v1"+path, strings.NewReader(body))
		req.Header.Set("Range", extent)
		got := httptest.NewRecorder()
		s.ServeHTTP(got, req)
		if got.Code != code {
			t.Fatalf("%s %s: HTTP %d, want %d", method, path, got.Code, code)
		}
		return got
	}
	type session struct {
		ID        string         `json:"id"`
		ContentID string         `json:"content_id"`
		Audio     book.AudioBook `json:"audio"`
		Position  book.Position  `json:"position"`
	}
	open := func(id, query string, track, numberOfTracks int, mime string, original []byte) session {
		t.Helper()
		got := request(http.MethodPost, "/books/"+id+"/open"+query, "", "", 200)
		var opened session
		if err := json.NewDecoder(got.Body).Decode(&opened); err != nil ||
			len(opened.Audio.Tracks) != numberOfTracks || opened.ContentID == "" {
			t.Fatalf("локальная сессия аудиокниги: %+v, %v", opened, err)
		}
		response := request(http.MethodGet, fmt.Sprintf("/reader/%s/audio/%d", opened.ID, track), "", "bytes=17-63", 206)
		if response.Header().Get("Content-Range") != fmt.Sprintf("bytes 17-63/%d", len(original)) ||
			response.Header().Get("Content-Type") != mime || !bytes.Equal(response.Body.Bytes(), original[17:64]) {
			t.Fatalf("диапазон дорожки %d: %+v", track, response.Header())
		}
		return opened
	}
	open(soloID, "", 0, 1, "audio/mp4", m4b)
	opened := open(albumID, "", 1, 2, "audio/mpeg", mp3)
	chapter := len(opened.Audio.Chapters) - 1
	if chapter < 1 || opened.Audio.Chapters[chapter].Track != 1 {
		t.Fatalf("порядок глав альбома: %+v", opened.Audio.Chapters)
	}
	stateMu.Lock()
	reachable = false
	stateMu.Unlock()
	request(http.MethodPatch, "/books/"+albumID+"/state",
		fmt.Sprintf(`{"position":{"content_id":%q,"chapter":%d,"offset":1200,"fraction":0.75}}`, opened.ContentID, chapter), "", 200)

	s.close()
	s = start(pair)
	open(soloID, "?device=true", 0, 1, "audio/mp4", m4b)
	restored := open(albumID, "?device=true", 1, 2, "audio/mpeg", mp3)
	if restored.Position.Chapter != chapter || restored.Position.Offset != 1200 || restored.Position.ContentID != opened.ContentID {
		t.Fatalf("позиция после офлайн-перезапуска: %+v", restored.Position)
	}
	stateMu.Lock()
	reachable = true
	stateMu.Unlock()
	s.syncOffline()
	s.syncOffline()
	stateMu.Lock()
	syncedPosition, syncedWrites := remote, writes
	stateMu.Unlock()
	if syncedPosition != restored.Position || syncedWrites != 1 {
		t.Fatalf("позиция на сервере: %+v, отправок: %d", syncedPosition, syncedWrites)
	}
	s.close()
	pair.accountID = strings.Repeat("c", 32)
	pair.device = true
	s = start(pair)
	request(http.MethodPost, "/books/"+albumID+"/open?device=true", "", "", 404)
}

func TestOfflineAudioRecoveryPreservesRawError(t *testing.T) {
	s := &readerSession{local: &localLibrary{}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	job := &offlineAudioJob{offlineAudioStatus: offlineAudioStatus{BookID: "invalid", State: "downloading"}, cancel: cancel, done: make(chan struct{})}
	s.runAudioDownload(ctx, job)
	if got := job.offlineAudioStatus; got.State != "failed" || got.Code != "audio_download_failed" || got.Error != "некорректный идентификатор книги" {
		t.Fatalf("скачивание: %+v", got)
	}
}
