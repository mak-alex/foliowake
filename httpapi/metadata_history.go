package httpapi

import "net/http"

func (h *handler) metadataHistory(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	value, err := h.app.Catalog.MetadataHistory(r.Context(), r.PathValue("id"), integer(query.Get("limit"), 24), integer(query.Get("offset"), 0))
	result(w, value, err)
}

func (h *handler) undoMetadata(w http.ResponseWriter, r *http.Request) {
	value, err := h.app.UndoMetadata(r.Context(), r.PathValue("id"), r.PathValue("revision"))
	result(w, value, err)
}
