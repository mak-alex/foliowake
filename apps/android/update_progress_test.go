package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"libreshelf/web"
)

func TestUpdateProgressReportsStreamAndInstallerFailure(t *testing.T) {
	const prefix, suffix = "apk part one ", "apk part two"
	body := prefix + suffix
	build := web.AndroidPackage{Version: "0.3.0", Code: 300, Size: int64(len(body)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(body)))}
	release := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case web.AndroidUpdatePath:
			_ = json.NewEncoder(w).Encode(build)
		case web.AndroidPackagePath:
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			_, _ = io.WriteString(w, prefix)
			w.(http.Flusher).Flush()
			select {
			case <-release:
				_, _ = io.WriteString(w, suffix)
			case <-r.Context().Done():
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	origin, _ := url.Parse(server.URL)
	s := newReaderSession(ctx, pairing{origin: origin}, lanClient())
	defer s.close()
	read := func() androidUpdateProgress {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, s.androidOrigin()+"/android/update-progress", nil))
		var progress androidUpdateProgress
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &progress) != nil {
			t.Fatalf("Неверный ответ о ходе обновления: %d %s", w.Code, w.Body)
		}
		return progress
	}
	if got := read(); got.Stage != "idle" || got.Attempt != 0 {
		t.Fatalf("До нажатия установки получено %+v", got)
	}
	start := s.beginUpdate()
	if got := read(); got.Stage != "checking" || got.Attempt != 1 {
		t.Fatalf("Проверка не отразилась до первого сетевого запроса: %+v", got)
	}
	done := make(chan androidUpdateProgress, 1)
	installing := make(chan androidUpdateProgress, 1)
	destination := filepath.Join(t.TempDir(), "verified-update.apk")
	go func() {
		done <- s.runUpdate(destination, build.Version, start, func(context.Context) (int64, error) { return 299, nil }, func(_ context.Context, path string) error {
			installing <- s.currentUpdateProgress()
			if b, err := os.ReadFile(path); err != nil || string(b) != body {
				return errors.New("в установщик передана неверная сборка")
			}
			return errors.New("требуется разрешение Android")
		})
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		got := read()
		if got.Stage == "downloading" && got.Received == int64(len(prefix)) && got.Total == build.Size && got.Attempt == 1 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("Не получен промежуточный объём загрузки: %+v", got)
		case <-ticker.C:
		}
	}
	release <- struct{}{}
	select {
	case terminal := <-done:
		s.publishUpdate(terminal)
	case <-ctx.Done():
		t.Fatal("Установка не вернула результат")
	}
	if got := <-installing; got.Stage != "installing" || got.Received != build.Size {
		t.Fatalf("Установщик вызван до проверки полного файла: %+v", got)
	}
	if got := read(); got.Stage != "error" || got.Code != "update_unavailable" || got.Error != "требуется разрешение Android" || got.Received != build.Size {
		t.Fatalf("Пользователь не получил ошибку установщика: %+v", got)
	}
	retry := s.beginUpdate()
	if retry.Stage != "checking" || retry.Attempt != 2 || retry.Received != 0 || retry.Error != "" || retry.Code != "" {
		t.Fatalf("Повторная попытка не начала загрузку заново: %+v", retry)
	}
	release <- struct{}{}
	s.publishUpdate(s.runUpdate(destination, build.Version, retry, func(context.Context) (int64, error) { return 299, nil }, func(context.Context, string) error { return nil }))
	if got := read(); got.Stage != "handed_off" || got.Attempt != 2 || got.Received != build.Size || got.Error != "" || got.Code != "" {
		t.Fatalf("Не отражена передача установщику Android: %+v", got)
	}
}
