package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"libreshelf/book"
)

type onlineReader struct {
	ID             string            `json:"id"`
	BookID         string            `json:"book_id"`
	ContentID      string            `json:"content_id"`
	Capabilities   book.Capabilities `json:"capabilities"`
	TOC            []book.TOCEntry   `json:"toc"`
	localBookID    string
	localContentID string
	lastUsed       time.Time
}

func (l *localLibrary) rememberRemoteReader(localID, bookID, contentID string) {
	l.remoteMu.Lock()
	defer l.remoteMu.Unlock()
	if len(l.readers) >= 128 {
		var oldestID string
		var oldest time.Time
		for id, candidate := range l.readers {
			if oldestID == "" || candidate.lastUsed.Before(oldest) {
				oldestID, oldest = id, candidate.lastUsed
			}
		}
		delete(l.readers, oldestID)
	}
	l.readers[localID] = onlineReader{localBookID: bookID, localContentID: contentID, lastUsed: time.Now()}
}

func (s *readerSession) remoteReader(ctx context.Context, localID string) onlineReader {
	if !s.online.Load() {
		return onlineReader{}
	}
	l := s.local
	l.remoteMu.Lock()
	defer l.remoteMu.Unlock()
	state, ok := l.readers[localID]
	if !ok {
		return onlineReader{}
	}
	state.lastUsed = time.Now()
	l.readers[localID] = state
	if state.ID != "" {
		return state
	}
	item, exists := l.get(state.localBookID)
	if !exists || !validBookID(item.remoteID()) || state.localContentID == "" {
		return onlineReader{}
	}
	bookID := item.remoteID()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resp, err := s.upstream(ctx, http.MethodPost, "/api/v1/books/"+bookID+"/open", "", strings.NewReader("{}"))
	if err != nil {
		return onlineReader{}
	}
	defer resp.Body.Close()
	var result onlineReader
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result) != nil || !readerID(result.ID) {
		return onlineReader{}
	}
	expected := item.serverAnchor(book.Position{ContentID: state.localContentID}).ContentID
	if result.BookID != bookID || (result.ContentID != state.localContentID && result.ContentID != expected) {
		s.deleteRemoteReader(ctx, result.ID)
		return onlineReader{}
	}
	result.localBookID, result.localContentID, result.lastUsed = state.localBookID, state.localContentID, time.Now()
	l.readers[localID] = result
	return result
}

func readerID(id string) bool {
	if len(id) < 8 || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func (s *readerSession) closeRemoteReader(ctx context.Context, localID string) {
	l := s.local
	l.remoteMu.Lock()
	entry := l.readers[localID]
	delete(l.readers, localID)
	l.remoteMu.Unlock()
	s.deleteRemoteReader(ctx, entry.ID)
}

func (s *readerSession) deleteRemoteReader(ctx context.Context, remoteID string) {
	if remoteID == "" || !s.online.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	response, err := s.upstream(ctx, http.MethodDelete, "/api/v1/reader/"+remoteID, "", nil)
	if err == nil {
		response.Body.Close()
	}
}

func (l *localLibrary) forgetRemoteReader(localID, remoteID string) {
	l.remoteMu.Lock()
	defer l.remoteMu.Unlock()
	if current, ok := l.readers[localID]; ok && current.ID == remoteID {
		current.ID = ""
		l.readers[localID] = current
	}
}

func (s *readerSession) readRemotePDF(w http.ResponseWriter, r *http.Request, localID string) bool {
	remote := s.remoteReader(r.Context(), localID)
	if remote.ID == "" || !remote.Capabilities.Text {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	prefix := "/api/v1/reader/" + localID
	upstreamPath := "/api/v1/reader/" + remote.ID + strings.TrimPrefix(r.URL.Path, prefix)
	response, err := s.upstream(ctx, r.Method, upstreamPath, r.URL.RawQuery, nil)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusNotFound {
			s.local.forgetRemoteReader(localID, remote.ID)
		}
		return false
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = io.Copy(w, response.Body)
	return true
}
