package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
)

func (s *readerSession) bookOCRRequest(w http.ResponseWriter, r *http.Request) *http.Request {
	if !s.online.Load() {
		offlineError(w, http.StatusServiceUnavailable, "server_unavailable", "Распознавание PDF выполняется на подключённом сервере")
		return nil
	}
	id := r.PathValue("id")
	item, saved := s.local.get(id)
	if !saved {
		return r
	}
	remoteID := item.remoteID()
	if item.Record.Format != "pdf" || !validBookID(remoteID) || item.Record.DeviceBook && item.ImportTarget != s.local.profileKey {
		offlineError(w, http.StatusNotFound, "ocr_unavailable", "На сервере нет соответствующего PDF")
		return nil
	}
	contentID := r.URL.Query().Get("content_id")
	if r.Method == http.MethodPost {
		var input struct {
			ContentID string `json:"content_id"`
		}
		body := r.Body
		if body == nil {
			body = http.NoBody
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, body, maxRequestBody))
		if err != nil || json.Unmarshal(data, &input) != nil {
			offlineError(w, http.StatusBadRequest, "invalid_request", "Некорректный запрос распознавания PDF")
			return nil
		}
		contentID = input.ContentID
		r.Body = io.NopCloser(bytes.NewReader(data))
		r.ContentLength = int64(len(data))
	}
	localReader := s.local.openPDFReader(id, contentID)
	if localReader == "" || !validRawContentID(contentID) {
		offlineError(w, http.StatusConflict, "ocr_book_changed", "Откройте PDF повторно для проверки его версии")
		return nil
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	if remote := s.remoteReader(ctx, localReader, true); remote.ID == "" || remote.BookID != remoteID {
		offlineError(w, http.StatusConflict, "ocr_book_changed", "Для распознавания нужен тот же PDF на сервере")
		return nil
	}
	if remoteID != id {
		r = r.Clone(r.Context())
		r.URL.Path = "/api/v1/books/" + remoteID + "/ocr"
		r.SetPathValue("id", remoteID)
	}
	return r
}

func (l *localLibrary) openPDFReader(bookID, contentID string) string {
	l.remoteMu.Lock()
	defer l.remoteMu.Unlock()
	for id, entry := range l.readers {
		if entry.localBookID == bookID && entry.localContentID == contentID {
			opened, err := l.reader.Get(id)
			if err == nil && opened.Document.Format == "pdf" && opened.Document.ContentID == contentID {
				return id
			}
		}
	}
	return ""
}
