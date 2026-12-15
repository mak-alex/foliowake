package httpapi

import (
	"errors"
	"io"
	"net/http"

	"libreshelf/book"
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
	citations := make([]web.AnnotationMarkdown, 0, len(note.Citations))
	for _, c := range note.Citations {
		citations = append(citations, web.AnnotationMarkdown{
			BookTitle: c.Title, Author: c.Author, Format: c.Format, Link: web.ExportAnnotationLink(r, c.AnnotationID),
			Position: book.Position{Chapter: c.Chapter, Page: c.Page, Quote: c.Quote},
		})
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="foliowake-study-note.md"`)
	_, _ = io.WriteString(w, web.StudyNoteMarkdown(note.Title, note.Body, citations))
}
