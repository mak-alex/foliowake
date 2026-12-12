package httpapi

import (
	"net/http"
	"net/url"

	"libreshelf/catalog"
)

func (h *handler) discovery(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		failure(w, err)
		return
	}
	if values.Get("limit") == "" {
		values.Set("limit", "12")
	}
	query, err := catalog.QueryFromValues(values)
	if err != nil {
		failure(w, err)
		return
	}
	page, err := h.app.Catalog.Discovery(r.Context(), values.Get("lane"), values.Get("seed"), query)
	if err == nil && len(page.Items) > 0 && page.Items[0].Genre != "" {
		mapping := h.app.Config().Library.GenreMapping
		for i := range page.Items {
			page.Items[i].GenreLabel = mapping[page.Items[i].Genre]
		}
	}
	result(w, page, err)
}
