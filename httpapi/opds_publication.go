package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/xml"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/language"

	"libreshelf/catalog"
	"libreshelf/reader"
	"libreshelf/source"
)

const (
	opdsPublicationPath   = "/api/v1/opds-publication"
	opdsPublicationGet    = "GET " + opdsPublicationPath
	opdsPublicationPut    = "PUT " + opdsPublicationPath
	opdsPublicationDelete = "DELETE " + opdsPublicationPath
	opdsPublicationFlag   = "X-LibreShelf-OPDS-Publication"
	opdsPath              = "/opds"
	opdsSearchPath        = "/opds/search.xml"
	opdsUsername          = "foliowake"
	opdsFeedType          = "application/atom+xml;profile=opds-catalog;kind=acquisition"
	opdsSearchType        = "application/opensearchdescription+xml"
	opdsPageSize          = 50
)

var opdsFormats = map[string]string{
	"azw3": "application/vnd.amazon.ebook",
	"cbr":  "application/vnd.comicbook-rar",
	"cbz":  "application/vnd.comicbook+zip",
	"epub": "application/epub+zip",
	"fb2":  "application/x-fictionbook+xml",
	"mobi": "application/x-mobipocket-ebook",
	"pdf":  "application/pdf",
	"txt":  "text/plain",
}

func (h *handler) registerOPDSPublication(mux *http.ServeMux) {
	mux.HandleFunc(opdsPublicationGet, h.opdsPublication)
	mux.HandleFunc(opdsPublicationPut, h.opdsPublication)
	mux.HandleFunc(opdsPublicationDelete, h.opdsPublication)
	h.registerOPDSFeeds(mux, h.requireOPDS)
}

func (h *handler) registerOPDSFeeds(mux *http.ServeMux, guard func(opdsAction) http.HandlerFunc) {
	h.registerOPDS2(mux, guard)
	mux.HandleFunc("GET "+opdsPath, guard(h.opdsFeed))
	mux.HandleFunc("GET "+opdsPath+"/{$}", guard(h.opdsFeed))
	mux.HandleFunc("GET "+opdsSearchPath, guard(h.opdsSearch))
	mux.HandleFunc("GET "+opdsPath+"/books/{id}/cover", guard(h.opdsCover))
	mux.HandleFunc("GET "+opdsPath+"/books/{id}/download/{filename}", guard(h.opdsDownload))
}

func opdsSourceRoot(def source.Definition) (path, real, key string) {
	if !def.Enabled || def.Path == "" || (def.Kind != "files" && def.Kind != "inpx") {
		return "", "", ""
	}
	path = def.Path
	if def.Kind == "inpx" {
		path = def.ArchiveRoot
		if path == "" {
			path = filepath.Dir(def.Path)
		}
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", "", ""
	}
	real, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", "", ""
	}
	return path, real, source.StableKey(def.Kind, def.Path, def.ArchiveRoot, real)
}

func (h *handler) opdsSources() []source.Definition {
	if h.lanAdmin != nil {
		return publishedLANScope(h.app).definitions
	}
	return h.app.Config().Sources
}

func (h *handler) opdsGrant(ctx context.Context) (catalog.OPDSPublication, error) {
	if h.lanAdmin != nil {
		return h.app.Catalog.LANOPDSPublication(ctx)
	}
	return h.app.Catalog.OPDSPublication(ctx)
}

func (h *handler) saveOPDSGrant(ctx context.Context, grant catalog.OPDSPublication) error {
	if h.lanAdmin != nil {
		return h.app.Catalog.SaveLANOPDSPublication(ctx, grant)
	}
	return h.app.Catalog.SaveOPDSPublication(ctx, grant)
}

func (h *handler) opdsPublication(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Accept-Language")
	ctx := r.Context()
	definitions := h.opdsSources()
	available := make(map[string]string)
	response := struct {
		Enabled  bool                `json:"enabled"`
		Path     string              `json:"path"`
		PathV2   string              `json:"path_v2"`
		Username string              `json:"username"`
		Password string              `json:"password,omitempty"`
		Sources  []source.Definition `json:"sources"`
		Selected []string            `json:"selected"`
	}{Path: opdsPath, PathV2: opds2Path, Username: opdsUsername, Sources: []source.Definition{}, Selected: []string{}}
	for _, def := range definitions {
		if _, _, key := opdsSourceRoot(def); key != "" {
			available[def.ID] = key
			response.Sources = append(response.Sources, lanReaderSourceSummary(def))
		}
	}
	switch r.Method {
	case http.MethodPut:
		var input struct {
			Selected []string `json:"selected"`
		}
		if err := decode(w, r, &input); err != nil {
			failure(w, err)
			return
		}
		if len(input.Selected) == 0 || len(input.Selected) > 64 {
			failure(w, errors.New(opdsRequestLanguage(r).tr("выберите от одного до 64 источников OPDS", "Select between 1 and 64 OPDS sources", "1-ден 64-ке дейін OPDS дереккөзін таңдаңыз")))
			return
		}
		grant := catalog.OPDSPublication{Sources: make(map[string]string, len(input.Selected))}
		for _, id := range input.Selected {
			key := available[id]
			if key == "" || grant.Sources[id] != "" {
				failure(w, errors.New(opdsRequestLanguage(r).tr("источник OPDS недоступен или указан дважды", "OPDS source unavailable or selected twice", "OPDS дереккөзі қолжетімсіз немесе екі рет таңдалған")))
				return
			}
			grant.Sources[id] = key
		}
		password := rand.Text()
		grant.PasswordHash = sha256.Sum256([]byte(password))
		if err := h.saveOPDSGrant(ctx, grant); err != nil {
			failure(w, err)
			return
		}
		response.Enabled, response.Password, response.Selected = true, password, input.Selected
	case http.MethodDelete:
		if err := h.saveOPDSGrant(ctx, catalog.OPDSPublication{}); err != nil {
			failure(w, err)
			return
		}
	default:
		grant, err := h.opdsGrant(ctx)
		if err != nil {
			failure(w, err)
			return
		}
		response.Enabled = len(grant.Sources) > 0
		for _, def := range response.Sources {
			if available[def.ID] == grant.Sources[def.ID] {
				response.Selected = append(response.Selected, def.ID)
			}
		}
	}
	respond(w, response)
}

var opdsLanguages = language.NewMatcher([]language.Tag{language.Russian, language.English, language.Kazakh})

type opdsLanguage int

func opdsRequestLanguage(r *http.Request) opdsLanguage {
	_, index := language.MatchStrings(opdsLanguages, r.Header.Values("Accept-Language")...)
	return opdsLanguage(index)
}

func (l opdsLanguage) tr(ru, en, kk string) string {
	return [...]string{ru, en, kk}[l]
}

func (l opdsLanguage) invalidParams(w http.ResponseWriter) {
	http.Error(w, l.tr("Некорректные параметры каталога OPDS", "Invalid OPDS catalogue parameters", "OPDS каталогының параметрлері қате"), http.StatusBadRequest)
}

func (l opdsLanguage) unavailable(w http.ResponseWriter) {
	http.Error(w, l.tr("Не удалось получить каталог OPDS", "Could not load the OPDS catalogue", "OPDS каталогын жүктеу мүмкін болмады"), http.StatusServiceUnavailable)
}

func (l opdsLanguage) encodeError(w http.ResponseWriter) {
	http.Error(w, l.tr("Не удалось сформировать каталог OPDS", "Could not generate the OPDS catalogue", "OPDS каталогын жасау мүмкін болмады"), http.StatusInternalServerError)
}

type opdsAction func(http.ResponseWriter, *http.Request, opdsScope)

type opdsScope struct {
	lang      opdsLanguage
	catalogID string
	roots     map[string]opdsRoot
}

type opdsRoot struct {
	path, real string
}

func (h *handler) requireOPDS(action opdsAction) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		opdsHeaders(w)
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		if (!loopbackRequest(r) && (r.TLS == nil || !h.auth().AllowRemote || !localNetworkPeer(r))) ||
			r.URL.IsAbs() || !lanReaderHeaders(r, scheme+"://"+r.Host) {
			http.NotFound(w, r)
			return
		}
		h.serveOPDS(w, r, action)
	}
}

func opdsHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Add("Vary", "Authorization")
	w.Header().Add("Vary", "Accept-Language")
}

// Этот обработчик подключён только внутри проверки прямого IPv4-адреса,
// подсети и заголовков гостевой читалки. Вход admin не заменяет пароль OPDS.
func (h *handler) requireLANOPDS(action opdsAction) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		opdsHeaders(w)
		if h.lanAdmin == nil || r.TLS != nil || len(r.Header.Get("Authorization")) > 512 {
			http.NotFound(w, r)
			return
		}
		if h.lanAdmin.opdsBlocked(r) {
			lanSlowDown(w)
			return
		}
		h.serveOPDS(w, r, action)
	}
}

func (h *handler) serveOPDS(w http.ResponseWriter, r *http.Request, action opdsAction) {
	lang := opdsRequestLanguage(r)
	grant, err := h.opdsGrant(r.Context())
	if err != nil {
		http.Error(w, lang.tr("Каталог OPDS временно недоступен", "OPDS catalogue temporarily unavailable", "OPDS каталогы уақытша қолжетімсіз"), http.StatusServiceUnavailable)
		return
	}
	if len(grant.Sources) == 0 {
		http.NotFound(w, r)
		return
	}
	user, password, basic := r.BasicAuth()
	digest := sha256.Sum256([]byte(password))
	if !basic || user != opdsUsername || subtle.ConstantTimeCompare(digest[:], grant.PasswordHash[:]) != 1 {
		if h.lanAdmin != nil && r.Header.Get("Authorization") != "" {
			if !h.lanAdmin.opdsLimit.acquire(r) {
				lanSlowDown(w)
				return
			}
			defer h.lanAdmin.opdsLimit.release()
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="Foliowake OPDS"`)
		http.Error(w, lang.tr("Требуется пароль OPDS", "OPDS password required", "OPDS құпиясөзі қажет"), http.StatusUnauthorized)
		return
	}
	roots := make(map[string]opdsRoot, len(grant.Sources))
	var definitions []source.Definition
	for _, def := range h.opdsSources() {
		if grant.Sources[def.ID] == "" {
			continue
		}
		if path, real, key := opdsSourceRoot(def); key == grant.Sources[def.ID] {
			roots[def.ID] = opdsRoot{path, real}
			definitions = append(definitions, def)
		}
	}
	ctx := catalog.WithLocalSourceScope(catalog.WithProfile(r.Context(), ""), definitions)
	action(w, r.WithContext(ctx), opdsScope{lang: lang, catalogID: grant.CatalogID, roots: roots})
}

type opdsLink struct {
	Rel  string `xml:"rel,attr"`
	Href string `xml:"href,attr"`
	Type string `xml:"type,attr,omitempty"`
}

type opdsAuthor struct {
	Name string `xml:"name"`
}

type opdsEntry struct {
	ID      string       `xml:"id"`
	Title   string       `xml:"title"`
	Updated string       `xml:"updated"`
	Summary string       `xml:"summary,omitempty"`
	Authors []opdsAuthor `xml:"author,omitempty"`
	Links   []opdsLink   `xml:"link"`
}

type opdsFeedDocument struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	ID      string      `xml:"id"`
	Title   string      `xml:"title"`
	Updated string      `xml:"updated"`
	Author  opdsAuthor  `xml:"author"`
	Links   []opdsLink  `xml:"link"`
	Entries []opdsEntry `xml:"entry"`
}

func (h *handler) opdsFeed(w http.ResponseWriter, r *http.Request, scope opdsScope) {
	offset := 0
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err == nil && params.Has("offset") {
		offset, err = strconv.Atoi(params.Get("offset"))
	}
	query := strings.TrimSpace(params.Get("q"))
	if err != nil || offset < 0 || offset > 10_000_000 || len(query) > 512 {
		scope.lang.invalidParams(w)
		return
	}
	formats := make([]string, 0, len(opdsFormats))
	for format := range opdsFormats {
		formats = append(formats, format)
	}
	page, err := h.app.Catalog.SearchItems(r.Context(), catalog.Query{Q: query, LocalOriginals: true, Formats: formats,
		Limit: opdsPageSize + 1, Offset: offset, Sort: "title"})
	if err != nil {
		scope.lang.unavailable(w)
		return
	}
	link := func(offset int) string {
		values := url.Values{}
		if query != "" {
			values.Set("q", query)
		}
		if offset > 0 {
			values.Set("offset", strconv.Itoa(offset))
		}
		return (&url.URL{Path: opdsPath, RawQuery: values.Encode()}).String()
	}
	feed := opdsFeedDocument{
		ID: "urn:foliowake:" + scope.catalogID, Title: "Foliowake", Author: opdsAuthor{"Foliowake"},
		Links: []opdsLink{{"self", link(offset), opdsFeedType}, {"start", opdsPath, opdsFeedType}, {"search", opdsSearchPath, opdsSearchType}},
	}
	if offset > 0 {
		feed.Links = append(feed.Links, opdsLink{"previous", link(max(0, offset-opdsPageSize)), opdsFeedType})
	}
	if len(page) > opdsPageSize {
		page = page[:opdsPageSize]
		feed.Links = append(feed.Links, opdsLink{"next", link(offset + opdsPageSize), opdsFeedType})
	}
	var updated int64
	for _, book := range page {
		if book.Availability == "unknown" && !availableOPDSLooseFile(book, scope.roots[book.SourceID]) {
			continue
		}
		stamp := max(book.UpdatedAt, book.AddedAt)
		updated = max(updated, stamp)
		title := strings.TrimSpace(book.Metadata.Title)
		if title == "" {
			title = book.ID
		}
		resource := opdsPath + "/books/" + url.PathEscape(book.ID)
		entry := opdsEntry{
			ID: feed.ID + ":book:" + book.ID, Title: title, Updated: time.UnixMilli(stamp).UTC().Format(time.RFC3339),
			Summary: book.Metadata.Description,
			Links: []opdsLink{{"http://opds-spec.org/acquisition/open-access",
				resource + "/download/" + url.PathEscape(book.ID+"."+book.Format), opdsFormats[book.Format]}},
		}
		for _, name := range book.Metadata.Authors {
			entry.Authors = append(entry.Authors, opdsAuthor{name})
		}
		coverType := book.CoverMIME
		if coverType == "" {
			coverType = "image/svg+xml"
		}
		entry.Links = append(entry.Links, opdsLink{"http://opds-spec.org/image", resource + "/cover", coverType})
		feed.Entries = append(feed.Entries, entry)
	}
	feed.Updated = time.UnixMilli(updated).UTC().Format(time.RFC3339)
	scope.lang.writeOPDSXML(w, opdsFeedType, feed)
}

func (h *handler) opdsSearch(w http.ResponseWriter, r *http.Request, scope opdsScope) {
	// Existing clients without language preferences expect the original English description.
	description := "Search the Foliowake catalogue"
	if r.Header.Get("Accept-Language") != "" {
		description = scope.lang.tr("Поиск по каталогу Foliowake", description, "Foliowake каталогынан іздеу")
	}
	scope.lang.writeOPDSXML(w, opdsSearchType, struct {
		XMLName     xml.Name `xml:"http://a9.com/-/spec/opensearch/1.1/ OpenSearchDescription"`
		ShortName   string   `xml:"ShortName"`
		Description string   `xml:"Description"`
		URL         struct {
			Type     string `xml:"type,attr"`
			Template string `xml:"template,attr"`
		} `xml:"Url"`
	}{
		ShortName: "Foliowake", Description: description,
		URL: struct {
			Type     string `xml:"type,attr"`
			Template string `xml:"template,attr"`
		}{opdsFeedType, opdsPath + "?q={searchTerms}"},
	})
}

func (l opdsLanguage) writeOPDSXML(w http.ResponseWriter, contentType string, document any) {
	data, err := xml.Marshal(document)
	if err != nil {
		l.encodeError(w)
		return
	}
	w.Header().Set("Content-Type", contentType+";charset=utf-8")
	_, _ = io.WriteString(w, xml.Header)
	_, _ = w.Write(data)
}

func (h *handler) opdsCover(w http.ResponseWriter, r *http.Request, scope opdsScope) {
	book, ok := h.opdsBook(r)
	if !ok || book.Availability == "unknown" && !availableOPDSLooseFile(book, scope.roots[book.SourceID]) {
		http.NotFound(w, r)
		return
	}
	data, media, err := h.app.CoverReadOnly(r.Context(), book.ID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", media)
	_, _ = w.Write(data)
}

func (h *handler) opdsDownload(w http.ResponseWriter, r *http.Request, scope opdsScope) {
	book, ok := h.opdsBook(r)
	if !ok || r.PathValue("filename") != book.ID+"."+book.Format {
		http.NotFound(w, r)
		return
	}
	location, folder, err := opdsOriginal(book.Location, scope.roots[book.SourceID])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer folder.Close()
	prepared, err := h.app.Reader.AcquirePreservingSessions(source.WithLocalFileRoot(r.Context(), folder), location, book.Format)
	if errors.Is(err, reader.ErrCacheBusy) {
		w.Header().Set("Retry-After", "5")
		http.Error(w, scope.lang.tr("Кэш занят, повторите скачивание позже", "Cache busy, try downloading again later", "Кэш бос емес. Кейінірек қайта жүктеп көріңіз."), http.StatusServiceUnavailable)
		return
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer prepared.Close()
	filename := book.Metadata.Title + "." + book.Format
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Header().Set("Content-Type", opdsFormats[book.Format])
	http.ServeFile(w, r, prepared.Path)
}

func (h *handler) opdsBook(r *http.Request) (catalog.Record, bool) {
	book, err := h.app.Catalog.Get(r.Context(), r.PathValue("id"))
	available := book.Availability == "present" || book.Availability == "unknown" && book.Location.Archive == ""
	return book, err == nil && book.IndexPresent && available && book.Location.URL == "" && opdsFormats[book.Format] != ""
}

func availableOPDSLooseFile(book catalog.Record, root opdsRoot) bool {
	location, folder, err := opdsOriginal(book.Location, root)
	if err != nil {
		return false
	}
	defer folder.Close()
	info, err := folder.Lstat(location.Path)
	return err == nil && info.Mode().IsRegular()
}

func opdsOriginal(location source.Locator, root opdsRoot) (source.Locator, *os.Root, error) {
	name := &location.Path
	if location.Archive != "" {
		name = &location.Archive
	}
	relative, err := filepath.Rel(root.path, *name)
	if err != nil || root.real == "" || !filepath.IsLocal(relative) {
		return location, nil, os.ErrPermission
	}
	directory := root.real
	if relative == "." {
		// Для источника из одного файла разрешается только это имя.
		directory, relative = filepath.Dir(root.real), filepath.Base(root.real)
	}
	folder, err := os.OpenRoot(directory)
	*name = relative
	return location, folder, err
}
