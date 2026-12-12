package httpapi

import (
	"libreshelf/catalog"
	"libreshelf/service"
	"net/http"
)

func (h *handler) textCoverage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	scope := catalog.TextScope{SourceID: q.Get("source_id"), CollectionID: q.Get("collection_id")}
	value, err := h.app.TextCoverage(r.Context(), scope)
	result(w, struct {
		catalog.TextCoverage
		CollectionID string `json:"collection_id,omitempty"`
	}{value, scope.CollectionID}, err)
}

func (h *handler) indexText(w http.ResponseWriter, r *http.Request) {
	var selection service.TextIndexSelection
	if err := decode(w, r, &selection); err != nil {
		failure(w, err)
		return
	}
	value, err := h.app.IndexText(r.Context(), selection)
	result(w, value, err)
}

func (h *handler) textSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	h.noteSearchActivity(r, q.Get("q"))
	scope := catalog.TextScope{SourceID: q.Get("source_id"), CollectionID: q.Get("collection_id")}
	value, err := h.app.SearchText(r.Context(), q.Get("q"), scope, integer(q.Get("limit"), 60), integer(q.Get("offset"), 0))
	result(w, struct {
		catalog.Page[catalog.TextHit]
		CollectionID string `json:"collection_id,omitempty"`
	}{value, scope.CollectionID}, err)
}
