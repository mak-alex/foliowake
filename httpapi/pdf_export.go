package httpapi

import (
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
)

func (h *handler) exportPDFAnnotations(w http.ResponseWriter, r *http.Request) {
	var input struct {
		IDs []string `json:"ids"`
	}
	if err := decode(w, r, &input); err != nil {
		failure(w, err)
		return
	}
	output, title, err := h.app.ExportPDFAnnotations(r.Context(), r.PathValue("session"), input.IDs)
	if err != nil {
		failure(w, err)
		return
	}
	defer output.Close()
	file, err := os.Open(output.Path)
	if err != nil {
		failure(w, err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		failure(w, err)
		return
	}
	if err := r.Context().Err(); err != nil {
		failure(w, err)
		return
	}
	title = strings.NewReplacer("/", "-", "\\", "-").Replace(title)
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": title + " - Foliowake.pdf"}))
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, file)
}
