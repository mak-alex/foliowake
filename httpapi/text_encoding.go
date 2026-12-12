package httpapi

import (
	"errors"
	"net/http"
)

func (h *handler) previewTextEncoding(w http.ResponseWriter, r *http.Request) {
	choice, err := readTextEncoding(w, r)
	if err != nil {
		failure(w, err)
		return
	}
	value, err := h.app.PreviewTextEncoding(r.Context(), r.PathValue("id"), choice)
	result(w, value, err)
}

func (h *handler) setTextEncoding(w http.ResponseWriter, r *http.Request) {
	choice, err := readTextEncoding(w, r)
	if err != nil {
		failure(w, err)
		return
	}
	value, err := h.app.SetTextEncoding(r.Context(), r.PathValue("id"), choice)
	result(w, value, err)
}

func readTextEncoding(w http.ResponseWriter, r *http.Request) (string, error) {
	var input struct {
		Encoding *string `json:"encoding"`
	}
	if err := decode(w, r, &input); err != nil {
		return "", err
	}
	if input.Encoding == nil {
		return "", errors.New("укажите поле encoding")
	}
	return *input.Encoding, nil
}
