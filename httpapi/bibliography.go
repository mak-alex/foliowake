package httpapi

import (
	"libreshelf/catalog"
	"net/http"
)

func (h *handler) authors(w http.ResponseWriter, r *http.Request) {
	q, err := catalog.QueryFromValues(r.URL.Query())
	if err != nil {
		failure(w, err)
		return
	}
	value, err := h.app.Catalog.Authors(r.Context(), q)
	result(w, value, err)
}

func (h *handler) series(w http.ResponseWriter, r *http.Request) {
	q, err := catalog.QueryFromValues(r.URL.Query())
	if err != nil {
		failure(w, err)
		return
	}
	value, err := h.app.Catalog.Series(r.Context(), q)
	result(w, value, err)
}

func (h *handler) seriesOrder(w http.ResponseWriter, r *http.Request) {
	q, err := catalog.QueryFromValues(r.URL.Query())
	if err != nil {
		failure(w, err)
		return
	}
	value, err := h.app.Catalog.SeriesOrder(r.Context(), q)
	result(w, value, err)
}

func (h *handler) nextInSeries(w http.ResponseWriter, r *http.Request) {
	value, err := h.app.Catalog.NextInSeries(r.Context(), r.PathValue("id"))
	result(w, map[string]*catalog.Record{"next": value}, err)
}
