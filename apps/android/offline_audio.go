package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"libreshelf/format"
)

const (
	audioDownloadTimeout = 10 * time.Minute
	audioPrepareTimeout  = 2 * time.Minute
)

var errOpenRemoteAudiobook = errors.New("аудиокнига ещё не сохранена на устройстве")

type offlineAudioStatus struct {
	BookID string `json:"book_id"`
	State  string `json:"state"`
	Bytes  int64  `json:"bytes"`
	Total  int64  `json:"total"`
	Error  string `json:"error,omitempty"`
	Code   string `json:"code,omitempty"`
}

type offlineAudioJob struct {
	offlineAudioStatus
	bytes  atomic.Int64
	total  atomic.Int64
	cancel context.CancelFunc
	done   chan struct{}
}

func (l *localLibrary) audioDownloading() bool {
	l.audioDownloadMu.Lock()
	defer l.audioDownloadMu.Unlock()
	return l.audioDownload != nil && l.audioDownload.cancel != nil
}

func (l *localLibrary) waitAudioDownload() {
	l.audioDownloadMu.Lock()
	job := l.audioDownload
	l.audioDownloadMu.Unlock()
	if job != nil {
		<-job.done
	}
}

func (s *readerSession) audioDownloadHTTP(w http.ResponseWriter, r *http.Request) {
	l, id := s.local, r.PathValue("id")
	if !validBookID(id) {
		offlineError(w, http.StatusBadRequest, "invalid_book", "Некорректный идентификатор книги")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	l.audioDownloadMu.Lock()
	defer l.audioDownloadMu.Unlock()
	job := l.audioDownload
	if r.Method == http.MethodPost {
		if item, saved := l.get(id); saved && format.IsAudio(item.Record.Format) && l.localPath(item) != "" {
			offlineJSON(w, http.StatusOK, offlineAudioStatus{BookID: id, State: "ready", Bytes: item.Bytes, Total: item.Bytes})
			return
		}
		if job != nil && job.cancel != nil {
			if job.BookID != id {
				offlineError(w, http.StatusConflict, "audio_download_busy", "Сначала завершите сохранение другой аудиокниги")
				return
			}
		} else {
			if s.pair.origin == nil || !s.online.Load() || s.ctx.Err() != nil {
				offlineError(w, http.StatusServiceUnavailable, "offline", "Подключитесь к серверу, чтобы сохранить аудиокнигу")
				return
			}
			ctx, cancel := context.WithTimeout(s.ctx, audioDownloadTimeout)
			job = &offlineAudioJob{
				offlineAudioStatus: offlineAudioStatus{BookID: id, State: "downloading"},
				cancel:             cancel, done: make(chan struct{}),
			}
			l.audioDownload = job
			go s.runAudioDownload(ctx, job)
		}
	}
	if job == nil || job.BookID != id {
		if item, saved := l.get(id); saved && format.IsAudio(item.Record.Format) && l.localPath(item) != "" {
			offlineJSON(w, http.StatusOK, offlineAudioStatus{BookID: id, State: "ready", Bytes: item.Bytes, Total: item.Bytes})
			return
		}
		offlineJSON(w, http.StatusOK, nil)
		return
	}
	code := http.StatusOK
	if r.Method == http.MethodDelete && job.cancel != nil {
		job.State = "cancelling"
		job.cancel()
		code = http.StatusAccepted
	}
	if r.Method == http.MethodPost {
		code = http.StatusAccepted
	}
	status := job.offlineAudioStatus
	status.Bytes, status.Total = job.bytes.Load(), job.total.Load()
	offlineJSON(w, code, status)
}

func (s *readerSession) runAudioDownload(ctx context.Context, job *offlineAudioJob) {
	defer close(job.done)
	item, err := s.saveOfflineBook(ctx, job.BookID, nil, job)
	cause := ctx.Err()
	s.local.audioDownloadMu.Lock()
	defer s.local.audioDownloadMu.Unlock()
	job.cancel()
	job.cancel = nil
	switch {
	case err == nil:
		job.State = "ready"
		job.bytes.Store(item.Bytes)
		job.total.Store(item.Bytes)
	case errors.Is(cause, context.Canceled):
		job.State = "cancelled"
	case errors.Is(cause, context.DeadlineExceeded):
		job.State, job.Error, job.Code = "failed", "Не удалось сохранить аудиокнигу за отведённое время", "audio_download_failed"
	default:
		job.State, job.Error, job.Code = "failed", err.Error(), "audio_download_failed"
	}
}

type audioDownloadReader struct {
	ctx  context.Context
	body io.Reader
	size int64
	job  *offlineAudioJob
}

func (r audioDownloadReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.body.Read(p)
	total := r.job.bytes.Add(int64(n))
	if total > r.size || err == io.EOF && total != r.size {
		return n, errors.New("размер файла не совпал с сообщённым сервером")
	}
	return n, err
}
