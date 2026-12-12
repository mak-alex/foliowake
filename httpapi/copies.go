package httpapi

import (
	"errors"
	"net/http"
)

func (h *handler) bookCopies(w http.ResponseWriter, r *http.Request) {
	h.app.MarkArchiveActivity()
	value, err := h.app.BookCopies(r.Context(), r.PathValue("id"))
	result(w, value, err)
}

func (h *handler) setCopyVisibility(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Hidden *bool `json:"hidden"`
	}
	if err := decode(w, r, &input); err != nil {
		failure(w, err)
		return
	}
	if input.Hidden == nil {
		failure(w, errors.New("укажите видимость записи"))
		return
	}
	if err := h.app.Catalog.SetCopyHidden(r.Context(), r.PathValue("id"), *input.Hidden); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
