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

func (s *readerSession) pendingImports() []string {
	l := s.local
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, 4)
	for id, b := range l.deviceBooks {
		if b.ImportName == "" || b.RemoteID != "" || b.ImportTarget != "" && b.ImportTarget != l.profileKey {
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

func (s *readerSession) syncDeviceImport(id string) {
	l := s.local
	b, ok := l.get(id)
	if !ok || b.ImportTarget != l.profileKey || b.RemoteID != "" {
		return
	}
	file, err := os.Open(l.localPath(b))
	if err != nil {
		return
	}
	defer file.Close()
	var envelope bytes.Buffer
	form := multipart.NewWriter(&envelope)
	if _, err := form.CreateFormFile("files", b.ImportName); err != nil {
		return
	}
	start := envelope.Len()
	if err := form.Close(); err != nil {
		return
	}
	parts := envelope.Bytes()
	body := io.MultiReader(bytes.NewReader(parts[:start]), file, bytes.NewReader(parts[start:]))
	ctx, cancel := context.WithTimeout(s.ctx, 75*time.Second)
	defer cancel()
	request, err := s.newRequest(ctx, http.MethodPost, "/api/v1/imports/books", "", body)
	if err != nil {
		return
	}
	request.ContentLength = b.Bytes + int64(len(parts))
	request.Header.Set("Content-Type", form.FormDataContentType())
	request.Header.Set("X-LibreShelf-Client", "android")
	response, err := s.client.Do(request)
	if err != nil {
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return
	}
	var result struct {
		Items []localRecord `json:"items"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&result) != nil || len(result.Items) != 1 {
		return
	}
	remote := result.Items[0]
	if !validBookID(remote.ID) || remote.Format != b.Record.Format {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	current := l.books[id]
	if current.ImportTarget != b.ImportTarget || current.RemoteID != "" {
		return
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
	_ = l.setLocked(id, current)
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
