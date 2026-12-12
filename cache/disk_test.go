package cache_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"libreshelf/cache"
	"os"
	"sync"
	"testing"
)

// TestDisk проверяет вытеснение, восстановление, ограничения ключей и конкурентность.
func TestDisk(t *testing.T) {
	ctx := context.Background()
	t.Run("LRU и восстановление MIME", func(t *testing.T) {
		dir := t.TempDir()
		d, err := cache.New(cache.Options{Dir: dir, MaxBytes: 3000})
		if err != nil {
			t.Fatal(err)
		}
		body := bytes.Repeat([]byte("a"), 1000)
		path, err := d.Put(ctx, "a", body, "image/png")
		if err != nil {
			t.Fatal(err)
		}
		if raw, e := os.ReadFile(path); e != nil || !bytes.Equal(raw, body) {
			t.Fatalf("payload path: %v", e)
		}
		if _, err = d.Put(ctx, "b", body, "image/jpeg"); err != nil {
			t.Fatal(err)
		}
		if _, _, err = d.Get(ctx, "a"); err != nil {
			t.Fatal(err)
		}
		if _, err = d.Put(ctx, "c", body, "image/webp"); err != nil {
			t.Fatal(err)
		}
		if _, _, err = d.Get(ctx, "b"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("LRU victim: %v", err)
		}
		if stats := d.Stats(); stats.Entries != 2 || stats.Bytes > 3000 || stats.PayloadBytes != 2000 {
			t.Fatalf("stats: %+v", stats)
		}
		if _, err = d.Put(ctx, "oversize", bytes.Repeat([]byte("x"), 3000), "image/png"); !errors.Is(err, cache.ErrTooLarge) {
			t.Fatalf("oversize: %v", err)
		}
		if d.Stats().Entries != 2 {
			t.Fatal("oversized object evicted existing entries")
		}
		if err = d.Close(); err != nil {
			t.Fatal(err)
		}
		if _, _, err = d.Get(ctx, "a"); !errors.Is(err, cache.ErrClosed) {
			t.Fatalf("closed: %v", err)
		}
		if err = d.Close(); err != nil {
			t.Fatal(err)
		}
		d, err = cache.New(cache.Options{Dir: dir, MaxBytes: 3000})
		if err != nil {
			t.Fatal(err)
		}
		data, mime, err := d.Get(ctx, "c")
		if err != nil || mime != "image/webp" || !bytes.Equal(data, body) {
			t.Fatalf("persistent entry: mime=%q err=%v", mime, err)
		}
		if err = d.Close(); err != nil {
			t.Fatal(err)
		}
		d, err = cache.New(cache.Options{Dir: dir, MaxBytes: 1500})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		if stats := d.Stats(); stats.Entries != 1 || stats.Bytes > 1500 {
			t.Fatalf("startup shrink: %+v", stats)
		}
	})
	t.Run("безопасные ключи и отмена", func(t *testing.T) {
		d, err := cache.New(cache.Options{Dir: t.TempDir(), MaxBytes: 4096})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		for _, key := range []string{"", "..", "../outside", "/absolute", `a\b`, "a/b", "a..b", ".hidden", "a%2fb"} {
			if _, e := d.Put(ctx, key, []byte("x"), "image/png"); !errors.Is(e, cache.ErrInvalidKey) {
				t.Errorf("key %q: %v", key, e)
			}
			if _, _, e := d.Get(ctx, key); !errors.Is(e, cache.ErrInvalidKey) {
				t.Errorf("get key %q: %v", key, e)
			}
		}
		if _, e := d.Put(ctx, "mime", nil, "invalid"); !errors.Is(e, cache.ErrInvalidMIME) {
			t.Fatalf("mime: %v", e)
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if _, e := d.Put(cancelled, "cancel", []byte("x"), "image/png"); !errors.Is(e, context.Canceled) {
			t.Fatalf("cancelled put: %v", e)
		}
		if _, _, e := d.Get(cancelled, "cancel"); !errors.Is(e, context.Canceled) {
			t.Fatalf("cancelled get: %v", e)
		}
		if d.Stats().Entries != 0 {
			t.Fatal("invalid writes changed cache")
		}
	})
	t.Run("конкурентные версии payload и MIME", func(t *testing.T) {
		d, err := cache.New(cache.Options{Dir: t.TempDir(), MaxBytes: 16 << 10})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		var group sync.WaitGroup
		errorsCh := make(chan error, 8)
		for worker := 0; worker < 8; worker++ {
			group.Add(1)
			go func() {
				defer group.Done()
				for iteration := 0; iteration < 12; iteration++ {
					key := fmt.Sprintf("worker-%d", worker)
					if worker%2 == 0 {
						key = "shared"
					}
					value := fmt.Sprintf("value-%d-%d", worker, iteration)
					if _, e := d.Put(ctx, key, []byte(value), "application/x-"+value); e != nil {
						errorsCh <- e
						return
					}
					data, mime, e := d.Get(ctx, key)
					if e != nil {
						errorsCh <- e
						return
					}
					if mime != "application/x-"+string(data) {
						errorsCh <- fmt.Errorf("mixed generations: %s / %s", data, mime)
						return
					}
				}
			}()
		}
		group.Wait()
		close(errorsCh)
		for err := range errorsCh {
			t.Error(err)
		}
		if stats := d.Stats(); stats.Bytes > stats.MaxBytes {
			t.Fatalf("limit: %+v", stats)
		}
	})
}
