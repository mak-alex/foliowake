package httpapi

import "net/http"

func (h *handler) bookCopies(w http.ResponseWriter, r *http.Request) {
	h.app.MarkArchiveActivity()
	value, err := h.app.BookCopies(r.Context(), r.PathValue("id"))
	result(w, value, err)
}
