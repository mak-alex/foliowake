package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"libreshelf-android/internal/platformandroid"
	"libreshelf/book"
	"libreshelf/web"
)

const (
	maxRequestBody  = 2 << 20
	audioTrackRoute = "GET /api/v1/reader/{session}/audio/{track}"
)

func lanClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			MaxIdleConnsPerHost:   6,
			MaxConnsPerHost:       12,
			IdleConnTimeout:       30 * time.Second,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
		},
		Timeout:       90 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type readerSession struct {
	pair               pairing
	host               string
	client             *http.Client
	audioClient        *http.Client
	githubUpdates      *http.Client
	ctx                context.Context
	close              context.CancelFunc
	mux                *http.ServeMux
	local              *localLibrary
	opdsHome           *http.Client
	opdsDownload       chan struct{}
	online             atomic.Bool
	serverFound        atomic.Bool
	discoveredAPK      atomic.Pointer[url.URL]
	apkProgress        atomic.Pointer[androidUpdateProgress]
	notesExport        atomic.Bool
	offlineWrites      atomic.Bool
	pdfInk             atomic.Bool
	reviewCardsRemote  atomic.Bool
	offlineAuthFailed  atomic.Bool
	comicAliasCursor   string
	nextAliasRefresh   time.Time
	verifyComicDetails bool
	comicProofRetry    comicProofRetry
	comicProofRejected map[string]comicProofRejection
	syncReady          <-chan struct{}
	compatibilityAudio bool
	narrationMu        sync.Mutex
	playback           *nativePlayback
	preparation        *nativePreparation
	nearbyTransfer     atomic.Bool
	nearbyJobs         nearbyJobState
	studyNotesRemote   atomic.Bool
}

func newReaderSession(parent context.Context, pair pairing, client *http.Client) *readerSession {
	ctx, cancel := context.WithCancel(parent)
	// Свой источник хранилища не смешивает черновики разных серверов.
	sClient := pairingClient(client, pair)
	var audioClient *http.Client
	var audioTransport *http.Transport
	if sClient != nil {
		longClient := *sClient
		longClient.Timeout = audioDownloadTimeout
		if transport, ok := sClient.Transport.(*http.Transport); ok {
			audioTransport = transport.Clone()
			// Сервер готовит исходник целиком до отправки заголовков.
			audioTransport.ResponseHeaderTimeout = audioPrepareTimeout
			longClient.Transport = audioTransport
		}
		audioClient = &longClient
	}
	s := &readerSession{pair: pair, host: "reader-" + strings.ToLower(rand.Text()), client: sClient, audioClient: audioClient, githubUpdates: githubUpdateClient, ctx: ctx, close: func() {
		cancel()
		if audioTransport != nil {
			audioTransport.CloseIdleConnections()
		}
		if pair.pin != "" {
			sClient.CloseIdleConnections()
		}
	}, mux: http.NewServeMux()}
	for _, pattern := range web.MobileAPIPatterns() {
		s.mux.HandleFunc(pattern, s.forward)
	}
	s.mux.HandleFunc("GET /android/update-progress", s.updateProgressStatus)
	s.mux.HandleFunc("GET /diagnostics/crashes", crashDiagnostics(platformandroid.ExitHistory))
	s.mux.HandleFunc("POST /api/v1/android/notes-export", func(w http.ResponseWriter, r *http.Request) {
		s.saveNotesExport(w, r, mygo.Dialog.SaveCopy)
	})
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		offlineError(w, http.StatusNotFound, "route_unavailable", "Эта функция недоступна в Android-версии LibreShelf")
	})
	s.mux.Handle("/", web.Handler())
	return s
}

func (s *readerSession) probe(ctx context.Context) error {
	_, err := s.probeCatalog(ctx, nil)
	return err
}

func (s *readerSession) probeCatalog(ctx context.Context, comicIDs []string) (_ map[string]book.ComicIssueDetails, err error) {
	authFailed := false
	defer func() {
		s.offlineAuthFailed.Store(authFailed)
		s.online.Store(err == nil)
	}()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	query := ""
	var limit int64 = 4096
	if len(comicIDs) > 0 {
		values := url.Values{"comic_alias_book": comicIDs}
		if s.verifyComicDetails {
			values.Set("comic_issue_details", "1")
		}
		query = values.Encode()
		limit = 1 << 20
	}
	req, err := s.newRequest(ctx, http.MethodGet, "/api/v1/health", query, nil)
	if err != nil {
		authFailed = errors.Is(err, errLANReaderOnly)
		return nil, err
	}
	response, err := s.client.Do(req)
	if err != nil {
		return nil, errors.New("Сервер недоступен. Проверьте адрес и подключение к той же сети")
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusUnauthorized:
		authFailed = true
		return nil, errors.New("Сеанс доступа недействителен. Войдите снова в настройках сервера")
	case http.StatusForbidden:
		authFailed = true
		return nil, errors.New("Сервер отклонил доступ. Проверьте настройки мобильного сервера")
	case http.StatusOK:
		var health struct {
			Version       string                            `json:"version"`
			Ready         bool                              `json:"ready"`
			OfflineWrites bool                              `json:"offline_writes"`
			PDFInk        bool                              `json:"pdf_ink"`
			ReviewCards   bool                              `json:"review_cards"`
			ComicAliases  map[string][]string               `json:"comic_aliases"`
			ComicDetails  map[string]book.ComicIssueDetails `json:"comic_issue_details"`
			StudyNoteSync bool                              `json:"study_note_sync"`
		}
		if json.NewDecoder(io.LimitReader(response.Body, limit)).Decode(&health) == nil && health.Ready && health.Version != "" {
			s.studyNotesRemote.Store(health.StudyNoteSync && health.OfflineWrites)
			if s.local != nil && s.studyNotesRemote.Load() {
				s.enableOfflineStudyNotes()
			}
			if len(comicIDs) > 0 && health.ComicAliases != nil {
				s.local.refreshComicAliases(comicIDs, health.ComicAliases)
			}
			s.offlineWrites.Store(health.OfflineWrites)
			s.pdfInk.Store(health.PDFInk)
			s.reviewCardsRemote.Store(health.ReviewCards)
			return health.ComicDetails, nil
		}
	}
	return nil, errors.New("По указанному адресу не отвечает мобильный сервер LibreShelf")
}

func (s *readerSession) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// MyGo передаёт имена заголовков WebView в исходном регистре.
	headers := make(http.Header, len(r.Header))
	for name, values := range r.Header {
		key := http.CanonicalHeaderKey(name)
		headers[key] = append(headers[key], values...)
	}
	r.Header = headers
	if !s.localRequest(r) || s.ctx.Err() != nil {
		http.Error(w, "Доступ запрещён", http.StatusForbidden)
		return
	}
	if r.URL.RawPath != "" || path.Clean(r.URL.Path) != r.URL.Path {
		http.NotFound(w, r)
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *readerSession) newRequest(ctx context.Context, method, requestPath, rawQuery string, body io.Reader) (*http.Request, error) {
	if s.pair.origin == nil {
		return nil, errors.New("сервер не подключён")
	}
	if err := s.checkLegacyHTTP(ctx); err != nil {
		if ctx.Err() == nil {
			s.online.Store(false)
			s.offlineAuthFailed.Store(errors.Is(err, errLANReaderOnly))
		}
		return nil, err
	}
	target := *s.pair.origin
	target.Path, target.RawQuery = requestPath, rawQuery
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.pair.token)
	return req, nil
}

func transportTimedOut(err error) bool {
	var timeout net.Error
	return errors.As(err, &timeout) && timeout.Timeout()
}

func (s *readerSession) forward(w http.ResponseWriter, r *http.Request) {
	_ = s.forwardResponse(w, r)
}

func (s *readerSession) forwardResponse(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if s.local != nil && s.deviceStudyNotes(w, r) {
		return nil
	}
	if s.local != nil {
		switch r.Pattern {
		case "GET /api/v1/narration/voices":
			if !s.online.Load() {
				offlineJSON(w, 200, map[string]any{"voices": []any{}})
				return nil
			}
		case "POST /api/v1/reader/{session}/narration":
			s.forwardNarration(w, r)
			return nil
		}
	}
	bookOCR := s.local != nil && strings.HasSuffix(r.Pattern, " /api/v1/books/{id}/ocr")
	if bookOCR {
		r = s.bookOCRRequest(w, r)
		if r == nil {
			return nil
		}
	}
	query := r.URL.RawQuery
	scope := ""
	switch r.Pattern {
	case "GET /api/v1/books", "GET /api/v1/reading/continue":
		scope = "search_scope"
	case "GET /api/v1/annotations":
		scope = "notes_scope"
	case "GET /api/v1/annotations/export":
		if r.URL.Query().Get("format") == "tsv" {
			scope = "notes_scope"
		}
	}
	serverOnly := scope != "" && r.URL.Query().Get(scope) == "server"
	if serverOnly {
		if !s.online.Load() {
			offlineError(w, 503, "server_unavailable", "Сервер недоступен")
			return nil
		}
		values := r.URL.Query()
		if scope == "notes_scope" && (values.Get("cards") == "true" || values.Get("format") == "tsv") && !s.reviewCardsRemote.Load() {
			offlineError(w, http.StatusConflict, "review_cards_unavailable", "Сервер не поддерживает карточки для повторения")
			return nil
		}
		values.Del(scope)
		query = values.Encode()
	}
	remoteAudioOpen := false
	if !bookOCR && !serverOnly && s.local != nil {
		if s.serveOPDS(w, r) {
			return nil
		}
		var handled bool
		if r.Pattern == "POST /api/v1/books/{id}/open" {
			handled, remoteAudioOpen = s.openLocal(w, r, r.PathValue("id"))
		} else {
			handled = s.serveOnDevice(w, r)
		}
		if handled || !s.online.Load() && s.serveOffline(w, r) {
			return nil
		}
	}
	if r.ContentLength > maxRequestBody {
		http.Error(w, "Слишком большой запрос", http.StatusRequestEntityTooLarge)
		return nil
	}
	var body io.Reader
	// Открытие не использует тело. Без него сервер сразу видит отмену при подготовке аудио.
	if !remoteAudioOpen && r.Body != nil && r.Body != http.NoBody {
		body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	client := s.client
	if s.local != nil && !strings.HasSuffix(r.URL.Path, "/download") && r.Pattern != audioTrackRoute {
		timeout := 5 * time.Second
		if r.Pattern == "GET /api/v1/facets" {
			timeout = 15 * time.Second
		}
		if remoteAudioOpen {
			client, timeout = s.audioClient, audioPrepareTimeout
		}
		bounded, finish := context.WithTimeout(ctx, timeout)
		defer finish()
		ctx = bounded
	}
	req, err := s.newRequest(ctx, r.Method, r.URL.Path, query, body)
	if err != nil {
		if isLegacyHTTPConnectionError(err) {
			if serverOnly || s.local == nil || !s.serveOffline(w, r) {
				offlineError(w, http.StatusServiceUnavailable, "server_unavailable", err.Error())
			}
			return nil
		}
		http.Error(w, "Не удалось подготовить запрос", http.StatusBadRequest)
		return nil
	}
	if !remoteAudioOpen {
		req.ContentLength = r.ContentLength
	}
	for _, name := range []string{"Accept", "Content-Type", "Range", "If-Range", "X-LibreShelf-Activity"} {
		for _, value := range r.Header.Values(name) {
			req.Header.Add(name, value)
		}
	}
	req.Header.Set("X-LibreShelf-Client", "android")
	discovery := r.Pattern == "GET /api/v1/discovery"
	noteID := r.PathValue("id")
	equivalentNote := s.local != nil && r.Pattern == "GET /api/v1/annotations/{id}" && validBookID(noteID) && s.local.hasEquivalentBooks()
	bookNotes := r.Pattern == "GET /api/v1/books/{id}/annotations" && query == ""
	var notesRevision uint64
	if s.local != nil && (equivalentNote || bookNotes) {
		notesRevision = s.local.currentNotesRevision()
	}
	response, err := client.Do(req)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded || transportTimedOut(err) {
			if discovery {
				offlineError(w, http.StatusGatewayTimeout, "discovery_timeout", "Сервер не успел подготовить подборку")
			} else {
				offlineError(w, http.StatusGatewayTimeout, "server_timeout", "Сервер не успел обработать запрос. Попробуйте ещё раз")
			}
			return nil
		}
		if s.local != nil && ctx.Err() != context.Canceled {
			s.online.Store(false)
			if equivalentNote && s.readLocalNote(w, r, noteID) {
				return nil
			}
			if !serverOnly && s.serveOffline(w, r) {
				return nil
			}
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, `{"error":"Связь с сервером потеряна","code":"server_unavailable"}`)
		return nil
	}
	defer response.Body.Close()
	if equivalentNote && response.StatusCode == http.StatusNotFound {
		if _, _, err := s.local.updateEquivalentNote(noteID, nil, notesRevision); err != nil {
			offlineError(w, http.StatusConflict, "notes_changed", err.Error())
			return nil
		}
	}
	if s.local != nil && response.StatusCode == http.StatusUnauthorized {
		s.online.Store(false)
		if !serverOnly && s.serveOffline(w, r) {
			return nil
		}
	}
	if response.StatusCode == http.StatusUnauthorized {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":"Сеанс доступа истёк. Вернитесь к подключению и введите актуальный токен","code":"session_expired"}`)
		return nil
	}
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		http.Error(w, "Сервер вернул перенаправление", http.StatusBadGateway)
		return nil
	}
	for _, name := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Content-Disposition", "X-LibreShelf-Access", "X-LibreShelf-Cover-State"} {
		for _, value := range response.Header.Values(name) {
			w.Header().Add(name, value)
		}
	}
	if equivalentNote && response.StatusCode == http.StatusOK && r.URL.Query().Get("format") != "markdown" {
		data, readErr := io.ReadAll(io.LimitReader(response.Body, maxRequestBody+1))
		var note localAnnotation
		if readErr == nil && len(data) <= maxRequestBody && json.Unmarshal(data, &note) == nil && note.ID == noteID {
			local, ok, err := s.local.updateEquivalentNote(noteID, &note, notesRevision)
			if err != nil {
				w.Header().Del("Content-Length")
				offlineError(w, http.StatusConflict, "notes_changed", err.Error())
				return nil
			}
			if ok {
				w.Header().Del("Content-Length")
				offlineJSON(w, http.StatusOK, local)
				return nil
			}
		}
		w.WriteHeader(response.StatusCode)
		_, err = io.Copy(w, io.MultiReader(bytes.NewReader(data), response.Body))
		return err
	}
	if s.local != nil && response.StatusCode == http.StatusOK && (r.Pattern == "GET /api/v1/books/{id}" || r.Pattern == "GET /api/v1/books/{id}/annotations" || r.Pattern == "GET /api/v1/sources") {
		if data, readErr := io.ReadAll(io.LimitReader(response.Body, 4<<20)); readErr == nil {
			if bookNotes {
				s.cacheBookNotes(r.PathValue("id"), data, notesRevision)
			} else if r.Pattern == "GET /api/v1/books/{id}" {
				var record localRecord
				if json.Unmarshal(data, &record) == nil && record.ID == r.PathValue("id") {
					s.observeRemote(record)
				}
			} else if r.Pattern == "GET /api/v1/sources" {
				s.local.cacheOPDSCatalogs(data)
			}
			w.Header().Del("Content-Length")
			w.WriteHeader(response.StatusCode)
			_, err = io.Copy(w, io.MultiReader(bytes.NewReader(data), response.Body))
			return err
		}
	}
	w.WriteHeader(response.StatusCode)
	_, err = io.Copy(w, response.Body)
	return err
}

func (s *readerSession) appOrigin() string { return "mygo://" + s.host }

func (s *readerSession) androidOrigin() string { return "https://" + s.host + ".mygo.localhost" }

func (s *readerSession) localRequest(r *http.Request) bool {
	origin := r.URL.Scheme + "://" + r.URL.Host
	if r.URL.User != nil || origin != s.appOrigin() && origin != s.androidOrigin() {
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) > 1 || len(origins) == 1 && origins[0] != s.appOrigin() && origins[0] != s.androidOrigin() {
		return false
	}
	for _, site := range r.Header.Values("Sec-Fetch-Site") {
		if site == "cross-site" {
			return false
		}
	}
	return true
}

type gateway struct {
	mu      sync.RWMutex
	session *readerSession
	page    *mygo.Page
}

func (g *gateway) attach(page *mygo.Page, session *readerSession) {
	g.mu.Lock()
	previous := g.session
	g.page, g.session = page, session
	g.mu.Unlock()
	if previous != nil && previous != session {
		go previous.close()
	}
}

func (g *gateway) detach(page *mygo.Page) {
	g.mu.Lock()
	var detached *readerSession
	if g.page == page {
		detached = g.session
		g.page, g.session = nil, nil
	}
	g.mu.Unlock()
	if detached != nil {
		go detached.close()
	}
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	caller := mygo.CallerPage(r.Context())
	g.mu.RLock()
	page, session := g.page, g.session
	g.mu.RUnlock()
	if caller == nil || page != caller || session == nil {
		http.Error(w, "Доступ запрещён", http.StatusForbidden)
		return
	}
	session.ServeHTTP(w, r)
}

func (s *readerSession) readerNavigation(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	origin := u.Scheme + "://" + u.Host
	return raw == "about:blank" || u.User == nil && u.Path == "/" &&
		(origin == s.appOrigin() || origin == s.androidOrigin())
}
