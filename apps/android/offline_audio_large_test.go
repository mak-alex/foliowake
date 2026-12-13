//go:build linux || darwin

package main

import (
	"bytes"
	"context"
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

func TestLargeAudiobookOpenWaitsForServerPreparation(t *testing.T) {
	id, ebookID := strings.Repeat("c", 32), strings.Repeat("b", 32)
	const path = "/api/v1/books/"
	var downloads atomic.Int32
	started, cancelled := make(chan struct{}), make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/health":
			fmt.Fprint(w, `{"ready":true,"version":"test","offline_writes":true}`)
		case path + id:
			fmt.Fprintf(w, `{"id":%q,"format":"mp3","size":%d}`, id, 855<<20)
		case path + ebookID:
			fmt.Fprintf(w, `{"id":%q,"format":"epub","size":%d}`, ebookID, 855<<20)
		case path + id + "/download", path + ebookID + "/download":
			downloads.Add(1)
			http.NotFound(w, r)
		case path + id + "/open", path + ebookID + "/open":
			if r.URL.Query().Get("cancel") != "" {
				close(started)
				select {
				case <-r.Context().Done():
					close(cancelled)
				case <-time.After(4 * time.Second):
				}
				return
			}
			select {
			case <-time.After(6 * time.Second):
				fmt.Fprint(w, `{"id":"remote-reader-session"}`)
			case <-r.Context().Done():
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
	client := server.Client()
	client.Transport.(*http.Transport).ResponseHeaderTimeout = 5500 * time.Millisecond
	s := newReaderSession(t.Context(), pairing{origin: origin, token: strings.Repeat("a", 43)}, client)
	s.syncReady = make(chan struct{})
	if _, err = openOfflineSession(s, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	request := func(ctx context.Context, suffix string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodPost, s.androidOrigin()+path+suffix, strings.NewReader("{}")))
		return w
	}
	if w := request(t.Context(), id+"/open"); w.Code != 200 || !strings.Contains(w.Body.String(), "remote-reader-session") {
		t.Fatalf("открытие большого MP3: HTTP %d %s", w.Code, w.Body)
	}
	if w := request(t.Context(), ebookID+"/open"); w.Code != 504 {
		t.Fatalf("обычный таймаут изменился: HTTP %d %s", w.Code, w.Body)
	}
	if downloads.Load() != 0 {
		t.Fatal("открытие большой книги запустило скачивание")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		request(ctx, id+"/open?cancel=1")
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("не началась подготовка аудиокниги на сервере")
	}
	cancel()
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("отмена Android не дошла до сервера")
	}
	<-done
}

func TestOfflineAudiobookCancelBeforeCatalogueCommit(t *testing.T) {
	id := strings.Repeat("c", 32)
	bookPath := "/api/v1/books/" + id
	fixture, err := os.ReadFile(filepath.Join("..", "..", "tests", "testdata", "audiobook-sine.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	var downloads atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/health":
			fmt.Fprint(w, `{"ready":true,"version":"test","offline_writes":true}`)
		case bookPath:
			fmt.Fprintf(w, `{"id":%q,"format":"mp3","size":%d}`, id, len(fixture))
		case bookPath + "/download":
			if downloads.Add(1) == 1 {
				close(started)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
			w.Write(fixture)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := newReaderSession(t.Context(), pairing{origin: origin, token: strings.Repeat("a", 43)}, server.Client())
	s.syncReady = make(chan struct{})
	if _, err := openOfflineSession(s, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	request := func(method string, want int) offlineAudioStatus {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, s.androidOrigin()+"/android/audiobook-download/"+id, nil))
		var status offlineAudioStatus
		if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || w.Code != want {
			t.Fatalf("%s: HTTP %d %s, ожидался %d (%v)", method, w.Code, w.Body, want, err)
		}
		return status
	}
	wait := func(check func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for !check() {
			if time.Now().After(deadline) {
				t.Fatal("загрузка не достигла ожидаемого состояния")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	manifest := filepath.Join(s.local.dir, "library.json")
	original := []byte(`{}`)
	if err := os.WriteFile(manifest, original, 0600); err != nil {
		t.Fatal(err)
	}
	request(http.MethodPost, 202)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("сервер не начал загрузку")
	}
	target := filepath.Join(s.local.dir, localBookName(id, "mp3"))
	func() {
		s.local.mu.Lock()
		defer s.local.mu.Unlock()
		close(release)
		wait(func() bool {
			_, err := os.Stat(target)
			return err == nil
		})
		// После записи маленького файла проверка успевает дойти до занятого каталога.
		time.Sleep(100 * time.Millisecond)
		if status := request(http.MethodDelete, 202); status.State != "cancelling" {
			t.Fatalf("не принята отмена: %+v", status)
		}
	}()
	var status offlineAudioStatus
	wait(func() bool {
		status = request(http.MethodGet, 200)
		return status.State == "ready" || status.State == "cancelled" || status.State == "failed"
	})
	if status.State != "cancelled" {
		t.Fatalf("после принятой отмены загрузка завершилась иначе: %+v", status)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("после отмены остался файл аудиокниги: %v", err)
	}
	if pending, err := filepath.Glob(filepath.Join(s.local.dir, ".pending-*")); err != nil || len(pending) != 0 {
		t.Fatalf("после отмены остались временные файлы: %v, %v", pending, err)
	}
	if now, err := os.ReadFile(manifest); err != nil || !bytes.Equal(now, original) {
		t.Fatalf("отмена изменила локальный каталог: %s, %v", now, err)
	}
	if _, found := s.local.get(id); found {
		t.Fatal("отменённая книга осталась в памяти")
	}
	request(http.MethodPost, 202)
	wait(func() bool {
		status = request(http.MethodGet, 200)
		return status.State == "ready" || status.State == "failed"
	})
	item, found := s.local.get(id)
	persisted, err := os.ReadFile(manifest)
	var entries map[string]localBook
	if status.State != "ready" || downloads.Load() != 2 || !found || s.local.localPath(item) != target ||
		err != nil || json.Unmarshal(persisted, &entries) != nil || entries[id].Record.ID != id {
		t.Fatalf("не удалось повторно сохранить аудиокнигу: %+v, %s, %v", status, persisted, err)
	}
}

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
