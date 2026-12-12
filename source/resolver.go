package source

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ErrLimitExceeded обозначает превышение явно ограниченного объёма входных данных.
var ErrLimitExceeded = errors.New("превышен допустимый объём данных")

// ErrPartialScan означает завершение допустимой части обхода без полного снимка источника.
var ErrPartialScan = errors.New("достигнут предел страниц; каталог просмотрен частично")

// ResolveOptions ограничивает чтение, число активных потоков и удерживаемых каталогов ZIP.
type ResolveOptions struct {
	MaxBytes           int64
	MaxDownloadBytes   int64
	MaxArchiveEntries  int
	MaxOpenArchives    int
	MaxConcurrentReads int
	Timeout            time.Duration
	HTTPClient         *http.Client
}

// DefaultResolver читает файлы без распаковки архива на диск и повторно использует его каталог.
type DefaultResolver struct {
	opts     ResolveOptions
	client   *http.Client
	mu       sync.Mutex
	archives map[string]*cachedArchive
	clock    uint64
	closed   bool
	slots    chan struct{}
	done     chan struct{}
}

type cachedArchive struct {
	zr       *zip.ReadCloser
	entries  map[string]*zip.File
	info     os.FileInfo
	size     int64
	modified time.Time
	refs     int
	retained bool
	used     uint64
}

// NewResolver создаёт ограниченный разрешитель; Close освобождает кэш каталогов.
func NewResolver(opts ResolveOptions) *DefaultResolver {
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = 128 << 20
	}
	if opts.MaxDownloadBytes <= 0 {
		opts.MaxDownloadBytes = opts.MaxBytes
	}
	if opts.MaxArchiveEntries <= 0 {
		opts.MaxArchiveEntries = 100000
	}
	if opts.MaxOpenArchives <= 0 {
		opts.MaxOpenArchives = 8
	}
	if opts.MaxConcurrentReads <= 0 {
		opts.MaxConcurrentReads = 32
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 30 * time.Second
	}
	return &DefaultResolver{opts: opts, client: NewHTTPClient(opts.HTTPClient, opts.Timeout), archives: make(map[string]*cachedArchive), slots: make(chan struct{}, opts.MaxConcurrentReads), done: make(chan struct{})}
}

// NewHTTPClient сохраняет транспорт вызывающей стороны и ограничивает время и перенаправления.
func NewHTTPClient(client *http.Client, timeout time.Duration) *http.Client {
	var result http.Client
	if client != nil {
		result = *client
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if result.Timeout <= 0 || result.Timeout > timeout {
		result.Timeout = timeout
	}
	previous := result.CheckRedirect
	result.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if _, err := RequestHTTPURL(req.Context(), req.URL.String()); err != nil {
			return err
		}
		if len(via) >= 5 {
			return fmt.Errorf("слишком много перенаправлений")
		}
		if previous != nil {
			return previous(req, via)
		}
		return nil
	}
	return &result
}

// Open возвращает поток, который прекращает чтение при отмене или достижении лимита.
func (r *DefaultResolver) Open(ctx context.Context, loc Locator) (io.ReadCloser, error) {
	select {
	case <-r.done:
		return nil, os.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	case r.slots <- struct{}{}:
	}
	reader, err := r.open(ctx, loc)
	if err != nil {
		<-r.slots
		return nil, err
	}
	return &releaseReader{ReadCloser: reader, release: func() { <-r.slots }}, nil
}

func (r *DefaultResolver) open(ctx context.Context, loc Locator) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	if closed {
		return nil, os.ErrClosed
	}
	count := 0
	if loc.Path != "" {
		count++
	}
	if loc.Archive != "" {
		count++
	}
	if loc.URL != "" {
		count++
	}
	if count != 1 || (loc.Member != "" && loc.Archive == "") {
		return nil, fmt.Errorf("местоположение должно задавать ровно один источник")
	}
	if loc.Archive != "" {
		return r.openArchive(ctx, loc)
	}
	if loc.Path != "" {
		f, err := os.Open(loc.Path)
		if err != nil {
			return nil, err
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, err
		}
		if !st.Mode().IsRegular() {
			f.Close()
			return nil, fmt.Errorf("источник не является обычным файлом")
		}
		if st.Size() > r.opts.MaxBytes {
			f.Close()
			return nil, ErrLimitExceeded
		}
		return LimitReadCloser(ctx, f, r.opts.MaxBytes), nil
	}
	u, err := RequestHTTPURL(ctx, loc.URL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "LibreShelf/0.1")
	res, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		res.Body.Close()
		return nil, fmt.Errorf("источник вернул HTTP %d", res.StatusCode)
	}
	if res.ContentLength > r.opts.MaxDownloadBytes {
		res.Body.Close()
		return nil, ErrLimitExceeded
	}
	return LimitReadCloser(ctx, res.Body, r.opts.MaxDownloadBytes), nil
}

func (r *DefaultResolver) openArchive(ctx context.Context, loc Locator) (io.ReadCloser, error) {
	member, err := SafeMember(loc.Member)
	if err != nil {
		return nil, err
	}
	archivePath, err := filepath.Abs(loc.Archive)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(archivePath)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("архив не является обычным файлом")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, os.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a := r.archives[archivePath]
	if a != nil && (a.size != st.Size() || !a.modified.Equal(st.ModTime()) || !os.SameFile(a.info, st)) {
		r.removeArchive(archivePath, a)
		a = nil
	}
	if a == nil {
		zr, err := zip.OpenReader(archivePath)
		if err != nil {
			return nil, err
		}
		if len(zr.File) > r.opts.MaxArchiveEntries {
			zr.Close()
			return nil, ErrLimitExceeded
		}
		entries := make(map[string]*zip.File, len(zr.File))
		for _, f := range zr.File {
			if err := ctx.Err(); err != nil {
				zr.Close()
				return nil, err
			}
			name, err := SafeMember(f.Name)
			if err != nil {
				zr.Close()
				return nil, err
			}
			if f.FileInfo().IsDir() {
				continue
			}
			if _, exists := entries[name]; exists {
				zr.Close()
				return nil, fmt.Errorf("неоднозначное имя записи ZIP %q", name)
			}
			entries[name] = f
		}
		a = &cachedArchive{zr: zr, entries: entries, info: st, size: st.Size(), modified: st.ModTime(), retained: true}
		r.archives[archivePath] = a
		for len(r.archives) > r.opts.MaxOpenArchives {
			var oldestPath string
			var oldest *cachedArchive
			for p, candidate := range r.archives {
				if candidate == a {
					continue
				}
				if oldest == nil || candidate.used < oldest.used {
					oldestPath, oldest = p, candidate
				}
			}
			if oldest == nil {
				break
			}
			r.removeArchive(oldestPath, oldest)
		}
	}
	r.clock++
	a.used = r.clock
	f, ok := a.entries[member]
	if !ok {
		return nil, fmt.Errorf("запись %q отсутствует в ZIP: %w", member, os.ErrNotExist)
	}
	if f.UncompressedSize64 > uint64(r.opts.MaxBytes) {
		return nil, ErrLimitExceeded
	}
	reader, err := f.Open()
	if err != nil {
		return nil, err
	}
	a.refs++
	wrapped := &releaseReader{ReadCloser: reader, release: func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		a.refs--
		if !a.retained && a.refs == 0 {
			a.zr.Close()
		}
	}}
	return LimitReadCloser(ctx, wrapped, r.opts.MaxBytes), nil
}

func (r *DefaultResolver) removeArchive(p string, a *cachedArchive) {
	delete(r.archives, p)
	a.retained = false
	if a.refs == 0 {
		a.zr.Close()
	}
}

// InvalidateArchive сбрасывает каталог изменённого ZIP после внешней проверки его содержимого.
func (r *DefaultResolver) InvalidateArchive(path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if archive := r.archives[absolute]; archive != nil {
		r.removeArchive(absolute, archive)
	}
	return nil
}

// Close запрещает новые операции; уже открытые записи закрывают свои архивы после чтения.
func (r *DefaultResolver) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		close(r.done)
	}
	for p, a := range r.archives {
		r.removeArchive(p, a)
	}
	return nil
}

type releaseReader struct {
	io.ReadCloser
	release func()
	once    sync.Once
	err     error
}

func (r *releaseReader) Close() error {
	r.once.Do(func() { r.err = r.ReadCloser.Close(); r.release() })
	return r.err
}

type limitedReadCloser struct {
	ctx context.Context
	io.ReadCloser
	remaining int64
}

// LimitReadCloser проверяет контекст и возвращает ошибку вместо молчаливого усечения данных.
func LimitReadCloser(ctx context.Context, rc io.ReadCloser, max int64) io.ReadCloser {
	if max < 0 {
		max = 0
	}
	return &limitedReadCloser{ctx: ctx, ReadCloser: rc, remaining: max}
}

func (r *limitedReadCloser) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	if r.remaining == 0 {
		var probe [1]byte
		n, err := r.ReadCloser.Read(probe[:])
		if n > 0 {
			return 0, ErrLimitExceeded
		}
		return 0, err
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := r.ReadCloser.Read(p)
	r.remaining -= int64(n)
	return n, err
}

// ReadAll читает одну публикацию с дополнительным лимитом вызывающей стороны и закрывает поток.
func ReadAll(ctx context.Context, resolver Resolver, loc Locator, max int64) ([]byte, error) {
	if max <= 0 {
		max = 128 << 20
	}
	r, err := resolver.Open(ctx, loc)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(LimitReadCloser(ctx, r, max))
}
