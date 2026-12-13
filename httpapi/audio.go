package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	audioTrackRoute   = "GET /api/v1/reader/{session}/audio/{track}"
	readerAudioPrefix = "/api/v1/reader/"
	ownerAudioCookie  = "foliowake-reader-audio"
	ownerAudioExpiry  = 24 * time.Hour
)

func (h *handler) ownerAudioCookieValue(token, session, expiry string) string {
	mac := hmac.New(sha256.New, []byte(h.audioCookieKey))
	_, _ = io.WriteString(mac, token+"\x00"+session+"\x00"+expiry)
	return expiry + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (h *handler) setOwnerAudioCookie(w http.ResponseWriter, r *http.Request, session string) {
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if r.TLS == nil || !requestCredentials(r).owner || !bearer || len(token) < 24 {
		return
	}
	expiry := time.Now().Add(ownerAudioExpiry)
	// Нативный медиазапрос браузера отправляет cookie, но не заголовок JavaScript.
	http.SetCookie(w, &http.Cookie{
		Name: ownerAudioCookie, Value: h.ownerAudioCookieValue(token, session, strconv.FormatInt(expiry.Unix(), 10)),
		Path: readerAudioPrefix + session + "/audio/", Expires: expiry, MaxAge: int(ownerAudioExpiry.Seconds()),
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	})
}

func (h *handler) ownerAudioAllowed(r *http.Request, token string) bool {
	if r.TLS == nil || r.Method != http.MethodGet || len(token) < 24 {
		return false
	}
	session, suffix, found := strings.Cut(strings.TrimPrefix(r.URL.Path, readerAudioPrefix), "/")
	if !found || !strings.HasPrefix(suffix, "audio/") {
		return false
	}
	cookie, err := r.Cookie(ownerAudioCookie)
	if err != nil {
		return false
	}
	expiry, _, found := strings.Cut(cookie.Value, ".")
	seconds, err := strconv.ParseInt(expiry, 10, 64)
	return found && err == nil && seconds > time.Now().Unix() &&
		hmac.Equal([]byte(cookie.Value), []byte(h.ownerAudioCookieValue(token, session, expiry)))
}

func (h *handler) audioTrack(w http.ResponseWriter, r *http.Request) {
	if _, err := h.readerSession(r); err != nil {
		failure(w, err)
		return
	}
	index, err := strconv.Atoi(r.PathValue("track"))
	if err != nil || index < 0 {
		http.NotFound(w, r)
		return
	}
	err = h.app.Reader.WithAudioTrack(r.Context(), r.PathValue("session"), index, func(mime string, track *io.SectionReader) {
		w.Header().Set("Content-Type", mime)
		w.Header().Set("Cache-Control", "private, no-store")
		http.ServeContent(w, r, "", time.Time{}, track)
	})
	if err != nil {
		failure(w, err)
	}
}
