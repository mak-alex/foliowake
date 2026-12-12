package main

import (
	"context"
	"net/http"
	"time"

	"libreshelf-android/internal/platformandroid"
)

func crashDiagnostics(read func(context.Context) (platformandroid.ExitHistoryResult, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		history, err := read(ctx)
		if err != nil {
			offlineError(w, http.StatusServiceUnavailable, "diagnostics_unavailable", "Не удалось открыть диагностику Android")
			return
		}
		offlineJSON(w, http.StatusOK, struct {
			Platform string `json:"platform"`
			platformandroid.ExitHistoryResult
		}{Platform: "android", ExitHistoryResult: history})
	}
}
