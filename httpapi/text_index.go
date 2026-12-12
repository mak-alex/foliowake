package httpapi

import (
	"libreshelf/service"
	"net/http"
)

func (h *handler) textCoverage(w http.ResponseWriter, r *http.Request) {
	value, err := h.app.TextCoverage(r.Context(), r.URL.Query().Get("source_id"))
	result(w, value, err)
}

func (h *handler) indexText(w http.ResponseWriter, r *http.Request) {
	var selection service.TextIndexSelection
	if err := decode(w, r, &selection); err != nil {
		failure(w, err)
		return
	}
	value, err := h.app.IndexText(selection)
	result(w, value, err)
}

func (h *handler) textSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	h.noteSearchActivity(r, q.Get("q"))
	value, err := h.app.SearchText(r.Context(), q.Get("q"), q.Get("source_id"), integer(q.Get("limit"), 60), integer(q.Get("offset"), 0))
	result(w, value, err)
}
