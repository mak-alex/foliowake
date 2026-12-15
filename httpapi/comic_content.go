package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"time"

	"libreshelf/catalog"
	"libreshelf/web"
)

func (h *handler) verifiedComic(w http.ResponseWriter, r *http.Request, record catalog.Record) {
	if !requestCredentials(r).secure || r.Method != http.MethodGet {
		http.Error(w, "Сверка выпуска требует защищённого подключения", http.StatusForbidden)
		return
	}
	proof := r.Header.Get(web.ComicContentProofHeader)
	var digest [sha256.Size]byte
	if len(proof) != hex.EncodedLen(len(digest)) {
		http.Error(w, "Некорректный SHA-256 выпуска", http.StatusBadRequest)
		return
	}
	if _, err := hex.Decode(digest[:], []byte(proof)); err != nil {
		http.Error(w, "Некорректный SHA-256 выпуска", http.StatusBadRequest)
		return
	}
	if !h.comicProofMu.TryLock() {
		http.Error(w, "Уже выполняется сверка выпуска", http.StatusServiceUnavailable)
		return
	}
	defer h.comicProofMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if !h.app.MatchesDownloadedComic(ctx, record, digest) {
		if ctx.Err() != nil {
			http.Error(w, "Сверка выпуска заняла слишком много времени", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, "Исходный файл не совпал со скачанным", http.StatusConflict)
		return
	}
	current, err := h.app.Catalog.Get(ctx, record.ID)
	if err != nil || current.Location != record.Location || current.Format != record.Format ||
		current.Size != record.Size || current.UpdatedAt != record.UpdatedAt {
		http.Error(w, "Запись выпуска изменилась во время сверки", http.StatusConflict)
		return
	}
	w.Header().Set(web.ComicContentProofHeader, proof)
	respond(w, current)
}
