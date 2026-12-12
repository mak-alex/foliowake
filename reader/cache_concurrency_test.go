package reader_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/txt"
	"libreshelf/reader"
	"libreshelf/source"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testCacheBytes = 600

// TestSlowResourceDoesNotSuspendCacheQuota воспроизводит ожидание источника и незавершённое копирование.
func TestSlowResourceDoesNotSuspendCacheQuota(t *testing.T) {
	for _, stage := range []string{"resolver", "copy"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			root := t.TempDir()
			cacheDir := filepath.Join(root, "cache")
			slowPath := writeSizedText(t, root, "slow.txt", 200)
			base := source.NewResolver(source.ResolveOptions{MaxBytes: 512})
			defer base.Close()
			gate := newOperationGate()
			defer gate.release()
			resolver := &slowResolver{Resolver: base, target: slowPath, stage: stage, gate: gate}
			manager := newTestManager(t, cacheDir, resolver, nil)
			defer manager.Close()
			type result struct {
				file *reader.PreparedFile
				err  error
			}
			completed := make(chan result, 1)
			done := make(chan struct{})
			go func() {
				defer close(done)
				file, err := manager.Acquire(ctx, source.Locator{Path: slowPath}, "txt")
				completed <- result{file, err}
			}()
			defer func() {
				cancel()
				gate.release()
				awaitDone(t, done)
				select {
				case result := <-completed:
					_ = result.file.Close()
				default:
				}
			}()
			gate.await(t, ctx)
			runInspections(t, ctx, manager, root, cacheDir, "")
			if stage == "copy" {
				files, err := filepath.Glob(filepath.Join(cacheDir, ".prepare-*"))
				if err != nil || len(files) != 1 {
					t.Fatalf("частный файл незавершённого копирования потерян: %v, %v", files, err)
				}
				info, err := os.Stat(files[0])
				if err != nil || info.Size() != 96 {
					t.Fatalf("частный файл был изменён очисткой кэша: %v, %v", info, err)
				}
			}
			gate.release()
			select {
			case result := <-completed:
				if result.err != nil {
					t.Fatal(result.err)
				}
				data, err := os.ReadFile(result.file.Path)
				if err != nil || len(data) != 200 {
					t.Fatalf("подготовленный файл недоступен: len=%d, err=%v", len(data), err)
				}
				_ = result.file.Close()
			case <-ctx.Done():
				t.Fatal("подготовка не завершилась после разблокирования")
			}
			assertPublishedBudget(t, cacheDir)
		})
	}
}

// TestSlowReaderOperationPreservesQuotaAndActiveFile проверяет длительный разбор и отрисовку без глобальной блокировки.
func TestSlowReaderOperationPreservesQuotaAndActiveFile(t *testing.T) {
	for _, operation := range []string{"open", "render"} {
		t.Run(operation, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			root := t.TempDir()
			cacheDir := filepath.Join(root, "cache")
			path := writeSizedText(t, root, "interactive.probe", 200)
			resolver := source.NewResolver(source.ResolveOptions{MaxBytes: 512})
			defer resolver.Close()
			gate := newOperationGate()
			defer gate.release()
			handler := &slowHandler{Handler: txt.New(format.Options{MaxFileBytes: 512}), gate: gate, operation: operation}
			manager := newTestManager(t, cacheDir, resolver, handler)
			defer manager.Close()
			type result struct {
				session *reader.Session
				data    []byte
				err     error
			}
			var session *reader.Session
			if operation == "render" {
				var err error
				session, err = manager.Open(ctx, source.Locator{Path: path}, "probe")
				if err != nil {
					t.Fatal(err)
				}
			}
			completed := make(chan result, 1)
			done := make(chan struct{})
			go func() {
				defer close(done)
				if operation == "open" {
					opened, err := manager.Open(ctx, source.Locator{Path: path}, "probe")
					completed <- result{session: opened, err: err}
					return
				}
				data, _, err := manager.RenderPage(ctx, session.ID, 1, 120)
				completed <- result{session: session, data: data, err: err}
			}()
			defer func() {
				cancel()
				gate.release()
				awaitDone(t, done)
			}()
			heldPath := gate.await(t, ctx)
			runInspections(t, ctx, manager, root, cacheDir, heldPath)
			tooLarge := writeSizedText(t, root, "background-large.txt", 451)
			err := manager.Inspect(ctx, source.Locator{Path: tooLarge}, "txt", func(*book.Document) error {
				t.Fatal("инспекция не должна начинать разбор при занятом бюджете")
				return nil
			})
			if !errors.Is(err, reader.ErrCacheBusy) {
				t.Fatalf("ожидалась временная нехватка кэша, получено: %v", err)
			}
			if operation == "render" {
				if _, err := manager.Get(session.ID); err != nil {
					t.Fatalf("фоновая инспекция вытеснила интерактивную сессию: %v", err)
				}
			}
			assertPublishedBudget(t, cacheDir)
			gate.release()
			select {
			case result := <-completed:
				if result.err != nil {
					t.Fatal(result.err)
				}
				if _, err := manager.Get(result.session.ID); err != nil {
					t.Fatalf("сессия отсутствует после завершения: %v", err)
				}
				if operation == "render" {
					if _, err := png.Decode(bytes.NewReader(result.data)); err != nil {
						t.Fatalf("отрисовка не вернула целое PNG: %v", err)
					}
				}
			case <-ctx.Done():
				t.Fatal("операция ридера не завершилась после разблокирования")
			}
			assertPublishedBudget(t, cacheDir)
		})
	}
}

func newTestManager(t *testing.T, dir string, resolver source.Resolver, extra format.Handler) *reader.Manager {
	t.Helper()
	registry := format.NewRegistry()
	if err := registry.Register(txt.New(format.Options{MaxFileBytes: 512})); err != nil {
		t.Fatal(err)
	}
	if extra != nil {
		if err := registry.Register(extra); err != nil {
			t.Fatal(err)
		}
	}
	manager, err := reader.New(registry, resolver, reader.Options{CacheDir: dir, MaxFileBytes: 512, MaxCacheBytes: testCacheBytes, MaxDocuments: 3})
	if err != nil {
		t.Fatal(err)
	}
	return manager
}

func writeSizedText(t *testing.T, root, name string, size int) string {
	t.Helper()
	path := filepath.Join(root, name)
	text := name + " " + strings.Repeat("a", size-len(name)-1)
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runInspections(t *testing.T, ctx context.Context, manager *reader.Manager, root, cacheDir, heldPath string) {
	t.Helper()
	for i := 0; i < 24; i++ {
		name := fmt.Sprintf("background-%02d.txt", i)
		path := writeSizedText(t, root, name, 200)
		err := manager.Inspect(ctx, source.Locator{Path: path}, "txt", func(doc *book.Document) error {
			if len(doc.Chapters) != 1 || len(doc.Chapters[0].Blocks) != 1 || !strings.Contains(doc.Chapters[0].Blocks[0].Text, name) {
				return errors.New("реальный текстовый документ не разобран")
			}
			return nil
		})
		if err != nil {
			t.Fatalf("инспекция %d при незавершённой операции: %v", i, err)
		}
		if heldPath != "" {
			if data, err := os.ReadFile(heldPath); err != nil || len(data) != 200 {
				t.Fatalf("активный файл утрачен после инспекции %d: len=%d, err=%v", i, len(data), err)
			}
		}
		assertPublishedBudget(t, cacheDir)
	}
}

func assertPublishedBudget(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var size int64
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().IsRegular() {
			size += info.Size()
		}
	}
	if size > testCacheBytes {
		t.Fatalf("длительная операция отключила квоту кэша: %d > %d", size, testCacheBytes)
	}
}

type operationGate struct {
	entered chan string
	resume  chan struct{}
	once    sync.Once
}

func newOperationGate() *operationGate {
	return &operationGate{entered: make(chan string, 1), resume: make(chan struct{})}
}

func (g *operationGate) wait(ctx context.Context, path string) error {
	g.entered <- path
	select {
	case <-g.resume:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *operationGate) release() { g.once.Do(func() { close(g.resume) }) }

func (g *operationGate) await(t *testing.T, ctx context.Context) string {
	t.Helper()
	select {
	case path := <-g.entered:
		return path
	case <-ctx.Done():
		t.Fatal("контрольная операция не достигла точки ожидания")
		return ""
	}
}

func awaitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Error("горутинa операции не завершилась после отмены")
	}
}

type slowResolver struct {
	source.Resolver
	target string
	stage  string
	gate   *operationGate
}

func (r *slowResolver) Open(ctx context.Context, loc source.Locator) (io.ReadCloser, error) {
	if loc.Path != r.target {
		return r.Resolver.Open(ctx, loc)
	}
	if r.stage == "resolver" {
		if err := r.gate.wait(ctx, loc.Path); err != nil {
			return nil, err
		}
		return r.Resolver.Open(ctx, loc)
	}
	file, err := r.Resolver.Open(ctx, loc)
	if err != nil {
		return nil, err
	}
	return &slowReadCloser{ReadCloser: file, ctx: ctx, gate: r.gate, prefix: 96, path: loc.Path}, nil
}

type slowReadCloser struct {
	io.ReadCloser
	ctx      context.Context
	gate     *operationGate
	path     string
	prefix   int
	released bool
}

func (r *slowReadCloser) Read(p []byte) (int, error) {
	if r.prefix > 0 {
		n, err := r.ReadCloser.Read(p[:min(len(p), r.prefix)])
		r.prefix -= n
		return n, err
	}
	if !r.released {
		if err := r.gate.wait(r.ctx, r.path); err != nil {
			return 0, err
		}
		r.released = true
	}
	return r.ReadCloser.Read(p)
}

type slowHandler struct {
	*txt.Handler
	gate      *operationGate
	operation string
}

func (*slowHandler) ID() string           { return "probe" }
func (*slowHandler) Extensions() []string { return []string{".probe"} }
func (*slowHandler) Capabilities() book.Capabilities {
	return book.Capabilities{Text: true, FixedLayout: true, PageRendering: true}
}

func (h *slowHandler) Open(ctx context.Context, path string) (*book.Document, error) {
	doc, err := h.Handler.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	doc.Format = h.ID()
	doc.Capabilities = h.Capabilities()
	doc.Pages = 1
	if h.operation == "open" {
		if err := h.gate.wait(ctx, path); err != nil {
			return nil, err
		}
	}
	return doc, nil
}

func (h *slowHandler) RenderPage(ctx context.Context, path string, page, dpi int) ([]byte, string, error) {
	if err := h.gate.wait(ctx, path); err != nil {
		return nil, "", err
	}
	if _, err := os.ReadFile(path); err != nil {
		return nil, "", err
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		return nil, "", err
	}
	return buffer.Bytes(), "image/png", nil
}
