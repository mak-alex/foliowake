package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"libreshelf-android/internal/platformandroid"
)

func TestCrashDiagnostics(t *testing.T) {
	s := newReaderSession(t.Context(), pairing{}, nil)
	defer s.close()
	req := httptest.NewRequest(http.MethodGet, s.androidOrigin()+"/diagnostics/crashes", nil)
	foreign := req.Clone(t.Context())
	foreign.Header.Set("Origin", "https://example.invalid")
	forbidden := httptest.NewRecorder()
	s.ServeHTTP(forbidden, foreign)
	if forbidden.Code != http.StatusForbidden {
		t.Fatal("диагностика доступна постороннему источнику")
	}

	w := httptest.NewRecorder()
	crashDiagnostics(func(ctx context.Context) (platformandroid.ExitHistoryResult, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("время чтения диагностики не ограничено")
		}
		return platformandroid.ExitHistoryResult{
			Supported: true, Version: "0.3.2", OSVersion: "Android 16 (API 36)",
			Events: []platformandroid.ExitEvent{{Reason: "renderer_gone", TimestampMS: 123, Detail: "crashed"}},
		}, nil
	})(w, req)
	var report struct {
		Platform string `json:"platform"`
		platformandroid.ExitHistoryResult
	}
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" ||
		json.NewDecoder(w.Body).Decode(&report) != nil || report.Platform != "android" ||
		!report.Supported || report.Version != "0.3.2" || len(report.Events) != 1 || report.Events[0].Reason != "renderer_gone" {
		t.Fatalf("неожиданный диагностический отчёт: %+v", report)
	}

	failure := httptest.NewRecorder()
	crashDiagnostics(func(context.Context) (platformandroid.ExitHistoryResult, error) {
		return platformandroid.ExitHistoryResult{}, errors.New("данные среды исполнения")
	})(failure, req)
	if failure.Code != http.StatusServiceUnavailable || failure.Header().Get("Cache-Control") != "no-store" ||
		strings.Contains(failure.Body.String(), "данные среды исполнения") {
		t.Fatal("сбой чтения диагностики раскрыл подробности среды исполнения")
	}
}
