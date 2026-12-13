package httpapi

import "net/http"

func (h *handler) pdfOCR(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	switch r.Method {
	case http.MethodGet:
		value, err := h.app.PDFOCR(r.Context(), id, r.URL.Query().Get("content_id"))
		result(w, value, err)
	case http.MethodPost:
		var input struct {
			ContentID string `json:"content_id"`
			Language  string `json:"language"`
		}
		if err := decode(w, r, &input); err != nil {
			failure(w, err)
			return
		}
		value, err := h.app.StartPDFOCR(r.Context(), id, input.ContentID, input.Language)
		result(w, value, err)
	case http.MethodDelete:
		value, err := h.app.CancelPDFOCR(r.Context(), id, r.URL.Query().Get("content_id"))
		result(w, value, err)
	}
}
