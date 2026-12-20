package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLocalShtormDownloadPublishesVerifiedFilesAndReusesThem(t *testing.T) {
	var sharedCalls, modelCalls atomic.Int32
	var correct atomic.Bool
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Accept-Encoding") != "identity" {
			t.Error("Запрос к источнику модели содержит непредусмотренные заголовки")
		}
		switch r.URL.Path {
		case "/shared":
			if sharedCalls.Add(1) == 1 {
				close(started)
				<-release
			}
			_, _ = io.WriteString(w, "словарь")
		case "/model":
			modelCalls.Add(1)
			if correct.Load() {
				_, _ = io.WriteString(w, "веса")
			} else {
				_, _ = io.WriteString(w, "сбой")
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	defer unblock()
	dir := t.TempDir()
	first := &readerSession{local: &localLibrary{dir: filepath.Join(dir, "offline", "owner")}}
	second := &readerSession{local: &localLibrary{dir: filepath.Join(dir, "offline", "guest")}}
	root := first.localShtormRoot()
	if root != second.localShtormRoot() {
		t.Fatal("Модели хранятся отдельно для каждого профиля")
	}
	asset := func(name, text string) localShtormAsset {
		return localShtormAsset{url: server.URL + "/" + name, path: filepath.Join(root, name),
			digest: fmt.Sprintf("%x", sha256.Sum256([]byte(text))), size: int64(len(text))}
	}
	shared, model := asset("shared", "словарь"), asset("model", "веса")
	assets := []localShtormAsset{shared, model}
	downloads := &localShtormDownloads{client: server.Client(), failures: make(map[string]string)}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	waitState := func(state string) localShtormModelStatus {
		t.Helper()
		poll := time.NewTicker(5 * time.Millisecond)
		defer poll.Stop()
		for {
			status := downloads.status("slow", assets)
			if status.State == state {
				return status
			}
			select {
			case <-ctx.Done():
				t.Fatalf("Состояние модели %q, ожидалось %q (%s)", status.State, state, status.Error)
			case <-poll.C:
			}
		}
	}
	request, endRequest := context.WithCancel(ctx)
	if err := downloads.start(request, "slow", assets); err != nil {
		t.Fatal(err)
	}
	endRequest()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("Загрузка не началась")
	}
	if err := downloads.start(ctx, "fast", assets); !errors.Is(err, errLocalShtormBusy) {
		t.Fatalf("Разрешена параллельная загрузка: %v", err)
	}
	if status := waitState("downloading"); shared.installed() || status.Bytes != 0 || status.Total != shared.size+model.size {
		t.Fatalf("Непроверенный файл появился до завершения загрузки: %+v", status)
	}
	unblock()
	if status := waitState("error"); status.Bytes != shared.size || model.installed() || status.Code != "model_install_failed" || status.Error != "Не удалось установить модель. Контрольная сумма или размер файла модели не совпали" {
		t.Fatalf("Принят файл с неправильной контрольной суммой: %+v", status)
	}
	if _, err := os.Stat(model.path + ".pending"); !os.IsNotExist(err) {
		t.Fatalf("Сохранён временный файл после сбоя: %v", err)
	}
	correct.Store(true)
	if err := downloads.start(ctx, "slow", assets); err != nil {
		t.Fatal(err)
	}
	if status := waitState("ready"); status.Bytes != status.Total || sharedCalls.Load() != 1 || modelCalls.Load() != 2 {
		t.Fatalf("Проверенный файл не использован повторно: %+v, запросов %d и %d", status, sharedCalls.Load(), modelCalls.Load())
	}
	restarted := &localShtormDownloads{}
	if status := restarted.status("slow", assets); status.State != "ready" {
		t.Fatalf("Модель недоступна после перезапуска: %+v", status)
	}
}
