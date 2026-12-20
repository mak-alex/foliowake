package httpapi

import (
	"errors"
	"libreshelf/service"
	"net/http"
)

const (
	shtormInstallGet    = "GET /api/v1/narration/install"
	shtormInstallPost   = "POST /api/v1/narration/install"
	shtormInstallDelete = "DELETE /api/v1/narration/install"
	shtormInstallHeader = "X-LibreShelf-Narration-Install"
)

func (h *handler) shtormInstall(w http.ResponseWriter, r *http.Request) {
	if !h.canManageLocalSource(r) {
		authError(w, http.StatusForbidden, "narration_install_owner", errors.New("установка голосов доступна владельцу в защищённом подключении"))
		return
	}
	switch r.Method {
	case http.MethodGet:
		respond(w, h.app.ShtormInstallStatus())
	case http.MethodPost:
		var input struct {
			Model   string `json:"model"`
			Confirm bool   `json:"confirm"`
		}
		if err := decode(w, r, &input); err != nil {
			failure(w, err)
			return
		}
		if !input.Confirm {
			failure(w, errors.New("подтвердите установку серверного голоса и загрузку файлов"))
			return
		}
		job, err := h.app.InstallShtorm(input.Model)
		switch {
		case err == nil:
			respond(w, job)
		case errors.Is(err, service.ErrShtormInstallBusy):
			authError(w, http.StatusConflict, "narration_install_busy", err)
		case errors.Is(err, service.ErrShtormInstallUnavailable):
			authError(w, http.StatusServiceUnavailable, "narration_install_unavailable", err)
		default:
			failure(w, err)
		}
	case http.MethodDelete:
		job, err := h.app.CancelShtormInstall()
		result(w, job, err)
	}
}
