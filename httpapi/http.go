// Package httpapi предоставляет версионированный транспорт для локального окна и будущих клиентов.
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/internal/releaseupdate"
	"libreshelf/jobs"
	"libreshelf/reader"
	"libreshelf/service"
	"libreshelf/source"
	"libreshelf/web"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// New создаёт HTTP-представление без запуска слушателя и без зависимости от оконной среды.
func New(app *service.App) http.Handler {
	return newHandler(app, func() config.Server { return app.Config().Server }, false, false, releaseupdate.Check)
}

// NewLoopback создаёт транспорт окна с доступом только с этого компьютера.
func NewLoopback(app *service.App) http.Handler {
	return newHandler(app, func() config.Server { return config.Server{} }, false, true, releaseupdate.Check)
}

// NewDesktopBrowser сохраняет настройки входа при запуске настольной сборки в браузере.
func NewDesktopBrowser(app *service.App) http.Handler {
	return newHandler(app, func() config.Server { return app.Config().Server }, false, true, releaseupdate.Check)
}

// NewMobile создаёт транспорт локальной сети с отдельным токеном запущенного сеанса.
func NewMobile(app *service.App, token string) http.Handler {
	return newHandler(app, func() config.Server { return config.Server{AllowRemote: true, Token: token} }, true, false, releaseupdate.Check)
}

func newHandler(app *service.App, auth func() config.Server, mobile, desktop bool, checkRelease releaseChecker) http.Handler {
	h := &handler{app: app, auth: auth, mobile: mobile, desktop: desktop, checkRelease: checkRelease, audioCookieKey: rand.Text()}
	mux := http.NewServeMux()
	h.registerAuth(mux)
	mux.HandleFunc("GET /api/v1/profile/inpx/{kind}", h.downloadProfileINPX)
	if mobile {
		for _, suffix := range []string{"", ".css", ".js"} {
			mux.HandleFunc(web.AndroidDeviceInvitationPath+suffix, deviceInvitationPage)
		}
	}
	mux.HandleFunc("GET /api/v1/health", h.health)
	mux.HandleFunc("GET /api/v1/books", h.books)
	mux.HandleFunc("GET /api/v1/reading/continue", h.books)
	mux.HandleFunc("GET /api/v1/discovery", h.discovery)
	mux.HandleFunc("GET /api/v1/authors", h.authors)
	mux.HandleFunc("GET /api/v1/series", h.series)
	mux.HandleFunc("GET /api/v1/series/order", h.seriesOrder)
	mux.HandleFunc("GET /api/v1/books/{id}/series/next", h.nextInSeries)
	mux.HandleFunc("GET /api/v1/text-index", h.textCoverage)
	mux.HandleFunc("POST /api/v1/text-index", h.indexText)
	mux.HandleFunc("GET /api/v1/text-search", h.textSearch)
	mux.HandleFunc("GET /api/v1/books/{id}", h.book)
	mux.HandleFunc("GET /api/v1/books/{id}/copies", h.bookCopies)
	mux.HandleFunc("PUT /api/v1/books/{id}/copies/visibility", h.setCopyVisibility)
	mux.HandleFunc("PATCH /api/v1/books/{id}/state", h.state)
	mux.HandleFunc(bookMetadataRoute, h.metadata)
	mux.HandleFunc("PUT /api/v1/books/{id}/metadata/cover", h.importCover)
	mux.HandleFunc("GET /api/v1/books/{id}/metadata/candidates", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		var lookup service.MetadataLookup
		for key, field := range map[string]**string{"title": &lookup.Title, "author": &lookup.Author, "isbn": &lookup.ISBN} {
			if values := query[key]; len(values) == 1 {
				*field = &values[0]
			} else if len(values) > 1 {
				failure(w, fmt.Errorf("поисковый параметр %q указан несколько раз", key))
				return
			}
		}
		items, err := app.SearchMetadata(r.Context(), r.PathValue("id"), lookup)
		result(w, items, err)
	})
	mux.HandleFunc("GET /api/v1/books/{id}/metadata/candidates/{candidate}/cover", func(w http.ResponseWriter, r *http.Request) {
		data, mime, err := app.CandidateCover(r.Context(), r.PathValue("id"), r.PathValue("candidate"))
		if err != nil {
			failure(w, err)
			return
		}
		w.Header().Set("Content-Type", mime)
		_, _ = w.Write(data)
	})
	mux.HandleFunc("POST /api/v1/books/{id}/metadata/apply", h.applyMetadata)
	mux.HandleFunc("GET /api/v1/books/{id}/metadata/history", h.metadataHistory)
	mux.HandleFunc("POST /api/v1/books/{id}/metadata/history/{revision}/undo", h.undoMetadata)
	mux.HandleFunc("GET /api/v1/books/{id}/cover", h.cover)
	mux.HandleFunc("GET /api/v1/books/{id}/excerpt", func(w http.ResponseWriter, r *http.Request) {
		app.MarkArchiveActivity()
		text, err := app.BookExcerpt(r.Context(), r.PathValue("id"))
		result(w, map[string]string{"text": text}, err)
	})
	mux.HandleFunc("POST /api/v1/books/{id}/enrich", h.enrichBook)
	mux.HandleFunc("GET /api/v1/books/{id}/download", h.download)
	mux.HandleFunc("POST /api/v1/books/{id}/text-encoding/preview", h.previewTextEncoding)
	mux.HandleFunc("PUT /api/v1/books/{id}/text-encoding", h.setTextEncoding)
	mux.HandleFunc("POST /api/v1/books/{id}/open", h.open)
	mux.HandleFunc("GET /api/v1/books/{id}/ocr", h.pdfOCR)
	mux.HandleFunc("POST /api/v1/books/{id}/ocr", h.pdfOCR)
	mux.HandleFunc("DELETE /api/v1/books/{id}/ocr", h.pdfOCR)
	mux.HandleFunc("GET /api/v1/reader/{session}/chapters/{index}", h.chapter)
	mux.HandleFunc("GET /api/v1/narration/voices", h.narrationVoices)
	mux.HandleFunc(shtormInstallGet, h.shtormInstall)
	mux.HandleFunc(shtormInstallPost, h.shtormInstall)
	mux.HandleFunc(shtormInstallDelete, h.shtormInstall)
	mux.HandleFunc("POST /api/v1/reader/{session}/narration", h.synthesizeNarration)
	mux.HandleFunc("GET /api/v1/reader/{session}/resources/{resource}", h.resource)
	mux.HandleFunc(audioTrackRoute, h.audioTrack)
	mux.HandleFunc("GET /api/v1/reader/{session}/pages/{page}", h.page)
	mux.HandleFunc("GET /api/v1/reader/{session}/pages/{page}/text", h.pageText)
	mux.HandleFunc("GET /api/v1/reader/{session}/search", h.searchBook)
	mux.HandleFunc("POST /api/v1/reader/{session}/locate", h.locateAnnotation)
	mux.HandleFunc("POST /api/v1/reader/{session}/annotations/pdf", h.exportPDFAnnotations)
	mux.HandleFunc("DELETE /api/v1/reader/{session}", h.closeReader)
	mux.HandleFunc("GET /api/v1/facets", func(w http.ResponseWriter, r *http.Request) {
		value, err := app.Facets(r.Context())
		result(w, value, err)
	})
	mux.HandleFunc("GET /api/v1/stats", func(w http.ResponseWriter, r *http.Request) {
		value, err := app.Catalog.Stats(r.Context())
		result(w, value, err)
	})
	mux.HandleFunc("GET /api/v1/books/{id}/annotations", h.annotations)
	mux.HandleFunc("POST /api/v1/books/{id}/annotations", h.addAnnotation)
	mux.HandleFunc("GET /api/v1/annotations", h.annotations)
	mux.HandleFunc("GET /api/v1/annotations/export", h.exportAnnotations)
	mux.HandleFunc("GET /api/v1/annotations/{id}", h.getAnnotation)
	mux.HandleFunc("PATCH /api/v1/annotations/{id}", h.updateAnnotation)
	mux.HandleFunc("PATCH /api/v1/annotations/{id}/position", h.setAnnotationPosition)
	mux.HandleFunc("DELETE /api/v1/annotations/{id}", h.deleteAnnotation)
	mux.HandleFunc("GET /api/v1/collections", h.collections)
	mux.HandleFunc("GET /api/v1/collections/members", func(w http.ResponseWriter, r *http.Request) {
		items, err := app.Catalog.CollectionMembers(r.Context())
		result(w, items, err)
	})
	mux.HandleFunc("POST /api/v1/collections", h.saveCollection)
	mux.HandleFunc("PATCH /api/v1/collections/{id}", h.saveCollection)
	mux.HandleFunc("DELETE /api/v1/collections/{id}", h.deleteCollection)
	mux.HandleFunc("GET /api/v1/collections/{id}/study-notes", h.listStudyNotes)
	mux.HandleFunc("POST /api/v1/collections/{id}/study-notes", h.saveStudyNote)
	mux.HandleFunc("GET /api/v1/collections/{id}/study-notes/{note_id}", h.readStudyNote)
	mux.HandleFunc("PATCH /api/v1/collections/{id}/study-notes/{note_id}", h.saveStudyNote)
	mux.HandleFunc("GET /api/v1/collections/{id}/study-notes/{note_id}/markdown", h.exportStudyNote)
	mux.HandleFunc("POST /api/v1/collections/{id}/books", h.addCollectionBooks)
	mux.HandleFunc("DELETE /api/v1/collections/{id}/books/{book_id}", func(w http.ResponseWriter, r *http.Request) {
		result(w, map[string]bool{"ok": true}, app.Catalog.RemoveFromCollection(r.Context(), r.PathValue("id"), r.PathValue("book_id")))
	})
	mux.HandleFunc("GET /api/v1/sources", h.sources)
	mux.HandleFunc(sourceINPXRoute, h.sourceINPX)
	mux.HandleFunc(sourceINPXSettingRoute, h.setSourceINPX)
	mux.HandleFunc(sourceINPXDownloadRoute, h.downloadSourceINPX)
	mux.HandleFunc(sourceINPXEnrichRoute, h.enrichSourceFolder)
	mux.HandleFunc(sourceINPXCancelRoute, h.enrichSourceFolder)
	mux.HandleFunc(sourceComicAliasesRoute, h.setSourceComicAliases)
	mux.HandleFunc(sourceComicScanRoute, h.scanSourceComicAliases)
	mux.HandleFunc("POST /api/v1/sources", h.saveSource)
	mux.HandleFunc("POST /api/v1/sources/preview", h.previewSource)
	mux.HandleFunc("POST /api/v1/sources/{id}/rebind", h.rebindSource)
	mux.HandleFunc("PUT /api/v1/sources/{id}", h.saveSource)
	mux.HandleFunc("DELETE /api/v1/sources/{id}", func(w http.ResponseWriter, r *http.Request) {
		result(w, map[string]bool{"ok": true}, app.DeleteSource(r.PathValue("id")))
	})
	mux.HandleFunc("POST /api/v1/sources/{id}/scan", func(w http.ResponseWriter, r *http.Request) {
		value, err := app.ScanSource(r.PathValue("id"))
		result(w, value, err)
	})
	mux.HandleFunc("GET /api/v1/sources/{id}/browse", func(w http.ResponseWriter, r *http.Request) {
		ctx, ok := h.opdsContext(w, r, false)
		if !ok {
			return
		}
		query := r.URL.Query()
		if query.Has("q") {
			value, err := app.SearchSource(ctx, r.PathValue("id"), query.Get("q"), query.Get("mode"))
			result(w, value, err)
			return
		}
		value, err := app.BrowseSource(ctx, r.PathValue("id"), query.Get("url"))
		result(w, value, err)
	})
	mux.HandleFunc("POST /api/v1/sources/{id}/acquire", h.acquire)
	mux.HandleFunc("GET /api/v1/jobs", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(activityHeader) == "reading" {
			app.MarkArchiveActivity()
		}
		items := app.Jobs.List()
		if !h.canManageLocalSource(r) {
			items = slices.DeleteFunc(items, func(job jobs.Snapshot) bool { return job.Kind == service.ShtormInstallJobKind })
		}
		if profile := catalog.ProfileID(r.Context()); profile != "" {
			items = slices.DeleteFunc(items, func(job jobs.Snapshot) bool { return job.SourceID != "managed-books-"+profile })
		}
		respond(w, map[string]any{"items": items})
	})
	mux.HandleFunc("POST /api/v1/jobs/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		if job, err := app.Jobs.Get(r.PathValue("id")); err == nil && job.Kind == service.ShtormInstallJobKind {
			if !h.canManageLocalSource(r) {
				authError(w, http.StatusForbidden, "narration_install_owner", errors.New("установка голосов доступна владельцу в защищённом подключении"))
				return
			}
			if r.PathValue("action") != "cancel" {
				failure(w, errors.New("установку голоса можно отменить и запустить заново"))
				return
			}
		}
		err := app.Jobs.Control(r.PathValue("id"), r.PathValue("action"))
		value, _ := app.Jobs.Get(r.PathValue("id"))
		result(w, value, err)
	})
	mux.HandleFunc("POST /api/v1/maintenance/scan", h.scanAll)
	mux.HandleFunc("POST /api/v1/maintenance/enrich", h.enrich)
	mux.HandleFunc("GET /api/v1/settings", h.getSettings)
	mux.HandleFunc("GET /api/v1/settings/schema", h.settingsSchema)
	mux.HandleFunc("PUT /api/v1/settings", h.settings)
	mux.HandleFunc(lanReaderPolicyGet, h.lanReaderPolicy)
	mux.HandleFunc(lanReaderPolicyPut, h.lanReaderPolicy)
	h.registerOPDSPublication(mux)
	mux.HandleFunc(releaseCheckRoute, h.releaseStatus)
	mux.HandleFunc("GET /api/v1/backup", h.downloadBackup)
	mux.HandleFunc("POST /api/v1/backup/inspect", h.uploadBackup)
	mux.HandleFunc("POST /api/v1/backup/restore", h.uploadBackup)
	mux.HandleFunc("POST /api/v1/demo", func(w http.ResponseWriter, r *http.Request) { value, err := app.CreateDemo(); result(w, value, err) })
	mux.HandleFunc("POST /api/v1/imports", h.importFiles)
	mux.HandleFunc("POST /api/v1/imports/books", h.importBooks)
	mux.HandleFunc(audiobookFolderRoute, h.importAudiobookFolder)
	mux.Handle("/", web.Handler())
	return h.protect(mux)
}

type handler struct {
	lanAdmin       *lanAdmin
	app            *service.App
	auth           func() config.Server
	mobile         bool
	desktop        bool
	audioCookieKey string
	throttle       profileThrottle
	checkRelease   releaseChecker
	releaseCheckMu sync.Mutex
	releaseCache   releaseCheckCache
	comicProofMu   sync.Mutex
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; media-src 'self' blob:; frame-src 'self' blob:; object-src 'none'; base-uri 'self'; form-action 'self'")
}

func (h *handler) protect(next *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)
		if h.mobile && !localNetworkPeer(r) {
			http.Error(w, "Доступ разрешён только из локальной сети", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Add("Vary", "Authorization, Cookie")
			auth := h.auth()
			local := loopbackRequest(r)
			if !local && !auth.AllowRemote {
				http.Error(w, "Доступ разрешён только с локального адреса", http.StatusForbidden)
				return
			}
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				http.Error(w, "Внешний origin не разрешён", http.StatusForbidden)
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || u.Host != r.Host {
					http.Error(w, "Внешний origin не разрешён", http.StatusForbidden)
					return
				}
			}
			if r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS" {
				if r.Header.Get("X-LibreShelf-Client") == "" {
					http.Error(w, "Отсутствует заголовок клиента", http.StatusForbidden)
					return
				}
			}
			_, pattern := next.Handler(r)
			var ok bool
			if r, ok = h.authenticate(w, r, pattern, local); !ok {
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func loopbackRequest(r *http.Request) bool {
	host := r.Host
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	host = strings.Trim(host, "[]")
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	return err == nil && net.ParseIP(peer).IsLoopback() && (host == "localhost" || net.ParseIP(host).IsLoopback())
}

func respond(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(value)
}
func result(w http.ResponseWriter, value any, err error) {
	if err != nil {
		failure(w, err)
		return
	}
	respond(w, value)
}
func failure(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	code := "invalid_request"
	if catalog.IsNotFound(err) {
		status = http.StatusNotFound
		code = "not_found"
	}
	if errors.Is(err, catalog.ErrPositionConflict) {
		status = http.StatusConflict
		code = "position_conflict"
	}
	if errors.Is(err, catalog.ErrAnnotationConflict) {
		status = http.StatusConflict
		code = "annotation_conflict"
	}
	if errors.Is(err, catalog.ErrCollectionConflict) {
		status = http.StatusConflict
		code = "collection_conflict"
	}
	if errors.Is(err, catalog.ErrShelfDeleteStudyNotes) {
		status = http.StatusConflict
		code = "shelf_delete_study_notes"
	}
	if errors.Is(err, catalog.ErrStudyNoteConflict) {
		status = http.StatusConflict
		code = "study_note_conflict"
	}
	if errors.Is(err, catalog.ErrStudyQuoteConflict) {
		status = http.StatusConflict
		code = "study_quote_conflict"
	}
	if errors.Is(err, catalog.ErrMetadataConflict) {
		status = http.StatusConflict
		code = "metadata_conflict"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		status = http.StatusRequestTimeout
		code = "timeout"
	}
	if errors.Is(err, context.Canceled) {
		status = 499
		code = "cancelled"
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	body := map[string]string{"error": err.Error(), "code": code}
	if en, kk, ok := config.ValidationTranslations(err); ok {
		body["error_en"], body["error_kk"] = en, kk
	}
	_ = json.NewEncoder(w).Encode(body)
}
func decode(w http.ResponseWriter, r *http.Request, out any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("ожидался один JSON-объект")
	}
	return nil
}
func integer(s string, fallback int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return fallback
	}
	return n
}

// ParseQuery преобразует транспортные параметры через общий контракт каталога.
func ParseQuery(values url.Values) catalog.Query { q, _ := catalog.QueryFromValues(values); return q }

func (h *handler) books(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		failure(w, err)
		return
	}
	q, err := catalog.QueryFromValues(values)
	if err != nil {
		failure(w, err)
		return
	}
	folder := values.Has("folder_id")
	if folder {
		var ok bool
		r, ok = applySourceFolder(w, r, values, h.app.SourceDefinitions())
		if !ok {
			return
		}
	}
	redact := folder && !h.canManageLocalSource(r)
	if r.Header.Get(activityHeader) == "catalog" {
		h.app.MarkArchiveActivity()
	} else {
		h.noteSearchActivity(r, q.Q)
	}
	if q.CollectionID != "" {
		collections, err := h.app.Catalog.Collections(r.Context())
		if err != nil {
			failure(w, err)
			return
		}
		for _, c := range collections {
			if c.ID == q.CollectionID && c.Query != "" {
				v, err := url.ParseQuery(strings.TrimPrefix(c.Query, "?"))
				if err != nil {
					failure(w, err)
					return
				}
				base, err := catalog.QueryFromValues(v)
				if err != nil {
					failure(w, err)
					return
				}
				base.Limit = q.Limit
				base.Offset = q.Offset
				base.HiddenCopies = base.HiddenCopies || q.HiddenCopies
				if q.Q != "" {
					base.Q = strings.TrimSpace(base.Q + " " + q.Q)
				}
				if q.Sort != "" {
					base.Sort = q.Sort
				}
				if q.Rules != nil {
					if base.Rules == nil {
						base.Rules = q.Rules
					} else {
						base.Rules = &catalog.Rule{Op: "and", Children: []catalog.Rule{*base.Rules, *q.Rules}}
					}
				}
				q = base
				break
			}
		}
	}
	if r.Pattern == "GET /api/v1/reading/continue" {
		value, err := h.app.Catalog.ContinueReading(r.Context(), q)
		if redact {
			redactBookLocations(value.Items)
		}
		result(w, value, err)
		return
	}
	if values.Get("count") == "false" {
		items, err := h.app.Catalog.SearchItems(r.Context(), q)
		if redact {
			redactBookLocations(items)
		}
		result(w, map[string][]catalog.Record{"items": items}, err)
		return
	}
	value, err := h.app.Catalog.Search(r.Context(), q)
	if redact {
		redactBookLocations(value.Items)
	}
	result(w, value, err)
}
func (h *handler) book(w http.ResponseWriter, r *http.Request) {
	value, err := h.app.Catalog.Get(r.Context(), r.PathValue("id"))
	if err == nil && r.Header.Get(web.ComicContentProofHeader) != "" {
		h.verifiedComic(w, r, value)
		return
	}
	result(w, value, err)
}

func (h *handler) health(w http.ResponseWriter, r *http.Request) {
	value := map[string]any{"version": service.Version, "ready": true, "offline_writes": true, "review_cards": true, "pdf_ink": true}
	ids := r.URL.Query()["comic_alias_book"]
	value["study_note_sync"] = true
	if len(ids) > 0 && len(ids) <= 16 {
		aliases := make(map[string][]string, len(ids))
		var series map[string]book.ComicIssueDetails
		if r.URL.Query().Get("comic_issue_details") == "1" {
			series = make(map[string]book.ComicIssueDetails, len(ids))
		}
		for _, id := range ids {
			if len(id) != 32 {
				respond(w, value)
				return
			}
			if _, err := hex.DecodeString(id); err != nil {
				respond(w, value)
				return
			}
			record, err := h.app.Catalog.Get(r.Context(), id)
			if catalog.IsNotFound(err) {
				continue
			}
			if err != nil {
				respond(w, value)
				return
			}
			if record.Format == "cbz" || record.Format == "cbr" {
				aliases[id] = record.SeriesAliases
				if issue := record.Metadata.ComicIssueDetails(); series != nil && issue.Series != "" && len(issue.Series) <= 2048 &&
					book.ComicIssueKey(issue.Number, issue.Index) != "" {
					series[id] = issue
				}
			}
		}
		value["comic_aliases"] = aliases
		if series != nil {
			value["comic_issue_details"] = series
		}
	}
	respond(w, value)
}

func (h *handler) state(w http.ResponseWriter, r *http.Request) {
	var patch catalog.StatePatch
	if err := decode(w, r, &patch); err != nil {
		failure(w, err)
		return
	}
	value, err := h.app.Catalog.PatchState(r.Context(), r.PathValue("id"), patch)
	result(w, value, err)
}

const bookMetadataRoute = "PATCH /api/v1/books/{id}/metadata"
const bookMetadataEditFlag = "X-LibreShelf-Metadata-Edit"

func (h *handler) metadata(w http.ResponseWriter, r *http.Request) {
	if h.mobile && !h.canManageLocalSource(r) {
		http.Error(w, "Правка сведений доступна владельцу в защищённом подключении", http.StatusForbidden)
		return
	}
	record, err := h.app.Catalog.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		failure(w, err)
		return
	}
	patch := struct {
		book.Metadata
		SeriesNumber *string `json:"series_number"`
		SeriesVolume *string `json:"series_volume"`
	}{Metadata: record.Metadata}
	if err = decode(w, r, &patch); err != nil {
		failure(w, err)
		return
	}
	metadata := patch.Metadata
	comic := record.Format == "cbz" || record.Format == "cbr"
	if patch.SeriesVolume != nil {
		volume, valid := book.NormalizeSeriesVolume(*patch.SeriesVolume)
		if !comic || !valid {
			failure(w, errors.New("для тома комикса укажите целое неотрицательное число"))
			return
		}
		metadata.SeriesVolume = volume
	}
	if patch.SeriesNumber != nil {
		metadata.SeriesNumber = *patch.SeriesNumber
		if comic {
			metadata.SeriesNumber = strings.TrimSpace(metadata.SeriesNumber)
			if len([]rune(metadata.SeriesNumber)) > 128 || strings.IndexFunc(metadata.SeriesNumber, unicode.IsControl) >= 0 {
				failure(w, errors.New("недопустимый номер выпуска"))
				return
			}
			metadata.SeriesIndex = book.ComicIssueIndex(metadata.SeriesNumber)
		}
	}
	if err = h.app.Catalog.SetMetadata(r.Context(), record.ID, metadata, true); err != nil {
		failure(w, err)
		return
	}
	value, err := h.app.Catalog.Get(r.Context(), record.ID)
	result(w, value, err)
}

func (h *handler) applyMetadata(w http.ResponseWriter, r *http.Request) {
	var input struct {
		CandidateID string   `json:"candidate_id"`
		Fields      []string `json:"fields"`
	}
	if err := decode(w, r, &input); err != nil {
		failure(w, err)
		return
	}
	value, err := h.app.ApplyMetadata(r.Context(), r.PathValue("id"), input.CandidateID, input.Fields)
	result(w, value, err)
}
func (h *handler) cover(w http.ResponseWriter, r *http.Request) {
	data, mime, err := h.app.Cover(r.Context(), r.PathValue("id"))
	if err != nil {
		failure(w, err)
		return
	}
	writeCover(w, data, mime, false)
}

func writeCover(w http.ResponseWriter, data []byte, mime string, detailsPending bool) {
	w.Header().Set("Content-Type", mime)
	if mime == "image/svg+xml" {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-LibreShelf-Cover-State", "fallback")
	} else {
		if !detailsPending {
			w.Header().Set("Cache-Control", "private, max-age=30")
		}
		w.Header().Set("X-LibreShelf-Cover-State", "ready")
	}
	_, _ = w.Write(data)
}
func (h *handler) enrichBook(w http.ResponseWriter, r *http.Request) {
	value, err := h.app.EnrichBook(r.PathValue("id"))
	result(w, value, err)
}
func (h *handler) open(w http.ResponseWriter, r *http.Request) {
	h.app.MarkArchiveActivity()
	open := h.app.OpenBook
	if h.mobile {
		open = h.app.OpenLocalBook
	}
	value, err := open(r.Context(), r.PathValue("id"))
	if err == nil && value.Audio != nil {
		h.setOwnerAudioCookie(w, r, value.ID)
	}
	result(w, value, err)
}
func (h *handler) download(w http.ResponseWriter, r *http.Request) {
	record, err := h.app.Catalog.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		failure(w, err)
		return
	}
	if h.mobile && record.Location.URL != "" {
		http.Error(w, "Загрузите сетевую книгу на компьютере", http.StatusForbidden)
		return
	}
	prepared, err := h.app.Reader.Acquire(r.Context(), record.Location, record.Format)
	if err != nil {
		failure(w, err)
		return
	}
	name := record.Metadata.Title + "." + record.Format
	defer prepared.Close()
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeFile(w, r, prepared.Path)
}
func (h *handler) closeReader(w http.ResponseWriter, r *http.Request) {
	if _, err := h.readerSession(r); err == nil {
		h.app.Reader.CloseSession(r.PathValue("session"))
	}
	respond(w, map[string]bool{"ok": true})
}

func (h *handler) readerSession(r *http.Request) (*reader.Session, error) {
	session, err := h.app.Reader.Get(r.PathValue("session"))
	if err == nil && session.ProfileID != catalog.ProfileID(r.Context()) {
		return nil, errors.New("сессия чтения завершена; откройте книгу повторно")
	}
	return session, err
}

func (h *handler) readerOCRRevision(r *http.Request, session *reader.Session) (string, error) {
	if session.BookID == "" || session.Document.Format != "pdf" {
		return "", nil
	}
	return h.app.Catalog.PDFOCRRevision(r.Context(), session.BookID, session.Document.ContentID)
}

func (h *handler) chapter(w http.ResponseWriter, r *http.Request) {
	s, err := h.readerSession(r)
	if err != nil {
		failure(w, err)
		return
	}
	index := integer(r.PathValue("index"), -1)
	if index < 0 || index >= len(s.Document.Chapters) {
		failure(w, errors.New("глава отсутствует"))
		return
	}
	h.app.MarkArchiveActivity()
	if r.URL.Query().Get("view") == "text-notes" {
		textChapter(w, r, s.Document, index)
		return
	}
	respond(w, s.Document.Chapters[index])
}
func (h *handler) resource(w http.ResponseWriter, r *http.Request) {
	s, err := h.readerSession(r)
	if err != nil {
		failure(w, err)
		return
	}
	res, ok := s.Document.Resources[r.PathValue("resource")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", res.MIME)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(res.Data)
}
func (h *handler) page(w http.ResponseWriter, r *http.Request) {
	if _, err := h.readerSession(r); err != nil {
		failure(w, err)
		return
	}
	data, mime, err := h.app.Reader.RenderPage(r.Context(), r.PathValue("session"), integer(r.PathValue("page"), 1), integer(r.URL.Query().Get("dpi"), 120))
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(data)
}
func (h *handler) pageText(w http.ResponseWriter, r *http.Request) {
	session, err := h.readerSession(r)
	if err != nil {
		failure(w, err)
		return
	}
	page, err := strconv.Atoi(r.PathValue("page"))
	if err != nil || page < 1 {
		failure(w, errors.New("ожидался положительный номер страницы"))
		return
	}
	var revision string
	if r.URL.Query().Get("ocr") == "true" {
		revision, err = h.readerOCRRevision(r, session)
		if err != nil {
			failure(w, err)
			return
		}
	}
	layer, err := h.app.Reader.PDFPageText(r.Context(), session.ID, page, revision)
	result(w, layer, err)
}
func (h *handler) searchBook(w http.ResponseWriter, r *http.Request) {
	s, err := h.readerSession(r)
	if err != nil {
		failure(w, err)
		return
	}
	query := r.URL.Query()
	h.noteSearchActivity(r, query.Get("q"))
	doc := s.Document
	if query.Get("ocr") == "true" {
		revision, err := h.readerOCRRevision(r, s)
		if err != nil {
			failure(w, err)
			return
		}
		doc, err = h.app.Reader.DocumentWithPDFOCR(r.Context(), doc, revision)
		if err != nil {
			failure(w, err)
			return
		}
	}
	items, total, err := reader.Search(r.Context(), doc, query.Get("q"), integer(query.Get("limit"), 100))
	result(w, map[string]any{"items": items, "total": total}, err)
}
func (h *handler) annotations(w http.ResponseWriter, r *http.Request) {
	items, err := h.annotationItems(r)
	result(w, struct {
		Items        []catalog.Annotation `json:"items"`
		CollectionID string               `json:"collection_id,omitempty"`
	}{items, r.URL.Query().Get("collection_id")}, err)
}
func (h *handler) annotationItems(r *http.Request) ([]catalog.Annotation, error) {
	query := r.URL.Query()
	id := r.PathValue("id")
	if id == "" {
		id = query.Get("book_id")
	}
	if query.Get("cards") == "true" || query.Get("format") == "tsv" {
		return h.app.Catalog.ReviewCards(r.Context(), id, query.Get("kind"), query.Get("q"), query.Get("tag"), query.Get("collection_id"))
	}
	return h.app.Catalog.AnnotationsWithTag(r.Context(), id, query.Get("kind"), query.Get("q"), query.Get("tag"), query.Get("collection_id"))
}
func (h *handler) addAnnotation(w http.ResponseWriter, r *http.Request) {
	var value catalog.Annotation
	if err := decode(w, r, &value); err != nil {
		failure(w, err)
		return
	}
	value, err := h.app.Catalog.AddAnnotation(r.Context(), r.PathValue("id"), value)
	result(w, value, err)
}
func (h *handler) updateAnnotation(w http.ResponseWriter, r *http.Request) {
	value, err := h.app.Catalog.GetAnnotation(r.Context(), r.PathValue("id"))
	if err != nil {
		failure(w, err)
		return
	}
	value.Review = nil
	payload := struct {
		catalog.Annotation
		Base *int64 `json:"updated_at_base"`
	}{Annotation: value}
	if err = decode(w, r, &payload); err != nil {
		failure(w, err)
		return
	}
	value, err = h.app.Catalog.UpdateAnnotationCompare(r.Context(), r.PathValue("id"), payload.Annotation, payload.Base)
	result(w, value, err)
}

func (h *handler) getAnnotation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	value, err := h.app.Catalog.GetAnnotation(r.Context(), r.PathValue("id"))
	if err == nil {
		_, err = h.app.Catalog.Get(r.Context(), value.BookID)
	}
	if err == nil && r.URL.Query().Get("format") == "markdown" {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		writeAnnotationMarkdown(w, r, value)
		return
	}
	result(w, value, err)
}
func (h *handler) deleteAnnotation(w http.ResponseWriter, r *http.Request) {
	var base *int64
	if raw := r.URL.Query().Get("updated_at_base"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			failure(w, errors.New("неверная версия заметки"))
			return
		}
		base = &value
	}
	result(w, map[string]bool{"ok": true}, h.app.Catalog.DeleteAnnotationCompare(r.Context(), r.PathValue("id"), base))
}
func (h *handler) exportAnnotations(w http.ResponseWriter, r *http.Request) {
	items, err := h.annotationItems(r)
	if err != nil {
		failure(w, err)
		return
	}
	switch r.URL.Query().Get("format") {
	case "tsv":
		w.Header().Set("Content-Type", "text/tab-separated-values; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="foliowake-cards.tsv"`)
		if _, err := io.WriteString(w, web.ReviewTSVHeader); err != nil {
			return
		}
		for _, a := range items {
			if err := web.WriteReviewTSV(w, a.Review, a.Tags, web.ExportAnnotationLink(r, a.ID)); err != nil {
				return
			}
		}
		return
	case "json":
		w.Header().Set("Content-Disposition", `attachment; filename="libreshelf-notes.json"`)
		respond(w, items)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="libreshelf-notes.md"`)
	_, _ = io.WriteString(w, "# Заметки LibreShelf\n\n")
	for _, a := range items {
		writeAnnotationMarkdown(w, r, a)
	}
}

func writeAnnotationMarkdown(w io.Writer, r *http.Request, a catalog.Annotation) {
	_, _ = io.WriteString(w, (web.AnnotationMarkdown{
		Title: a.Title, BookTitle: a.BookTitle, Format: a.BookFormat, Author: a.BookAuthor, Text: a.Text,
		Position: a.Position, Tags: a.Tags, Link: web.ExportAnnotationLink(r, a.ID),
	}).String())
}
func (h *handler) collections(w http.ResponseWriter, r *http.Request) {
	items, err := h.app.Catalog.Collections(r.Context())
	if err == nil {
		for i, c := range items {
			if c.Query != "" {
				values, err := url.ParseQuery(strings.TrimPrefix(c.Query, "?"))
				if err != nil {
					continue
				}
				q, err := catalog.QueryFromValues(values)
				if err != nil {
					continue
				}
				q.Limit = 1
				page, e := h.app.Catalog.Search(r.Context(), q)
				if e == nil {
					items[i].Count = page.Total
				}
			}
		}
	}
	result(w, map[string]any{"items": items}, err)
}
func (h *handler) saveCollection(w http.ResponseWriter, r *http.Request) {
	var value struct {
		catalog.Collection
		Base   *catalog.Collection `json:"base"`
		Absent bool                `json:"expected_absent"`
	}
	if err := decode(w, r, &value); err != nil {
		failure(w, err)
		return
	}
	if id := r.PathValue("id"); id != "" {
		value.ID = id
	}
	item, err := h.app.Catalog.SaveCollectionCompare(r.Context(), value.Collection, value.Base, value.Absent)
	result(w, item, err)
}
func (h *handler) deleteCollection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if r.ContentLength == 0 {
		result(w, map[string]bool{"ok": true}, h.app.Catalog.DeleteCollection(r.Context(), id))
		return
	}
	var value struct {
		Base *catalog.Collection `json:"base"`
	}
	if err := decode(w, r, &value); err != nil {
		failure(w, err)
		return
	}
	result(w, map[string]bool{"ok": true}, h.app.Catalog.DeleteCollectionCompare(r.Context(), id, value.Base))
}
func (h *handler) addCollectionBooks(w http.ResponseWriter, r *http.Request) {
	var value struct {
		BookIDs []string `json:"book_ids"`
	}
	if err := decode(w, r, &value); err != nil {
		failure(w, err)
		return
	}
	result(w, map[string]bool{"ok": true}, h.app.Catalog.AddToCollection(r.Context(), r.PathValue("id"), value.BookIDs))
}
func (h *handler) sources(w http.ResponseWriter, r *http.Request) {
	type view struct {
		source.Definition
		Health           string                `json:"health"`
		INPXAccess       bool                  `json:"inpx_access,omitempty"`
		ComicAliasAccess bool                  `json:"comic_alias_access,omitempty"`
		Folders          []sourceFolderSummary `json:"folders,omitempty"`
	}
	items := []view{}
	profile := catalog.ProfileID(r.Context())
	manage := h.canManageLocalSource(r)
	for _, def := range h.app.SourceDefinitions() {
		folders := sourceFolderSummaries(def)
		if profile != "" {
			def.Path, def.ArchiveRoot = "", ""
			if !source.IsDefaultOPDS(def) {
				def.URL = ""
			}
		}
		aliasAccess := manage && service.ComicAliasSource(def)
		if profile != "" || h.mobile && !aliasAccess {
			def.ComicSeriesAliases = nil
		}
		if !manage || profile != "" {
			def.INPXFolders = nil
		}
		items = append(items, view{Definition: def, Health: h.app.SourceHealth(def.ID),
			INPXAccess: manage && def.Kind == "files", ComicAliasAccess: aliasAccess, Folders: folders})
	}
	if profile != "" {
		items = append(items, view{Definition: source.Definition{ID: "managed-books-" + profile, Kind: "files", Name: "Личные книги", Enabled: true}, Health: "online"})
	}
	respond(w, map[string]any{"items": items})
}
func (h *handler) saveSource(w http.ResponseWriter, r *http.Request) {
	def := source.Definition{Enabled: true, Recursive: true, MaxPages: 1}
	if err := decode(w, r, &def); err != nil {
		failure(w, err)
		return
	}
	if id := r.PathValue("id"); id != "" {
		def.ID = id
	}
	value, err := h.app.SaveSource(def)
	if !h.canManageLocalSource(r) {
		value.INPXFolders = nil
	}
	result(w, value, err)
}
func (h *handler) acquire(w http.ResponseWriter, r *http.Request) {
	ctx, ok := h.opdsContext(w, r, true)
	if !ok {
		return
	}
	var entry source.Entry
	if err := decode(w, r, &entry); err != nil {
		failure(w, err)
		return
	}
	value, err := h.app.Acquire(ctx, r.PathValue("id"), entry)
	result(w, value, err)
}

func (h *handler) opdsContext(w http.ResponseWriter, r *http.Request, acquisition bool) (context.Context, bool) {
	ctx := r.Context()
	if !h.mobile && requestCredentials(r).owner {
		return ctx, true
	}
	def, err := h.app.FindSource(r.PathValue("id"))
	if err != nil || def.Kind != "opds" || !def.Enabled {
		http.Error(w, "Сетевой каталог недоступен", http.StatusForbidden)
		return ctx, false
	}
	if acquisition {
		ctx, err = source.WithOPDSAcquisition(ctx, def)
	} else {
		ctx, err = source.WithHTTPOrigin(ctx, def.URL)
	}
	if err != nil {
		failure(w, err)
	}
	return ctx, err == nil
}
func (h *handler) scanAll(w http.ResponseWriter, r *http.Request) {
	items := []jobs.Snapshot{}
	for _, s := range h.app.Config().Sources {
		if s.Enabled {
			value, err := h.app.ScanSource(s.ID)
			if err != nil {
				failure(w, err)
				return
			}
			items = append(items, value)
		}
	}
	respond(w, map[string]any{"items": items})
}
func (h *handler) enrich(w http.ResponseWriter, r *http.Request) {
	var options struct {
		Limit                  int             `json:"limit"`
		ArchiveWorkers         json.RawMessage `json:"archive_workers"`
		AdaptiveArchiveWorkers json.RawMessage `json:"adaptive_archive_workers"`
	}
	if r.ContentLength != 0 {
		if err := decode(w, r, &options); err != nil {
			failure(w, err)
			return
		}
	}
	var adaptive bool
	if options.AdaptiveArchiveWorkers != nil {
		if err := json.Unmarshal(options.AdaptiveArchiveWorkers, &adaptive); err != nil || string(options.AdaptiveArchiveWorkers) == "null" {
			failure(w, errors.New("adaptive_archive_workers должен быть логическим значением"))
			return
		}
	}
	if options.ArchiveWorkers != nil {
		var workers int
		if err := json.Unmarshal(options.ArchiveWorkers, &workers); err != nil {
			failure(w, err)
			return
		}
		if adaptive {
			value, err := h.app.EnrichAdaptiveArchives("", options.Limit, workers)
			result(w, value, err)
			return
		}
		value, err := h.app.EnrichArchives("", options.Limit, workers)
		result(w, value, err)
		return
	}
	if adaptive {
		failure(w, errors.New("адаптивное извлечение требует archive_workers=3"))
		return
	}
	value, err := h.app.Enrich("", options.Limit)
	result(w, value, err)
}
func (h *handler) getSettings(w http.ResponseWriter, r *http.Request) {
	if identity := requestCredentials(r); identity.owner && identity.secure {
		w.Header().Set(releaseCheckHeader, service.Version)
		if h.desktop && identity.local {
			w.Header().Set(automaticReleaseCheckHeader, "1")
		}
		w.Header().Set(lanReaderPolicyFlag, "1")
		w.Header().Set(opdsPublicationFlag, "1")
	}
	if h.canManageLocalSource(r) {
		w.Header().Set(shtormInstallHeader, "1")
		mode := "path"
		if h.mobile {
			mode = "source"
		}
		w.Header().Set(audiobookFolderFlag, mode)
	}
	if catalog.ProfileID(r.Context()) != "" {
		w.Header().Set("X-LibreShelf-Access", "reader")
		value, err := h.app.Catalog.ProfileSettings(r.Context())
		result(w, value, err)
		return
	}
	value := h.app.Config()
	if h.mobile {
		w.Header().Set("X-LibreShelf-Access", "reader")
		value.Server = config.Default().Server
		value.LANReaderSources = nil
		if h.canManageLocalSource(r) {
			w.Header().Set(bookMetadataEditFlag, "1")
		} else {
			for i := range value.Sources {
				value.Sources[i].ComicSeriesAliases = nil
			}
		}
	}
	if !h.canManageLocalSource(r) {
		for i := range value.Sources {
			value.Sources[i].INPXFolders = nil
		}
	}
	respond(w, value)
}

func (h *handler) settingsSchema(w http.ResponseWriter, r *http.Request) {
	groups := config.Schema()
	if h.mobile || catalog.ProfileID(r.Context()) != "" {
		allowed := groups[:0]
		for _, group := range groups {
			if group.ID == "appearance" || group.ID == "reader" || group.ID == "library" {
				allowed = append(allowed, group)
			}
		}
		groups = allowed
	}
	respond(w, map[string]any{"groups": groups, "genre_labels": config.GenreLabels(), "genre_translations": config.GenreLabelTranslations()})
}

func (h *handler) settings(w http.ResponseWriter, r *http.Request) {
	value := config.Default()
	if err := decode(w, r, &value); err != nil {
		failure(w, err)
		return
	}
	if catalog.ProfileID(r.Context()) != "" {
		value, err := h.app.Catalog.SaveProfileSettings(r.Context(), value)
		result(w, value, err)
		return
	}
	if h.mobile {
		err := h.app.Settings.Update(func(current *config.Config) error {
			current.Appearance, current.Reader, current.Library = value.Appearance, value.Reader, value.Library
			return nil
		})
		if err != nil {
			failure(w, err)
			return
		}
		h.getSettings(w, r)
		return
	}
	err := h.app.Settings.Update(func(current *config.Config) error {
		value.DefaultOPDSDisabled = current.DefaultOPDSDisabled
		value.LANReaderSources = current.LANReaderSources
		value.PreserveSourceOptions(*current)
		*current = value
		return nil
	})
	if err == nil && !h.canManageLocalSource(r) {
		value.Sources = slices.Clone(value.Sources)
		for i := range value.Sources {
			value.Sources[i].INPXFolders = nil
		}
	}
	result(w, value, err)
}

// importFiles сохраняет переданные копии и выбирает источник согласно их содержимому.
func (h *handler) importFiles(w http.ResponseWriter, r *http.Request) {
	c := h.app.Config()
	limit := int64(c.Storage.MaxBookMB) << 20
	r.Body = http.MaxBytesReader(w, r.Body, 1<<30)
	multipart, err := r.MultipartReader()
	if err != nil {
		failure(w, err)
		return
	}
	root := filepath.Join(h.app.DataDir, "imports", catalog.NewID())
	if err = os.MkdirAll(root, 0700); err != nil {
		failure(w, err)
		return
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(root)
		}
	}()
	var paths []string
	var indexes []string
	for {
		part, err := multipart.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			failure(w, err)
			return
		}
		if part.FileName() == "" {
			part.Close()
			continue
		}
		name := filepath.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
		if name == "." || name == "" || name == ".." {
			part.Close()
			continue
		}
		if len(paths) >= 200 {
			part.Close()
			failure(w, errors.New("за один импорт допускается не более 200 файлов"))
			return
		}
		path := filepath.Join(root, name)
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			part.Close()
			failure(w, fmt.Errorf("сохранение %s: %w", name, err))
			return
		}
		n, copyErr := io.Copy(file, io.LimitReader(part, limit+1))
		closeErr := file.Close()
		part.Close()
		if copyErr == nil {
			copyErr = closeErr
		}
		if copyErr == nil && n > limit {
			copyErr = errors.New("файл превышает ограничение размера; большую коллекцию подключите по исходному пути")
		}
		if copyErr != nil {
			failure(w, copyErr)
			return
		}
		paths = append(paths, path)
		if strings.EqualFold(filepath.Ext(path), ".inpx") {
			indexes = append(indexes, path)
		}
	}
	if len(paths) == 0 {
		failure(w, errors.New("файлы не переданы"))
		return
	}
	if len(indexes) > 1 {
		failure(w, errors.New("передайте один INPX вместе с его архивами; разные каталоги импортируются отдельно"))
		return
	}
	name := "Импорт · " + time.Now().Format("02.01 15:04")
	definitions := []source.Definition{}
	if len(indexes) == 0 {
		definitions = append(definitions, source.Definition{ID: catalog.NewID(), Kind: "files", Name: name, Path: root, Enabled: true, Recursive: true})
	} else {
		definitions = append(definitions, source.Definition{ID: catalog.NewID(), Kind: "inpx", Name: filepath.Base(indexes[0]), Path: indexes[0], ArchiveRoot: root, Enabled: true})
		looseRoot := filepath.Join(root, "books-"+catalog.NewID())
		looseCount := 0
		for _, path := range paths {
			extension := strings.ToLower(filepath.Ext(path))
			if extension == ".inpx" || extension == ".zip" {
				continue
			}
			if err = os.MkdirAll(looseRoot, 0700); err == nil {
				err = os.Rename(path, filepath.Join(looseRoot, filepath.Base(path)))
			}
			if err != nil {
				failure(w, err)
				return
			}
			looseCount++
		}
		if looseCount > 0 {
			definitions = append(definitions, source.Definition{ID: catalog.NewID(), Kind: "files", Name: name + " · книги", Path: looseRoot, Enabled: true, Recursive: true})
		}
	}
	if err = h.app.Settings.Update(func(c *config.Config) error {
		c.Sources = append(c.Sources, definitions...)
		return nil
	}); err != nil {
		failure(w, err)
		return
	}
	committed = true
	type pendingScan struct {
		SourceID string `json:"source_id"`
		Error    string `json:"error"`
		RetryURL string `json:"retry_url"`
	}
	started := []jobs.Snapshot{}
	var pending []pendingScan
	var primaryJob *jobs.Snapshot
	for i, def := range definitions {
		job, err := h.app.ScanSource(def.ID)
		if err != nil {
			pending = append(pending, pendingScan{SourceID: def.ID, Error: err.Error(), RetryURL: "/api/v1/sources/" + def.ID + "/scan"})
			continue
		}
		if i == 0 {
			primaryJob = &job
		}
		started = append(started, job)
	}
	response := map[string]any{"source": definitions[0], "job": primaryJob, "sources": definitions, "jobs": started}
	if len(pending) > 0 {
		response["pending_scans"] = pending
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusAccepted)
	}
	respond(w, response)
}
