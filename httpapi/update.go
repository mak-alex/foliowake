package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"libreshelf/internal/releaseupdate"
	"libreshelf/service"
)

const (
	releaseCheckRoute           = "POST /api/v1/updates/check"
	releaseCheckHeader          = "X-LibreShelf-Release-Check"
	automaticReleaseCheckHeader = "X-LibreShelf-Release-Automatic"
)

type releaseChecker func(context.Context, string) (releaseupdate.Result, error)

type releaseCheckCache struct {
	until time.Time
	value releaseupdate.Result
	err   error
}

func (h *handler) releaseStatus(w http.ResponseWriter, r *http.Request) {
	automatic := r.URL.Query().Get("background") == "1"
	desktop := h.desktop && requestCredentials(r).local
	if automatic && !desktop {
		authError(w, http.StatusForbidden, "release_check_desktop", errors.New("фоновая проверка доступна в локальном настольном приложении"))
		return
	}
	if !h.releaseCheckMu.TryLock() {
		authError(w, http.StatusTooManyRequests, "release_check_running", errors.New("проверка обновлений уже выполняется"))
		return
	}
	defer h.releaseCheckMu.Unlock()
	value, err := h.releaseCache.value, h.releaseCache.err
	if !automatic || !time.Now().Before(h.releaseCache.until) {
		value, err = h.checkRelease(r.Context(), service.Version)
		if h.desktop && r.Context().Err() == nil {
			interval := 24 * time.Hour
			if err != nil {
				interval = time.Hour
			}
			h.releaseCache = releaseCheckCache{time.Now().Add(interval), value, err}
		}
	}
	if err != nil {
		authError(w, http.StatusBadGateway, "release_check_unavailable", err)
		return
	}
	var packageSize *int64
	if desktop && value.Newer {
		var bytes int64
		if value.Package != nil {
			bytes = value.Package.Size
		}
		packageSize = &bytes
	}
	respond(w, struct {
		Current     string `json:"current"`
		Latest      string `json:"latest"`
		URL         string `json:"release_url"`
		Notes       string `json:"notes"`
		Newer       bool   `json:"newer"`
		PackageSize *int64 `json:"package_size,omitempty"`
	}{service.Version, value.Version, value.URL, value.Notes, value.Newer, packageSize})
}
