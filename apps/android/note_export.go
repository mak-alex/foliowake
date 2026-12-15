package main

import (
	"errors"
	"mime"
	"net/http"
	"net/url"
	"os"
)

const maxNotesExportBytes = 256 << 20

func (s *readerSession) saveNotesExport(w http.ResponseWriter, r *http.Request, saveCopy func(string, string) (string, error)) {
	endpoint, pattern := "/api/v1/annotations/export", "GET /api/v1/annotations/export"
	studyShelf, studyID := "", ""
	var name, expectedType string
	switch r.URL.Query().Get("format") {
	case "study-markdown":
		studyShelf, studyID = r.URL.Query().Get("collection_id"), r.URL.Query().Get("note_id")
		if !validBookID(studyShelf) || !validBookID(studyID) {
			offlineError(w, http.StatusBadRequest, "invalid_study_note", "Некорректный конспект")
			return
		}
		endpoint, pattern = studyPath(studyShelf, studyID)+"/markdown", "GET /api/v1/collections/{id}/study-notes/{note_id}/markdown"
		name, expectedType = "foliowake-study-note.md", "text/markdown"
	case "markdown":
		name, expectedType = "foliowake-notes.md", "text/markdown"
	case "json":
		name, expectedType = "foliowake-notes.json", "application/json"
	case "tsv":
		name, expectedType = "foliowake-cards.tsv", "text/tab-separated-values"
	default:
		offlineError(w, http.StatusBadRequest, "invalid_notes_export_format", "Неизвестный формат экспорта заметок")
		return
	}
	if !s.notesExport.CompareAndSwap(false, true) {
		offlineError(w, http.StatusConflict, "notes_export_in_progress", "Завершите сохранение предыдущего файла")
		return
	}
	defer s.notesExport.Store(false)
	if s.local == nil {
		offlineError(w, http.StatusServiceUnavailable, "notes_export_unavailable", "Откройте библиотеку перед экспортом")
		return
	}
	file, err := os.CreateTemp(s.local.dir, ".prepare-notes-export-*")
	if err != nil {
		offlineError(w, http.StatusInternalServerError, "notes_export_failed", "Не удалось подготовить файл заметок")
		return
	}
	defer os.Remove(file.Name())
	request := &http.Request{
		Method:  http.MethodGet,
		URL:     &url.URL{Path: endpoint, RawQuery: r.URL.RawQuery},
		Pattern: pattern,
	}
	if studyID != "" {
		request.SetPathValue("id", studyShelf)
		request.SetPathValue("note_id", studyID)
	}
	output := &noteExportFile{file: file, header: make(http.Header), remaining: maxNotesExportBytes, status: http.StatusOK}
	streamErr := s.forwardResponse(output, request.WithContext(r.Context()))
	closeErr := file.Close()
	mediaType, _, typeErr := mime.ParseMediaType(output.Header().Get("Content-Type"))
	if output.status != http.StatusOK || mediaType != expectedType ||
		errors.Join(streamErr, closeErr, typeErr, output.err, r.Context().Err(), s.ctx.Err()) != nil {
		offlineError(w, http.StatusBadGateway, "notes_export_failed", "Не удалось подготовить файл заметок")
		return
	}
	if _, err := saveCopy(file.Name(), name); err != nil {
		offlineError(w, http.StatusInternalServerError, "notes_export_failed", "Не удалось сохранить файл заметок")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type noteExportFile struct {
	file      *os.File
	header    http.Header
	remaining int
	status    int
	err       error
}

func (output *noteExportFile) Header() http.Header { return output.header }

func (output *noteExportFile) WriteHeader(status int) { output.status = status }

func (output *noteExportFile) Write(data []byte) (int, error) {
	if output.err != nil {
		return 0, output.err
	}
	if output.status != http.StatusOK {
		return len(data), nil
	}
	if len(data) > output.remaining {
		output.err = errors.New("превышен размер файла заметок")
		return 0, output.err
	}
	n, err := output.file.Write(data)
	output.remaining -= n
	output.err = err
	return n, err
}
