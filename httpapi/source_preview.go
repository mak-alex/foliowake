package httpapi

import (
	"libreshelf/source"
	"net/http"
)

func (h *handler) previewSource(w http.ResponseWriter, r *http.Request) {
	def := source.Definition{Enabled: true, Recursive: true, MaxPages: 1}
	if err := decode(w, r, &def); err != nil {
		failure(w, err)
		return
	}
	value, err := h.app.PreviewSource(r.Context(), def)
	if !h.canManageLocalSource(r) {
		value.Definition.INPXFolders = nil
	}
	result(w, value, err)
}

func (h *handler) rebindSource(w http.ResponseWriter, r *http.Request) {
	var location struct {
		Path        string `json:"path"`
		ArchiveRoot string `json:"archive_root"`
	}
	if err := decode(w, r, &location); err != nil {
		failure(w, err)
		return
	}
	value, err := h.app.RebindSource(r.Context(), r.PathValue("id"), location.Path, location.ArchiveRoot)
	if !h.canManageLocalSource(r) {
		value.Source.INPXFolders = nil
	}
	if err == nil && value.ScanError != "" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusAccepted)
	}
	result(w, value, err)
}
