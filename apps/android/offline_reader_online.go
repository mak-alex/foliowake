package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"libreshelf/book"
	"libreshelf/reader"
)

type onlineReader struct {
	ID             string            `json:"id"`
	BookID         string            `json:"book_id"`
	ContentID      string            `json:"content_id"`
	Capabilities   book.Capabilities `json:"capabilities"`
	TOC            []book.TOCEntry   `json:"toc"`
	localBookID    string
	localContentID string
	ocrOnly        bool
	lastUsed       time.Time
}

func (l *localLibrary) rememberRemoteReader(localID, bookID, contentID string, ocrOnly bool) {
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
	l.readers[localID] = onlineReader{localBookID: bookID, localContentID: contentID, ocrOnly: ocrOnly, lastUsed: time.Now()}
}

func (s *readerSession) remoteReader(ctx context.Context, localID string, ocr bool) onlineReader {
	if !s.online.Load() {
		return onlineReader{}
	}
	l := s.local
	l.remoteMu.Lock()
	defer l.remoteMu.Unlock()
	state, ok := l.readers[localID]
	if !ok || state.ocrOnly && !ocr {
		return onlineReader{}
	}
	state.lastUsed = time.Now()
	l.readers[localID] = state
	if state.ID != "" {
		if ocr {
			item, exists := l.get(state.localBookID)
			if !exists || state.BookID != item.remoteID() || state.ContentID != state.localContentID ||
				item.Record.DeviceBook && item.ImportTarget != l.profileKey {
				return onlineReader{}
			}
		}
		return state
	}
	item, exists := l.get(state.localBookID)
	if !exists || !validBookID(item.remoteID()) || state.localContentID == "" ||
		ocr && item.Record.DeviceBook && item.ImportTarget != l.profileKey {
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
	if result.BookID != bookID || result.ContentID != state.localContentID && (ocr || result.ContentID != expected) {
		s.deleteRemoteReader(ctx, result.ID)
		return onlineReader{}
	}
	result.localBookID, result.localContentID, result.lastUsed = state.localBookID, state.localContentID, time.Now()
	result.ocrOnly = state.ocrOnly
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

func (s *readerSession) readRemotePDF(w http.ResponseWriter, r *http.Request, localID string, ocr bool, anchor *book.Position) bool {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	remote := s.remoteReader(ctx, localID, ocr)
	if remote.ID == "" || !ocr && !remote.Capabilities.Text {
		return false
	}
	query := r.URL.RawQuery
	if ocr {
		var status struct {
			Ready bool `json:"ready"`
		}
		version := url.Values{"content_id": {remote.ContentID}}.Encode()
		if err := s.fetchJSON(ctx, "/api/v1/books/"+remote.BookID+"/ocr", version, &status); err != nil || !status.Ready {
			return false
		}
	} else if values := r.URL.Query(); values.Has("ocr") {
		values.Del("ocr")
		query = values.Encode()
	}
	var body io.Reader
	if anchor != nil {
		data, err := json.Marshal(anchor)
		if err != nil || len(data) > maxRequestBody {
			return false
		}
		body = bytes.NewReader(data)
	}
	ctx, done := context.WithTimeout(ctx, 5*time.Second)
	defer done()
	prefix := "/api/v1/reader/" + localID
	upstreamPath := "/api/v1/reader/" + remote.ID + strings.TrimPrefix(r.URL.Path, prefix)
	response, err := s.upstream(ctx, r.Method, upstreamPath, query, body)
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
	if anchor != nil {
		data, err := io.ReadAll(io.LimitReader(response.Body, maxRequestBody+1))
		var location reader.AnnotationLocation
		if err != nil || len(data) > maxRequestBody || json.Unmarshal(data, &location) != nil ||
			location.Position.ContentID != remote.ContentID {
			return false
		}
		switch location.Status {
		case "exact", "reattached", "unresolved":
			offlineJSON(w, http.StatusOK, location)
			return true
		default:
			return false
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = io.Copy(w, response.Body)
	return true
}
