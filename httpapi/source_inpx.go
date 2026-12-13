package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"os"

	"libreshelf/jobs"
	"libreshelf/service"
	"libreshelf/source"
)

const (
	sourceINPXRoute         = "GET /api/v1/sources/{id}/inpx"
	sourceINPXSettingRoute  = "PUT /api/v1/sources/{id}/inpx"
	sourceINPXDownloadRoute = "GET /api/v1/sources/{id}/inpx/{kind}"
	sourceINPXEnrichRoute   = "POST /api/v1/sources/{id}/inpx/folders/{folder}/enrich"
	sourceINPXCancelRoute   = "DELETE /api/v1/sources/{id}/inpx/folders/{folder}/enrich"
)

func (h *handler) canManageLocalSource(r *http.Request) bool {
	identity := requestCredentials(r)
	return identity.owner && (r.TLS != nil || !h.mobile && identity.secure)
}

func (h *handler) enrichSourceFolder(w http.ResponseWriter, r *http.Request) {
	if !h.requireSourceINPX(w, r) {
		return
	}
	var job jobs.Snapshot
	var err error
	if r.Method == http.MethodDelete {
		job, err = h.app.CancelSourceFolderEnrichment(r.Context(), r.PathValue("id"), r.PathValue("folder"), r.URL.Query().Get("job_id"))
	} else {
		job, err = h.app.EnrichSourceFolder(r.Context(), r.PathValue("id"), r.PathValue("folder"))
	}
	switch {
	case err == nil:
		respond(w, job)
	case errors.Is(err, os.ErrNotExist):
		http.NotFound(w, r)
	case errors.Is(err, service.ErrFolderEnrichBusy):
		authError(w, http.StatusConflict, "folder_enrich_busy", err)
	default:
		authError(w, http.StatusServiceUnavailable, "folder_enrich_unavailable", errors.New("не удалось изменить задачу для этой подпапки"))
	}
}

func (h *handler) requireSourceINPX(w http.ResponseWriter, r *http.Request) bool {
	if h.canManageLocalSource(r) {
		return true
	}
	http.Error(w, "Индексы источника доступны владельцу в защищённом подключении", http.StatusForbidden)
	return false
}

func (h *handler) sourceINPX(w http.ResponseWriter, r *http.Request) {
	if !h.requireSourceINPX(w, r) {
		return
	}
	view, err := h.app.SourceINPXStatusWithCounts(r.Context(), r.PathValue("id"), r.URL.Query().Get("counts"))
	if errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Не удалось проверить состояние индекса", http.StatusServiceUnavailable)
		return
	}
	respond(w, view)
}

func (h *handler) setSourceINPX(w http.ResponseWriter, r *http.Request) {
	if !h.requireSourceINPX(w, r) {
		return
	}
	var setting struct {
		MaintainINPX *bool    `json:"maintain_inpx"`
		INPXFolders  []string `json:"inpx_folders,omitempty"`
	}
	if err := decode(w, r, &setting); err != nil {
		failure(w, err)
		return
	}
	if setting.MaintainINPX == nil {
		failure(w, errors.New("укажите настройку maintain_inpx"))
		return
	}
	if err := h.app.SetSourceINPXWithFolders(r.Context(), r.PathValue("id"), *setting.MaintainINPX, setting.INPXFolders); err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			http.NotFound(w, r)
		case errors.Is(err, service.ErrINPXSourceFolder), errors.Is(err, source.ErrINPXFolders):
			failure(w, err)
		default:
			http.Error(w, "Не удалось сохранить настройку индекса", http.StatusServiceUnavailable)
		}
		return
	}
	respond(w, setting)
}

func (h *handler) downloadSourceINPX(w http.ResponseWriter, r *http.Request) {
	if !h.requireSourceINPX(w, r) {
		return
	}
	id, kind := r.PathValue("id"), r.PathValue("kind")
	query, err := url.ParseQuery(r.URL.RawQuery)
	var index *os.File
	if err == nil {
		switch folder := query["folder"]; len(folder) {
		case 0:
			index, err = h.app.OpenSourceINPX(r.Context(), id, kind)
		case 1:
			index, err = h.app.OpenSourceFolderINPX(r.Context(), id, folder[0], kind)
		default:
			err = os.ErrNotExist
		}
	}
	if err != nil {
		authError(w, http.StatusNotFound, "inpx_unavailable", errors.New("Индекс пока недоступен"))
		return
	}
	serveINPX(w, r, kind, index)
}
