package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/service"
	"libreshelf/source"
	"libreshelf/web"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
)

// NewLANReader публикует чтение общей библиотеки без передачи учётных данных по HTTP.
func NewLANReader(app *service.App, address netip.AddrPort, subnet netip.Prefix, apk string) http.Handler {
	return NewLANReaderWithFolioInk(app, address, subnet, apk, nil)
}

const FolioInkServerName = "folioink.foliowake.local"

// FolioInkDiscovery содержит только публичные данные для проверки сервера.
type FolioInkDiscovery struct {
	Port   uint16 `json:"port"`
	CA     string `json:"ca"`
	SHA256 string `json:"sha256"`
}

// NewLANReaderWithFolioInk публикует сертификат только в выбранной гостевой сети.
func NewLANReaderWithFolioInk(app *service.App, address netip.AddrPort, subnet netip.Prefix, apk string, folioInk *FolioInkDiscovery) http.Handler {
	return NewLANReaderWithAdmin(app, address, subnet, apk, folioInk, nil)
}

// NewLANReaderWithAdmin включает только управление источниками и локальным OPDS
// на явно заданном порту DSM. Прежние слушатели не получают новых разрешений.
func NewLANReaderWithAdmin(app *service.App, address netip.AddrPort, subnet netip.Prefix, apk string, folioInk *FolioInkDiscovery, password *LANAdminPassword) http.Handler {
	h := &handler{app: app, mobile: true}
	mux := http.NewServeMux()
	if password != nil && *password != (LANAdminPassword{}) && address.Port() == 17410 {
		h.lanAdmin = &lanAdmin{password: *password, sessions: make(map[[sha256.Size]byte]lanAdminSession)}
		h.lanAdmin.register(mux, h)
	}
	if folioInk != nil {
		mux.HandleFunc("GET /api/v1/folioink", func(w http.ResponseWriter, r *http.Request) {
			respond(w, folioInk)
		})
	}
	for _, suffix := range []string{"", ".css", ".js"} {
		mux.HandleFunc(web.AndroidDeviceInvitationPath+suffix, deviceInvitationPage)
	}
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		respond(w, map[string]any{"version": service.Version, "ready": true, "offline_writes": false})
	})
	mux.HandleFunc("GET /api/v1/settings", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-LibreShelf-Access", "lan-reader")
		if h.lanAdmin != nil {
			w.Header().Set(lanAdminHeader, "1")
		}
		value := config.Default()
		value.Sources = []source.Definition{}
		value.Indexing.ExtractVisibleCovers = app.Config().Indexing.ExtractVisibleCovers
		respond(w, value)
	})
	mux.HandleFunc("GET /api/v1/settings/schema", h.settingsSchema)
	mux.HandleFunc("GET /api/v1/sources", func(w http.ResponseWriter, r *http.Request) {
		respond(w, map[string][]lanSourceView{"items": lanReaderScope(r).sources})
	})
	mux.HandleFunc("GET /api/v1/facets", func(w http.ResponseWriter, r *http.Request) {
		value, err := app.LANReaderFacets(r.Context(), lanReaderScope(r).revision)
		result(w, value, err)
	})
	mux.HandleFunc("GET /api/v1/books", func(w http.ResponseWriter, r *http.Request) {
		values, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			failure(w, err)
			return
		}
		query, err := catalog.QueryFromValues(values)
		if err != nil {
			failure(w, err)
			return
		}
		if values.Has("folder_id") {
			var ok bool
			r, ok = applySourceFolder(w, r, values, lanReaderScope(r).definitions)
			if !ok {
				return
			}
		}
		query.IncludeDeleted = false
		if values.Get("count") == "false" {
			items, err := app.Catalog.SearchItems(r.Context(), query)
			redactBookLocations(items)
			result(w, map[string][]catalog.Record{"items": items}, err)
			return
		}
		page, err := app.Catalog.Search(r.Context(), query)
		redactBookLocations(page.Items)
		result(w, page, err)
	})
	bookRoute := func(pattern string, action func(http.ResponseWriter, *http.Request, catalog.Record)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			book, err := app.Catalog.Get(r.Context(), r.PathValue("id"))
			if err != nil {
				http.NotFound(w, r)
				return
			}
			action(w, r, book)
		})
	}
	bookRoute("GET /api/v1/books/{id}", func(w http.ResponseWriter, r *http.Request, book catalog.Record) {
		book.Key, book.Location = "", source.Locator{}
		respond(w, book)
	})
	bookRoute("GET /api/v1/books/{id}/cover", func(w http.ResponseWriter, r *http.Request, book catalog.Record) {
		data, mime, err := app.CoverReadOnly(r.Context(), book.ID)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if book.MetadataState == "basic" || mime == "image/svg+xml" {
			revision := lanReaderScope(r).revision
			location, sourceID := book.Location, book.SourceID
			app.QueueSharedBookDetails(book, func(current catalog.Record) bool {
				return current.Location == location && current.SourceID == sourceID && publishedLANScope(app).revision == revision
			})
		}
		w.Header().Set("X-LibreShelf-Metadata-State", book.MetadataState)
		writeCover(w, data, mime, book.MetadataState == "basic")
	})
	bookRoute("GET /api/v1/books/{id}/excerpt", func(w http.ResponseWriter, r *http.Request, book catalog.Record) {
		excerpt, err := app.BookExcerpt(r.Context(), book.ID)
		if err != nil {
			http.Error(w, "Не удалось прочитать фрагмент книги", http.StatusUnprocessableEntity)
			return
		}
		respond(w, map[string]string{"text": excerpt})
	})
	bookRoute("POST /api/v1/books/{id}/open", func(w http.ResponseWriter, r *http.Request, book catalog.Record) {
		app.MarkArchiveActivity()
		entry, err := app.OpenLocalBookReadOnly(r.Context(), book.ID)
		if err != nil {
			http.Error(w, "Не удалось открыть локальный файл книги", http.StatusUnprocessableEntity)
			return
		}
		respond(w, entry)
	})
	mux.HandleFunc("GET /api/v1/reader/{session}/chapters/{index}", h.chapter)
	mux.HandleFunc("GET /api/v1/reader/{session}/resources/{resource}", h.resource)
	mux.HandleFunc(audioTrackRoute, h.audioTrack)
	mux.HandleFunc("GET /api/v1/reader/{session}/pages/{page}", h.page)
	mux.HandleFunc("GET /api/v1/reader/{session}/pages/{page}/text", h.pageText)
	mux.HandleFunc("GET /api/v1/reader/{session}/search", h.searchBook)
	mux.HandleFunc("POST /api/v1/reader/{session}/locate", h.locateAnnotation)
	mux.HandleFunc("DELETE /api/v1/reader/{session}", h.closeReader)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Это действие доступно в защищённом подключении", http.StatusForbidden)
	})
	mux.Handle("/", web.Handler())
	assets := WithAndroidAPK(mux, apk)
	guest := "lan-reader-" + rand.Text()
	origin := "http://" + address.String()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || r.TLS != nil || !address.Addr().Is4() || !address.Addr().IsPrivate() || !subnet.Contains(address.Addr()) ||
			!peer.Addr().IsPrivate() || !subnet.Contains(peer.Addr()) || r.Host != address.String() || r.URL.IsAbs() || !lanReaderHeaders(r, origin) {
			http.Error(w, "Доступ разрешён только из выбранной домашней сети", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
			if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-LibreShelf-Client") != "web" {
				http.Error(w, "Отсутствует заголовок клиента", http.StatusForbidden)
				return
			}
			scope := publishedLANScope(app)
			ctx := catalog.WithProfile(r.Context(), guest+":"+peer.Addr().String()+":"+scope.revision)
			ctx = catalog.WithLocalSourceScope(ctx, scope.definitions)
			r = r.WithContext(context.WithValue(ctx, lanReaderScopeKey{}, scope))
		}
		assets.ServeHTTP(w, r)
	})
}

func lanReaderHeaders(r *http.Request, origin string) bool {
	for name := range r.Header {
		key := strings.ToLower(name)
		if key == "forwarded" || key == "x-real-ip" || strings.HasPrefix(key, "x-forwarded-") {
			return false
		}
	}
	origins := r.Header.Values("Origin")
	if len(origins) > 0 && (len(origins) != 1 || origins[0] != origin) {
		return false
	}
	for _, value := range r.Header.Values("Sec-Fetch-Site") {
		if value != "same-origin" && value != "none" {
			return false
		}
	}
	return true
}

type lanReaderScopeKey struct{}

type lanSourceView struct {
	source.Definition
	Folders []sourceFolderSummary `json:"folders,omitempty"`
}

type lanScope struct {
	sources     []lanSourceView
	definitions []source.Definition
	revision    string
}

func lanReaderScope(r *http.Request) lanScope {
	return r.Context().Value(lanReaderScopeKey{}).(lanScope)
}

func publishedLANScope(app *service.App) lanScope {
	scope := lanScope{sources: []lanSourceView{}}
	var locations []struct{ ID, Kind, Path, ArchiveRoot string }
	cfg := app.Config()
	for _, def := range cfg.Sources {
		if !eligibleLANReaderSource(def) || cfg.LANReaderSources != nil && !slices.Contains(cfg.LANReaderSources, def.ID) {
			continue
		}
		scope.sources = append(scope.sources, lanSourceView{Definition: lanReaderSourceSummary(def), Folders: sourceFolderSummaries(def)})
		scope.definitions = append(scope.definitions, def)
		locations = append(locations, struct{ ID, Kind, Path, ArchiveRoot string }{def.ID, def.Kind, def.Path, def.ArchiveRoot})
	}
	// Изменение списка или расположения источников закрывает доступ через прежние сеансы чтения.
	raw, _ := json.Marshal(locations)
	fingerprint := sha256.Sum256(raw)
	scope.revision = hex.EncodeToString(fingerprint[:])
	return scope
}

func eligibleLANReaderSource(def source.Definition) bool {
	return def.Enabled && def.Path != "" && (def.Kind == "files" || def.Kind == "inpx") &&
		def.ID != "managed-books" && !strings.HasPrefix(def.ID, "managed-books-")
}

func lanReaderSourceSummary(def source.Definition) source.Definition {
	name := strings.TrimSpace(def.Name)
	if name == "" || name == def.Path || name == def.ArchiveRoot {
		name = filepath.Base(def.Path)
	}
	return source.Definition{ID: def.ID, Name: name, Kind: def.Kind, Enabled: true}
}

func redactBookLocations(items []catalog.Record) {
	for index := range items {
		items[index].Key, items[index].Location = "", source.Locator{}
	}
}
