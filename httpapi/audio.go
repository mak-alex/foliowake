package httpapi

import (
	"io"
	"net/http"
	"strconv"
	"time"
)

func (h *handler) audioTrack(w http.ResponseWriter, r *http.Request) {
	if _, err := h.readerSession(r); err != nil {
		failure(w, err)
		return
	}
	index, err := strconv.Atoi(r.PathValue("track"))
	if err != nil || index < 0 {
		http.NotFound(w, r)
		return
	}
	err = h.app.Reader.WithAudioTrack(r.Context(), r.PathValue("session"), index, func(mime string, track *io.SectionReader) {
		w.Header().Set("Content-Type", mime)
		w.Header().Set("Cache-Control", "private, no-store")
		http.ServeContent(w, r, "", time.Time{}, track)
	})
	if err != nil {
		failure(w, err)
	}
}
