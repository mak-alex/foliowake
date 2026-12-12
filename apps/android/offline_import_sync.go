package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"time"
)

type importFailure struct {
	reason string
	retry  time.Time
}

type deviceImportProgress struct {
	BookID string `json:"book_id"`
	Title  string `json:"title"`
	Bytes  int64  `json:"bytes"`
	Total  int64  `json:"total"`
}

type trackedImportReader struct {
	source   io.Reader
	library  *localLibrary
	progress *deviceImportProgress
}

func (r trackedImportReader) Read(buffer []byte) (int, error) {
	n, err := r.source.Read(buffer)
	if n > 0 {
		r.library.mu.Lock()
		if r.library.importActive == r.progress {
			r.progress.Bytes += int64(n)
		}
		r.library.mu.Unlock()
	}
	return n, err
}

func (s *readerSession) pendingImports() []string {
	l := s.local
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, 4)
	now := time.Now()
	for id, b := range l.deviceBooks {
		if b.ImportName == "" || b.RemoteID != "" || b.ImportTarget != "" && b.ImportTarget != l.profileKey ||
			now.Before(l.importFailed[id].retry) {
			continue
		}
		if b.ImportTarget == "" {
			// Выбор сервера сохраняется до отправки первого байта оригинала.
			b.ImportTarget = l.profileKey
			if l.setLocked(id, b) != nil {
				continue
			}
		}
		ids = append(ids, id)
		if len(ids) == cap(ids) {
			break
		}
	}
	return ids
}

func (s *readerSession) syncDeviceImport(id string) (reason string) {
	l := s.local
	b, ok := l.get(id)
	if !ok || b.ImportTarget != l.profileKey || b.RemoteID != "" {
		return ""
	}
	progress := &deviceImportProgress{BookID: id, Title: b.Record.Metadata.Title, Total: b.Bytes}
	l.mu.Lock()
	l.importActive = progress
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.importActive = nil
		if reason == "" {
			delete(l.importFailed, id)
			return
		}
		if l.importFailed == nil {
			l.importFailed = make(map[string]importFailure)
		}
		delay := 8 * time.Second
		if reason != "retry" {
			delay = time.Minute
		}
		l.importFailed[id] = importFailure{reason: reason, retry: time.Now().Add(delay)}
	}()
	file, err := os.Open(l.localPath(b))
	if err != nil {
		return "file"
	}
	defer file.Close()
	var envelope bytes.Buffer
	form := multipart.NewWriter(&envelope)
	if _, err := form.CreateFormFile("files", b.ImportName); err != nil {
		return "file"
	}
	start := envelope.Len()
	if err := form.Close(); err != nil {
		return "file"
	}
	parts := envelope.Bytes()
	body := io.MultiReader(bytes.NewReader(parts[:start]), trackedImportReader{source: file, library: l, progress: progress}, bytes.NewReader(parts[start:]))
	ctx, cancel := context.WithTimeout(s.ctx, 75*time.Second)
	defer cancel()
	request, err := s.newRequest(ctx, http.MethodPost, "/api/v1/imports/books", "", body)
	if err != nil {
		return "retry"
	}
	request.ContentLength = b.Bytes + int64(len(parts))
	request.Header.Set("Content-Type", form.FormDataContentType())
	request.Header.Set("X-LibreShelf-Client", "android")
	response, err := s.client.Do(request)
	if err != nil {
		return "retry"
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return "access"
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusUnsupportedMediaType, http.StatusRequestEntityTooLarge, http.StatusBadRequest, http.StatusUnprocessableEntity:
		return "rejected"
	default:
		return "retry"
	}
	var result struct {
		Items    []localRecord `json:"items"`
		Problems []string      `json:"problems"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&result) != nil {
		return "retry"
	}
	if len(result.Items) != 1 {
		if len(result.Problems) > 0 {
			return "rejected"
		}
		return "retry"
	}
	remote := result.Items[0]
	if !validBookID(remote.ID) || remote.Format != b.Record.Format {
		return "rejected"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	current := l.books[id]
	if current.ImportTarget != b.ImportTarget || current.RemoteID != "" {
		return ""
	}
	current.RemoteID = remote.ID
	local := current.Record.State
	if current.Pending && (readingChangedOnBoth(current.Remote.Position, local.Position, remote.State.Position) ||
		readingChangedOnBoth(current.Remote.Status, local.Status, remote.State.Status) ||
		readingChangedOnBoth(current.Remote.Rating, local.Rating, remote.State.Rating)) {
		current.Conflict = true
	}
	current.Record.State = mergeReadingState(current.Record.State, current.Remote, remote.State)
	current.Remote = remote.State
	if l.setLocked(id, current) != nil {
		return "retry"
	}
	l.importsSent++
	return ""
}

func mergeReadingState(local, base, server recordState) recordState {
	if local.Position == base.Position {
		local.Position = server.Position
	}
	if local.Status == base.Status {
		local.Status = server.Status
	}
	if local.Favorite == base.Favorite {
		local.Favorite = server.Favorite
	}
	if local.Rating == base.Rating {
		local.Rating = server.Rating
	}
	local.UpdatedAt = max(local.UpdatedAt, server.UpdatedAt)
	return local
}

func sameReadingState(a, b recordState) bool {
	a.UpdatedAt, b.UpdatedAt = 0, 0
	return a == b
}

func readingChangedOnBoth[T comparable](base, local, server T) bool {
	return local != base && server != base && server != local
}
