package source

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeArchive(t *testing.T, filename string, members map[string]string) {
	t.Helper()
	f, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for name, data := range members {
		entry, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestResolverLocalZIPAndReplacement(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "book.txt")
	if err := os.WriteFile(local, []byte("plain"), 0600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "books.zip")
	writeArchive(t, archive, map[string]string{"a.txt": "first", "nested/b.txt": "second"})
	r := NewResolver(ResolveOptions{MaxBytes: 32, MaxOpenArchives: 1})
	defer r.Close()
	for _, check := range []struct {
		loc  Locator
		want string
	}{{Locator{Path: local}, "plain"}, {Locator{Archive: archive, Member: "a.txt"}, "first"}, {Locator{Archive: archive, Member: "nested/b.txt"}, "second"}} {
		b, err := ReadAll(context.Background(), r, check.loc, 32)
		if err != nil || string(b) != check.want {
			t.Fatalf("чтение: %q, %v", b, err)
		}
	}
	old, err := os.Stat(archive)
	if err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(dir, "new.zip")
	writeArchive(t, replacement, map[string]string{"a.txt": "fresh", "nested/b.txt": "second"})
	if err := os.Chtimes(replacement, old.ModTime(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, archive); err != nil {
		t.Fatal(err)
	}
	b, err := ReadAll(context.Background(), r, Locator{Archive: archive, Member: "a.txt"}, 32)
	if err != nil || string(b) != "fresh" {
		t.Fatalf("замена архива не замечена: %q %v", b, err)
	}
}

func TestResolverLimitsTraversalAndCancellation(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "books.zip")
	writeArchive(t, archive, map[string]string{"book.txt": "12345"})
	r := NewResolver(ResolveOptions{MaxBytes: 4})
	defer r.Close()
	if _, err := r.Open(context.Background(), Locator{Archive: archive, Member: "book.txt"}); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("лимит: %v", err)
	}
	if _, err := r.Open(context.Background(), Locator{Archive: archive, Member: "../book.txt"}); err == nil {
		t.Fatal("допущен выход за корень")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Open(ctx, Locator{Archive: archive, Member: "book.txt"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := r.Open(context.Background(), Locator{Path: archive, URL: "https://example.org"}); err == nil {
		t.Fatal("принято неоднозначное местоположение")
	}
}

func TestLimitReaderDoesNotSilentlyTruncate(t *testing.T) {
	for _, tc := range []struct {
		data      string
		limit     int64
		wantError bool
	}{{"1234", 4, false}, {"12345", 4, true}, {"", 0, false}, {"x", 0, true}} {
		r := LimitReadCloser(context.Background(), io.NopCloser(strings.NewReader(tc.data)), tc.limit)
		b, err := io.ReadAll(r)
		r.Close()
		if errors.Is(err, ErrLimitExceeded) != tc.wantError || int64(len(b)) > tc.limit {
			t.Fatalf("данные=%q результат=%q ошибка=%v", tc.data, b, err)
		}
	}
}

func TestActiveZIPReaderSurvivesCacheCloseAndEviction(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.zip"), filepath.Join(dir, "b.zip")
	writeArchive(t, a, map[string]string{"book.txt": "alpha"})
	writeArchive(t, b, map[string]string{"book.txt": "bravo"})
	r := NewResolver(ResolveOptions{MaxOpenArchives: 1})
	first, err := r.Open(context.Background(), Locator{Archive: a, Member: "book.txt"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.Open(context.Background(), Locator{Archive: b, Member: "book.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		reader io.ReadCloser
		want   string
	}{{first, "alpha"}, {second, "bravo"}} {
		data, err := io.ReadAll(tc.reader)
		if err != nil || string(data) != tc.want {
			t.Fatalf("поток был закрыт преждевременно: %q %v", data, err)
		}
		if err := tc.reader.Close(); err != nil {
			t.Fatal(err)
		}
		if err := tc.reader.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Open(context.Background(), Locator{Archive: a, Member: "book.txt"}); !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
}

func TestConcurrentArchiveReads(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "books.zip")
	writeArchive(t, archive, map[string]string{"book.txt": strings.Repeat("книга", 1000)})
	r := NewResolver(ResolveOptions{})
	defer r.Close()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 3; j++ {
				b, err := ReadAll(context.Background(), r, Locator{Archive: archive, Member: "book.txt"}, 20000)
				if err != nil || len(b) != 10000 {
					t.Errorf("параллельное чтение: %d %v", len(b), err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestHTTPResolverStatusLimitAndCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, "12345")
	}))
	defer server.Close()
	r := NewResolver(ResolveOptions{MaxBytes: 4, HTTPClient: server.Client()})
	defer r.Close()
	if _, err := ReadAll(context.Background(), r, Locator{URL: server.URL}, 100); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("HTTP размер: %v", err)
	}
	if _, err := r.Open(context.Background(), Locator{URL: server.URL + "/missing"}); err == nil {
		t.Fatal("HTTP ошибка проигнорирована")
	}
	if _, err := r.Open(context.Background(), Locator{URL: strings.Replace(server.URL, "http://", "http://user:secret@", 1)}); err == nil {
		t.Fatal("приняты учётные данные URL")
	}
}

func TestHTTPReaderCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "a")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	r := NewResolver(ResolveOptions{HTTPClient: server.Client()})
	defer r.Close()
	ctx, cancel := context.WithCancel(context.Background())
	reader, err := r.Open(ctx, Locator{URL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	cancel()
	if _, err := io.ReadAll(reader); !errors.Is(err, context.Canceled) {
		t.Fatalf("отмена HTTP: %v", err)
	}
}

func TestResolverActiveStreamLimitHonorsContext(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "book.txt")
	if err := os.WriteFile(filename, []byte("book"), 0600); err != nil {
		t.Fatal(err)
	}
	r := NewResolver(ResolveOptions{MaxConcurrentReads: 1})
	defer r.Close()
	first, err := r.Open(context.Background(), Locator{Path: filename})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := r.Open(ctx, Locator{Path: filename}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("очередь не отменена: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := r.Open(context.Background(), Locator{Path: filename})
	if err != nil {
		t.Fatal(err)
	}
	second.Close()
}
