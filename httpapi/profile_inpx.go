package httpapi

import (
	"errors"
	"net/http"
	"os"
)

func (h *handler) downloadProfileINPX(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	index, err := h.app.OpenProfileINPX(r.Context(), kind)
	if errors.Is(err, os.ErrPermission) {
		http.Error(w, "Требуется вход в личный профиль", http.StatusForbidden)
		return
	}
	if err != nil {
		authError(w, http.StatusNotFound, "inpx_unavailable", errors.New("Личный индекс пока недоступен"))
		return
	}
	serveINPX(w, r, kind, index)
}

func serveINPX(w http.ResponseWriter, r *http.Request, kind string, index *os.File) {
	defer index.Close()
	info, err := index.Stat()
	if err != nil {
		http.Error(w, "Индекс пока недоступен", http.StatusNotFound)
		return
	}
	name := kind + ".inpx"
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, name, info.ModTime(), index)
}
