package httpapi

import (
	"libreshelf/book"
	"net/http"
)

func (h *handler) locateAnnotation(w http.ResponseWriter, r *http.Request) {
	var position book.Position
	if err := decode(w, r, &position); err != nil {
		failure(w, err)
		return
	}
	session, err := h.readerSession(r)
	if err != nil {
		failure(w, err)
		return
	}
	revision, err := h.readerOCRRevision(r, session)
	if err != nil {
		failure(w, err)
		return
	}
	location, err := h.app.Reader.LocateAnnotationWithPDFOCR(r.Context(), session.Document, position, revision)
	result(w, location, err)
}

func (h *handler) setAnnotationPosition(w http.ResponseWriter, r *http.Request) {
	var position book.Position
	if err := decode(w, r, &position); err != nil {
		failure(w, err)
		return
	}
	err := h.app.Catalog.SetAnnotationPosition(r.Context(), r.PathValue("id"), position)
	result(w, map[string]bool{"ok": true}, err)
}
