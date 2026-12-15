package httpapi

import (
	"errors"
	"net/http"

	"libreshelf/catalog"
	"libreshelf/web"
)

func (h *handler) listStudyNotes(w http.ResponseWriter, r *http.Request) {
	items, err := h.app.Catalog.StudyNotes(r.Context(), r.PathValue("id"), r.URL.Query().Get("q"))
	result(w, map[string][]catalog.StudyNote{"items": items}, err)
}

func (h *handler) readStudyNote(w http.ResponseWriter, r *http.Request) {
	note, err := h.app.Catalog.StudyNote(r.Context(), r.PathValue("id"), r.PathValue("note_id"))
	result(w, note, err)
}

func (h *handler) saveStudyNote(w http.ResponseWriter, r *http.Request) {
	var input catalog.StudyNoteMutation
	if err := decode(w, r, &input); err != nil {
		failure(w, err)
		return
	}
	id := r.PathValue("note_id")
	if id != "" {
		if input.NoteID != "" && input.NoteID != id {
			failure(w, errors.New("идентификаторы конспекта не совпадают"))
			return
		}
		input.NoteID = id
	}
	note, err := h.app.Catalog.ApplyStudyNote(r.Context(), r.PathValue("id"), id == "", input)
	result(w, note, err)
}

func (h *handler) exportStudyNote(w http.ResponseWriter, r *http.Request) {
	note, err := h.app.Catalog.StudyNote(r.Context(), r.PathValue("id"), r.PathValue("note_id"))
	if err != nil {
		failure(w, err)
		return
	}
	web.WriteStudyNoteMarkdown(w, r, note)
}
