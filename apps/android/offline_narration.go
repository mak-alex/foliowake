package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

var errNarrationServerUnreachable = errors.New("сервер озвучки не ответил")

func (s *readerSession) forwardNarration(w http.ResponseWriter, r *http.Request) {
	if !s.online.Load() {
		offlineError(w, 503, "offline", "Для озвучки подключитесь к домашнему серверу")
		return
	}
	id := r.PathValue("session")
	if !readerID(id) {
		offlineError(w, 404, "not_found", "Сессия чтения завершена")
		return
	}
	const requestLimit = 8 << 10
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, requestLimit))
	if err != nil {
		offlineError(w, 400, "invalid_request", "Некорректные параметры озвучки")
		return
	}
	opened, err := s.local.reader.Get(id)
	local := err == nil
	if local && (!opened.Document.Capabilities.Text || opened.Document.Capabilities.FixedLayout) {
		offlineError(w, 422, "narration_format", "Озвучка доступна для текстовых книг")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 32*time.Second)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	accept := r.Header.Get("Accept")
	if s.compatibilityAudio {
		accept = "audio/wav"
	}
	response, status, err := s.requestNarration(ctx, id, local, body, accept)
	if err != nil {
		offlineError(w, status, "narration_unavailable", err.Error())
		return
	}
	defer response.Body.Close()
	writeNarrationResponse(w, response)
}

func (s *readerSession) requestNarration(ctx context.Context, id string, local bool, body []byte, accept string) (*http.Response, int, error) {
	for attempt := 0; attempt < 2; attempt++ {
		remoteID := id
		if local {
			remote := s.remoteReader(ctx, id, false)
			if remote.ID == "" || !remote.Capabilities.Text || remote.Capabilities.FixedLayout {
				return nil, 409, errors.New("для озвучки нужна та же редакция книги на домашнем сервере")
			}
			remoteID = remote.ID
		}
		request, err := s.newRequest(ctx, http.MethodPost, "/api/v1/reader/"+remoteID+"/narration", "", bytes.NewReader(body))
		if err != nil {
			return nil, 502, errors.New("сервер озвучки недоступен")
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-LibreShelf-Client", "android")
		request.Header.Set("Accept", accept)
		response, err := s.client.Do(request)
		if err != nil {
			return nil, 502, errNarrationServerUnreachable
		}
		if local && response.StatusCode == http.StatusNotFound && attempt == 0 {
			response.Body.Close()
			s.local.forgetRemoteReader(id, remoteID)
			continue
		}
		return response, response.StatusCode, nil
	}
	return nil, 502, errors.New("сервер озвучки не ответил")
}

func writeNarrationResponse(w http.ResponseWriter, response *http.Response) {
	status := response.StatusCode
	if status == http.StatusUnauthorized {
		offlineError(w, 403, "session_expired", "Сеанс доступа истёк. Войдите снова в настройках сервера")
		return
	}
	if status == http.StatusOK {
		const audioLimit = 16 << 20
		mime := response.Header.Get("Content-Type")
		if mime != "audio/wav" && mime != "audio/x-wav" && mime != "audio/ogg" {
			offlineError(w, 502, "invalid_audio", "Сервер вернул ответ в неизвестном формате")
			return
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, audioLimit+1))
		if err != nil || len(data) > audioLimit {
			offlineError(w, 502, "invalid_audio", "Не удалось получить фрагмент озвучки")
			return
		}
		w.Header().Set("Content-Type", mime)
		_, _ = w.Write(data)
		return
	}
	if status >= 400 {
		contentType := response.Header.Get("Content-Type")
		if strings.HasPrefix(contentType, "application/json") || strings.HasPrefix(contentType, "text/plain") {
			w.Header().Set("Content-Type", contentType)
			w.WriteHeader(status)
			_, _ = io.Copy(w, io.LimitReader(response.Body, 8<<10))
			return
		}
	}
	offlineError(w, 502, "invalid_audio", "Сервер вернул неожиданный ответ")
}
