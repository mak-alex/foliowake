package httpapi

import (
	"errors"
	"net/http"
	"os"

	"libreshelf/book"
	"libreshelf/service"
)

const (
	sourceComicAliasesRoute = "PUT /api/v1/sources/{id}/comic-aliases"
	sourceComicScanRoute    = "POST /api/v1/sources/{id}/comic-aliases/scan"
)

func (h *handler) setSourceComicAliases(w http.ResponseWriter, r *http.Request) {
	if !h.canManageLocalSource(r) {
		http.Error(w, "Варианты серий доступны владельцу в защищённом подключении", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
	var setting struct {
		Rules []book.ComicSeriesAlias `json:"comic_series_aliases"`
	}
	if err := decode(w, r, &setting); err != nil {
		failure(w, err)
		return
	}
	if setting.Rules == nil {
		failure(w, errors.New("укажите список вариантов серий"))
		return
	}
	err := h.app.SetSourceComicAliases(r.Context(), r.PathValue("id"), setting.Rules)
	if errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	result(w, setting, err)
}

func (h *handler) scanSourceComicAliases(w http.ResponseWriter, r *http.Request) {
	if !h.canManageLocalSource(r) {
		http.Error(w, "Варианты серий доступны владельцу в защищённом подключении", http.StatusForbidden)
		return
	}
	job, err := h.app.ScanSourceComicAliases(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, os.ErrNotExist):
		http.NotFound(w, r)
	case errors.Is(err, service.ErrComicAliasScanActive):
		authError(w, http.StatusConflict, "source_scan_active", err)
	default:
		result(w, job, err)
	}
}
