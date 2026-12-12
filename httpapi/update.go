package httpapi

import (
	"context"
	"errors"
	"net/http"

	"libreshelf/internal/releaseupdate"
	"libreshelf/service"
)

const (
	releaseCheckRoute  = "POST /api/v1/updates/check"
	releaseCheckHeader = "X-LibreShelf-Release-Check"
)

type releaseChecker func(context.Context, string) (releaseupdate.Result, error)

func (h *handler) releaseStatus(w http.ResponseWriter, r *http.Request) {
	if !h.releaseCheckMu.TryLock() {
		authError(w, http.StatusTooManyRequests, "release_check_running", errors.New("проверка обновлений уже выполняется"))
		return
	}
	defer h.releaseCheckMu.Unlock()
	value, err := h.checkRelease(r.Context(), service.Version)
	if err != nil {
		authError(w, http.StatusBadGateway, "release_check_unavailable", err)
		return
	}
	respond(w, struct {
		Current string `json:"current"`
		Latest  string `json:"latest"`
		URL     string `json:"release_url"`
		Notes   string `json:"notes"`
		Newer   bool   `json:"newer"`
	}{service.Version, value.Version, value.URL, value.Notes, value.Newer})
}
