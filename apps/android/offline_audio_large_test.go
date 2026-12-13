//go:build linux || darwin

package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"libreshelf/book"
)

func TestLargeOfflineAudiobookDownload(t *testing.T) {
	const tail = "last bytes of the free MP4 box"
	original, err := os.ReadFile(filepath.Join("..", "..", "tests", "testdata", "audiobook-chapters.m4b"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.CreateTemp(t.TempDir(), "*.m4b")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	const padding = int64(129 << 20)
	total := int64(len(original)) + padding
	var box [8]byte
	binary.BigEndian.PutUint32(box[:], uint32(padding))
	copy(box[4:], "free")
	if _, err := file.Write(append(original, box[:]...)); err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteAt([]byte(tail), total-int64(len(tail))); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	other := strings.Repeat("b", 32)
	var attempt atomic.Int32
	var requests atomic.Int32
	remote := "/api/v1/books/" + id
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/health":
			fmt.Fprint(w, `{"version":"test","ready":true,"offline_writes":true}`)
		case remote:
			fmt.Fprintf(w, `{"id":%q,"format":"m4b","size":%d}`, id, total)
		case remote + "/open":
			fmt.Fprint(w, `{"id":"remote"}`)
		case remote + "/download":
			requests.Add(1)
			w.Header().Set("Content-Type", "audio/mp4")
			w.Header().Set("Content-Length", strconv.FormatInt(total, 10))
			switch attempt.Load() {
			case 0:
				_, _ = io.Copy(w, io.NewSectionReader(file, 0, 128<<10))
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			case 1:
				_, _ = io.Copy(w, io.NewSectionReader(file, 0, 128<<10))
			default:
				_, _ = io.Copy(w, io.NewSectionReader(file, 0, total))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	pair := pairing{origin: origin, token: strings.Repeat("a", 43)}
	data := t.TempDir()
	start := func() *readerSession {
		t.Helper()
		s, err := newOfflineSession(t.Context(), pair, server.Client(), data)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.close)
		return s
	}
	s := start()
	if err := s.probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	request := func(method, path, bounds string, code int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, s.androidOrigin()+path, nil)
		req.Header.Set("Range", bounds)
		got := httptest.NewRecorder()
		s.ServeHTTP(got, req)
		if got.Code != code {
			t.Fatalf("%s %s: HTTP %d, want %d, %s", method, path, got.Code, code, got.Body)
		}
		return got
	}
	path := "/android/audiobook-download/" + id
	wait := func(done func(offlineAudioStatus) bool) offlineAudioStatus {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		var status offlineAudioStatus
		for time.Now().Before(deadline) {
			got := request(http.MethodGet, path, "", 200)
			if err := json.NewDecoder(got.Body).Decode(&status); err != nil {
				t.Fatal(err)
			}
			if done(status) {
				return status
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("сохранение не достигло ожидаемого состояния: %+v", status)
		return status
	}
	if got := request(http.MethodPost, remote+"/open", "", 200); !strings.Contains(got.Body.String(), "remote") || requests.Load() != 0 {
		t.Fatal("открытие большой аудиокниги должно сначала работать с сервером")
	}
	request(http.MethodPost, path, "", 202)
	progress := wait(func(s offlineAudioStatus) bool { return s.Bytes > 0 })
	if progress.State != "downloading" || progress.Total != total || progress.Bytes >= total {
		t.Fatalf("некорректный прогресс: %+v", progress)
	}
	request(http.MethodPost, "/android/audiobook-download/"+other, "", 409)
	request(http.MethodDelete, path, "", 202)
	wait(func(s offlineAudioStatus) bool { return s.State == "cancelled" })
	assertNoPartial := func() {
		t.Helper()
		entries, err := filepath.Glob(filepath.Join(s.local.dir, ".pending-*"))
		if err != nil || len(entries) != 0 {
			t.Fatalf("остался незавершённый файл: %v, %v", entries, err)
		}
		if _, err := os.Stat(filepath.Join(s.local.dir, localBookName(id, "m4b"))); !os.IsNotExist(err) {
			t.Fatalf("частичный файл был опубликован: %v", err)
		}
	}
	assertNoPartial()
	attempt.Store(1)
	request(http.MethodPost, path, "", 202)
	wait(func(s offlineAudioStatus) bool { return s.State == "failed" })
	assertNoPartial()

	attempt.Store(2)
	request(http.MethodPost, path, "", 202)
	ready := wait(func(s offlineAudioStatus) bool { return s.State == "ready" || s.State == "failed" })
	if ready.State != "ready" || ready.Bytes != total || ready.Total != total {
		t.Fatalf("не сохранена полная аудиокнига: %+v", ready)
	}
	if err := os.WriteFile(filepath.Join(s.local.dir, localBookName(other, "m4b")), []byte("orphan"), 0600); err != nil {
		t.Fatal(err)
	}
	s.close()
	server.Close()
	s = start()
	if _, err := os.Stat(filepath.Join(s.local.dir, localBookName(other, "m4b"))); !os.IsNotExist(err) {
		t.Fatalf("после перезапуска осталась копия без записи в каталоге: %v", err)
	}
	request(http.MethodGet, path, "", 200)
	opened := request(http.MethodPost, remote+"/open?device=true", "", 200)
	var session struct {
		ID    string         `json:"id"`
		Audio book.AudioBook `json:"audio"`
	}
	if err := json.NewDecoder(opened.Body).Decode(&session); err != nil || len(session.Audio.Tracks) != 1 || len(session.Audio.Chapters) != 2 {
		t.Fatalf("аудиокнига не открылась без сети: %+v, %v", session, err)
	}
	media := "/api/v1/reader/" + session.ID + "/audio/0"
	rng := fmt.Sprintf("bytes=%d-%d", total-int64(len(tail)), total-1)
	result := request(http.MethodGet, media, rng, 206)
	if result.Body.String() != tail || result.Header().Get("Content-Range") != fmt.Sprintf("%s/%d", strings.ReplaceAll(rng, "=", " "), total) {
		t.Fatalf("неверное чтение диапазона исходного файла: %v, %q", result.Header(), result.Body)
	}
	if entries, err := os.ReadDir(filepath.Join(s.local.dir, "render")); err != nil || len(entries) != 0 {
		t.Fatalf("рендер создал вторую копию аудиокниги: %v, %v", entries, err)
	}
	source := filepath.Join(s.local.dir, localBookName(id, "m4b"))
	if err := os.Rename(source, source+".old"); err != nil {
		t.Fatal(err)
	}
	replacement, err := os.Create(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := replacement.Truncate(total); err != nil {
		t.Fatal(err)
	}
	if err := replacement.Close(); err != nil {
		t.Fatal(err)
	}
	request(http.MethodGet, media, rng, 404)
}
