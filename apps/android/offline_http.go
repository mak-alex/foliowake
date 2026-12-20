package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"libreshelf-android/internal/pdfandroid"
	"libreshelf/book"
	"libreshelf/config"
	"libreshelf/format"
	"libreshelf/reader"
	"libreshelf/source"
)

func offlineJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func offlineError(w http.ResponseWriter, status int, code, message string) {
	offlineJSON(w, status, map[string]string{"code": code, "error": message})
}

func (s *readerSession) localStatus(w http.ResponseWriter, r *http.Request) {
	l := s.local
	nearby := s.nearbyJobs.snapshot()
	l.mu.Lock()
	defer l.mu.Unlock()
	var downloaded, pending, conflicts int
	imports := map[string]int{"sent": l.importsSent}
	var importProgress *deviceImportProgress
	pendingBookStates := []string{}
	var opdsAvailable bool
	for _, catalog := range l.opds {
		opdsAvailable = opdsAvailable || catalog.URL != ""
	}
	for id, b := range l.books {
		if l.localPath(b) != "" {
			downloaded++
		}
		queuedImport := b.ImportName != "" && b.RemoteID == "" && (b.ImportTarget == "" || b.ImportTarget == l.profileKey)
		if b.Pending || queuedImport {
			pending++
		}
		if queuedImport {
			imports["pending"]++
			if l.importActive != nil && id == l.importActive.BookID {
				imports["active"]++
				importProgress = l.importActive
			} else if issue := l.importFailed[id].reason; issue != "" {
				imports[issue]++
			}
		}
		if b.pendingBookState() {
			pendingBookStates = append(pendingBookStates, id)
		}
		if b.Conflict {
			conflicts++
		}
		for _, note := range b.NoteChanges {
			pending++
			if note.Conflict {
				conflicts++
			}
		}
	}
	for id := range l.shelves {
		if item, ok := l.shelf(id); ok {
			if item.pending() {
				pending++
			}
			if item.Conflict {
				conflicts++
			}
		}
	}
	for _, item := range l.study.Notes {
		if item.Mutation != nil {
			pending++
		}
		if item.Conflict != "" {
			conflicts++
		}
	}
	mode := ""
	if imports["pending"] > 0 && s.offlineAuthFailed.Load() {
		imports["auth"] = 1
	}
	if s.pair.origin != nil {
		mode = "token"
		if s.pair.accountID != "" {
			mode = "account"
		}
		if s.pair.device {
			mode = "device"
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	slices.Sort(pendingBookStates)
	offlineJSON(w, 200, map[string]any{"auth_mode": mode, "device_invites": s.canInviteDevice(), "device_admin": mode == "token" && s.pair.pin != "", "online": s.online.Load(), "connected": s.pair.origin != nil, "server_found": s.pair.origin == nil && s.serverFound.Load(), "update_source": s.updateSource() != nil, "github_updates": s.githubUpdates != nil, "downloaded": downloaded, "pending": pending, "pending_book_states": pendingBookStates, "conflicts": conflicts, "opds_available": opdsAvailable, "audiobook_downloads": true, "study_notes": l.study.Enabled && l.studyErr == nil, "imports": imports, "import_progress": importProgress, "offline_writes": s.offlineWrites.Load(), "nearby_transfer": nearby, "shelf_revision": l.shelfVersion})
}

func (s *readerSession) serveOnDevice(w http.ResponseWriter, r *http.Request) bool {
	l := s.local
	if l == nil {
		return false
	}
	path, id := r.URL.Path, r.PathValue("id")
	if s.deviceShelves(w, r) {
		return true
	}
	if id := r.PathValue("session"); id != "" {
		if _, err := l.reader.Get(id); err == nil || !s.online.Load() {
			s.readLocal(w, r)
			return true
		}
		return false
	}
	switch path {
	case "/api/v1/settings/schema":
		offlineJSON(w, 200, map[string]any{"groups": config.Schema(), "genre_labels": config.GenreLabels(), "genre_translations": config.GenreLabelTranslations()})
		return true
	case "/api/v1/settings":
		w.Header().Set("X-LibreShelf-Access", "reader")
		if r.Method == http.MethodPut {
			var value config.Config
			d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody))
			if d.Decode(&value) != nil {
				offlineError(w, 400, "invalid_request", "Некорректные настройки устройства")
				return true
			}
			settings := config.Default()
			settings.Appearance, settings.Reader, settings.Library = value.Appearance, value.Reader, value.Library
			if err := l.preferences.Replace(settings); err != nil {
				if validation, ok := err.(*config.ValidationError); ok {
					offlineJSON(w, 400, map[string]string{"code": "invalid_request", "error": validation.Error(), "error_en": validation.Text("en"), "error_kk": validation.Text("kk")})
				} else {
					offlineError(w, 400, "invalid_request", err.Error())
				}
				return true
			}
		}
		offlineJSON(w, 200, l.preferences.Snapshot())
		return true
	case "/api/v1/books":
		shelfID := r.URL.Query().Get("collection_id")
		l.mu.Lock()
		shelf, cached := l.shelf(shelfID)
		l.mu.Unlock()
		if r.URL.Query().Get("device") == "true" || cached && shelf.pending() {
			s.listLocal(w, r, false)
			return true
		}
	case "/api/v1/reading/continue":
		if r.Method == http.MethodGet && r.URL.Query().Get("device") == "true" {
			s.listLocal(w, r, true)
			return true
		}
	case "/api/v1/annotations", "/api/v1/annotations/export":
		if r.Method == http.MethodGet && r.URL.Query().Get("notes_scope") == "device" {
			s.listLocalNotes(w, r, "")
			return true
		}
	case "/api/v1/facets":
		if r.URL.Query().Get("device") == "true" {
			s.localFacets(w)
			return true
		}
	}
	if id == "" {
		return false
	}
	if s.deviceNotes(w, r) {
		return true
	}
	b, saved := l.get(id)
	if path == "/api/v1/books/"+id+"/state" && saved {
		body := http.MaxBytesReader(w, r.Body, maxRequestBody)
		var p localPatch
		if err := json.NewDecoder(body).Decode(&p); err != nil {
			offlineError(w, 400, "invalid_request", "Некорректное изменение состояния")
			return true
		}
		s.patchLocal(w, id, p)
		return true
	}
	if path == "/api/v1/books/"+id && r.Method == http.MethodGet && r.URL.Query().Get("device") == "true" {
		if !saved || l.localPath(b) == "" {
			offlineError(w, http.StatusNotFound, "book_not_local", "Книга ещё не сохранена на устройстве")
		} else {
			offlineJSON(w, 200, b.Record.withSeriesGroup())
		}
		return true
	}
	if saved && (b.Record.DeviceBook || b.Pending) && path == "/api/v1/books/"+id {
		offlineJSON(w, 200, b.Record.withSeriesGroup())
		return true
	}
	if saved && b.Record.DeviceBook {
		return s.serveOffline(w, r)
	}
	return false
}

func (s *readerSession) serveOffline(w http.ResponseWriter, r *http.Request) bool {
	l := s.local
	if l == nil {
		return false
	}
	if s.deviceShelves(w, r) {
		return true
	}
	path, id := r.URL.Path, r.PathValue("id")
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		switch path {
		case "/api/v1/health":
			offlineJSON(w, 200, map[string]any{"version": "local", "ready": true})
			return true
		case "/api/v1/books", "/api/v1/reading/continue":
			s.listLocal(w, r, path == "/api/v1/reading/continue")
			return true
		case "/api/v1/stats":
			items := l.localBooks(url.Values{}, false)
			stats := map[string]int{"books": len(items), "reading": 0, "finished": 0, "favorites": 0, "notes": 0, "collections": 0, "sources": 0, "missing": 0, "unverified": 0, "deleted": 0}
			for _, item := range items {
				if item.State.Status == "reading" || item.State.Status == "finished" {
					stats[item.State.Status]++
				}
				if item.State.Favorite {
					stats["favorites"]++
				}
			}
			l.mu.Lock()
			for _, item := range l.books {
				stats["notes"] += len(localAnnotations(item))
			}
			for id := range l.shelves {
				if shelf, ok := l.shelf(id); ok && !shelf.Deleted {
					stats["collections"]++
				}
			}
			l.mu.Unlock()
			offlineJSON(w, 200, stats)
			return true
		case "/api/v1/facets":
			s.localFacets(w)
			return true
		case "/api/v1/annotations", "/api/v1/annotations/export":
			s.listLocalNotes(w, r, "")
			return true
		case "/api/v1/authors", "/api/v1/series":
			s.localDirectory(w, r, path == "/api/v1/series")
			return true
		case "/api/v1/series/order":
			s.localSeriesOrder(w, r)
			return true
		case "/api/v1/sources":
			offlineJSON(w, 200, map[string]any{"items": l.offlineOPDSSources(), "offline": true})
			return true
		case "/api/v1/jobs":
			offlineJSON(w, 200, emptyOfflinePage())
			return true
		case "/api/v1/text-index", "/api/v1/text-search":
			offlineJSON(w, 200, emptyOfflinePage())
			return true
		}
		if id != "" {
			item, ok := l.get(id)
			prefix := "/api/v1/books/" + id
			if !ok {
				offlineError(w, 404, "not_found", "Книга ещё не сохранена на устройстве")
				return true
			}
			switch path {
			case prefix:
				offlineJSON(w, 200, item.Record.withSeriesGroup())
				return true
			case prefix + "/cover":
				s.serveLocalCover(w, r, item)
				return true
			case prefix + "/download":
				if path := l.localPath(item); path != "" {
					w.Header().Set("Content-Type", "application/octet-stream")
					http.ServeFile(w, r, path)
				} else {
					http.NotFound(w, r)
				}
				return true
			case prefix + "/annotations":
				s.listLocalNotes(w, r, id)
				return true
			case prefix + "/series/next":
				offlineJSON(w, 200, map[string]*localRecord{"next": l.nextLocalSeries(item.Record)})
				return true
			case prefix + "/copies":
				offlineJSON(w, 200, emptyOfflinePage())
				return true
			case prefix + "/excerpt":
				var excerpt string
				if path := l.localPath(item); path != "" {
					_ = l.reader.InspectWithTextEncoding(r.Context(), source.Locator{Path: path}, item.Record.Format, item.Record.TextEncoding, func(doc *book.Document) error {
						var err error
						excerpt, err = reader.Excerpt(r.Context(), doc, 800)
						return err
					})
				}
				offlineJSON(w, 200, map[string]string{"text": excerpt})
				return true
			}
		}
	}
	offlineError(w, 503, "offline", "Это действие доступно после подключения к серверу")
	return true
}

func emptyOfflinePage() map[string]any {
	return map[string]any{"items": []any{}, "total": 0, "limit": 1, "offset": 0}
}

func (s *readerSession) listLocal(w http.ResponseWriter, r *http.Request, continued bool) {
	query := r.URL.Query()
	l := s.local
	l.mu.Lock()
	items, shelf := l.localBooksLocked(r.Context(), query, continued)
	var removed []string
	shelfBooks := query.Get("collection_id") != "" && query.Get("search_scope") == "device"
	if shelfBooks && shelf.Collection.Query == "" {
		for id, added := range shelf.Changes {
			if !added {
				removed = append(removed, id)
				if remote := l.books[id].RemoteID; remote != "" {
					removed = append(removed, remote)
				}
			}
		}
	}
	l.mu.Unlock()
	if r.Context().Err() != nil {
		return
	}
	limit, offset := boundedInt(query.Get("limit"), 60, 1, 200), boundedInt(query.Get("offset"), 0, 0, 1_000_000)
	start, end := min(offset, len(items)), min(offset+limit, len(items))
	page := map[string]any{"items": items[start:end], "total": len(items), "limit": limit, "offset": offset}
	if len(removed) != 0 {
		page["removed_members"] = removed
	}
	if shelfBooks {
		ids := make([]string, 0, len(items))
		for _, item := range items {
			id := item.SearchRemoteID
			if id == "" {
				id = item.ID
			}
			ids = append(ids, id)
		}
		page["on_device_ids"] = ids
	}
	offlineJSON(w, 200, page)
}

func boundedInt(value string, fallback, low, high int) int {
	n, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return min(max(n, low), high)
}

func (l *localLibrary) localBooks(query url.Values, continued bool) []localRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	items, _ := l.localBooksLocked(context.Background(), query, continued)
	return items
}

func (l *localLibrary) localBooksLocked(ctx context.Context, query url.Values, continued bool) ([]localRecord, shelfSnapshot) {
	items := []localRecord{}
	var shelf shelfSnapshot
	var rule *localRule
	if id := query.Get("collection_id"); id != "" {
		var ok bool
		shelf, ok = l.shelf(id)
		if !ok || shelf.Deleted {
			return items, shelfSnapshot{}
		}
		if shelf.Collection.Query != "" {
			conditions, err := url.ParseQuery(strings.TrimPrefix(shelf.Collection.Query, "?"))
			if err != nil {
				return items, shelfSnapshot{}
			}
			if memberID := conditions.Get("collection_id"); memberID != "" {
				shelf, ok = l.shelf(memberID)
				if !ok || shelf.Deleted || shelf.Collection.Query != "" {
					return items, shelfSnapshot{}
				}
			}
			for key, value := range query {
				conditions[key] = value
			}
			query = conditions
		}
	}
	if raw := query.Get("rules"); raw != "" {
		if len(raw) > 4096 || json.Unmarshal([]byte(raw), &rule) != nil || rule == nil {
			return items, shelfSnapshot{}
		}
	}
	issue, issueSearch := book.ParseComicIssueSearch(query.Get("q"))
	aliasKey := book.ComicSeriesNameKey(query.Get("q"))
	words := strings.Fields(strings.ToLower(query.Get("q")))
	metadataSearch := book.NewMetadataSearch(query.Get("q"))
	ranks := map[string]int{}
	entryMatches := func(key, value string) bool { return len(query[key]) == 0 || slices.Contains(query[key], value) }
	aliases := map[string]struct{}{}
	for _, item := range l.books {
		if item.RemoteID != "" && l.localPath(item) != "" {
			aliases[item.RemoteID] = struct{}{}
		}
	}
	confirmedImports := map[string]int{}
	for _, b := range l.books {
		if ctx.Err() != nil {
			return nil, shelfSnapshot{}
		}
		r := b.Record
		if rule != nil && !rule.matches(b, 1) || r.IndexDeleted && query.Get("include_deleted") != "true" {
			continue
		}
		if shelf.Collection.ID != "" && shelf.Collection.Query == "" && !shelf.includesBook(b) {
			continue
		}
		if _, duplicate := aliases[r.ID]; duplicate {
			continue
		}
		group := localSeriesGroup(r)
		if l.localPath(b) == "" || continued && r.State.Status != "reading" ||
			!entryMatches("language", r.Metadata.Language) || !entryMatches("format", r.Format) || !entryMatches("status", r.State.Status) ||
			!entryMatches("series", r.Metadata.Series) || !entryMatches("series_language", r.Metadata.Language) ||
			!entryMatches("series_author", leadLocalAuthor(r.Metadata)) || !entryMatches("series_group", group) ||
			!entryMatches("source_id", r.SourceID) || !entryMatches("favorite", strconv.FormatBool(r.State.Favorite)) {
			continue
		}
		if len(query["author"]) > 0 && !slices.ContainsFunc(r.Metadata.Authors, func(author string) bool { return entryMatches("author", author) }) {
			continue
		}
		if len(query["genre"]) > 0 && !slices.ContainsFunc(r.Metadata.Genres, func(genre string) bool { return slices.Contains(query["genre"], genre) }) {
			continue
		}
		if issueSearch {
			if !format.IsComic(r.Format) || !issue.Matches(r.Metadata, r.SeriesAliases...) {
				continue
			}
		} else if len(words) > 0 {
			rank := metadataSearch.Rank(r.Metadata)
			if r.matchesSeriesAlias(aliasKey) {
				rank = max(rank, 2)
			}
			if rank == 0 {
				value := strings.ToLower(r.Metadata.Title + " " + strings.Join(r.Metadata.Authors, " ") + " " + r.Metadata.Series)
				if slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(value, word) }) {
					continue
				}
			}
			ranks[r.ID] = rank
		}
		if query.Get("search_scope") == "device" {
			r.SearchRemoteID = b.RemoteID
		}
		if group != "books" {
			r.SeriesGroup = group
		}
		if r.DeviceBook && b.RemoteID != "" && b.ImportTarget == l.profileKey {
			if index, found := confirmedImports[b.RemoteID]; found {
				if preferredLocalCopy(r, items[index]) {
					items[index] = r
				}
				continue
			}
			confirmedImports[b.RemoteID] = len(items)
		}
		items = append(items, r)
	}
	sortOrder := query.Get("sort")
	slices.SortStableFunc(items, func(a, b localRecord) int {
		if first, second := ranks[a.ID], ranks[b.ID]; first != second {
			return second - first
		}
		if !continued && sortOrder == "series" {
			if query.Get("series") != "" {
				if group := query.Get("series_group"); group != "" && group != "books" {
					return compareLocalIssue(a, b)
				}
				return compareLocalVolume(a, b)
			}
			return compareLocalSeries(a, b)
		}
		if continued || sortOrder == "progress" {
			if a.State.UpdatedAt > b.State.UpdatedAt {
				return -1
			}
			if a.State.UpdatedAt < b.State.UpdatedAt {
				return 1
			}
		}
		if sortOrder == "author" {
			if result := strings.Compare(strings.ToLower(strings.Join(a.Metadata.Authors, " ")), strings.ToLower(strings.Join(b.Metadata.Authors, " "))); result != 0 {
				return result
			}
		}
		if (sortOrder == "" || sortOrder == "added") && a.AddedAt != b.AddedAt {
			if a.AddedAt > b.AddedAt {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Metadata.Title), strings.ToLower(b.Metadata.Title))
	})
	return items, shelf
}

func (s *readerSession) localFacets(w http.ResponseWriter) {
	type facet struct {
		Value string `json:"value"`
		Label string `json:"label"`
		Count int    `json:"count"`
	}
	counts := map[string]map[string]int{"languages": {}, "formats": {}, "genres": {}, "statuses": {}, "sources": {}}
	items := s.local.localBooks(url.Values{}, false)
	for _, record := range items {
		counts["languages"][record.Metadata.Language]++
		counts["formats"][record.Format]++
		counts["statuses"][record.State.Status]++
		for _, genre := range record.Metadata.Genres {
			counts["genres"][genre]++
		}
	}
	out := map[string]any{"total": len(items), "offline": true}
	library := s.local.preferences.Snapshot().Library
	for name, values := range counts {
		facets := []facet{}
		for value, count := range values {
			if value != "" {
				label := value
				if name == "genres" {
					label = library.GenreLabel(value)
				}
				facets = append(facets, facet{value, label, count})
			}
		}
		out[name] = facets
	}
	offlineJSON(w, 200, out)
}

func (s *readerSession) openLocal(w http.ResponseWriter, r *http.Request, id string) (handled, remoteAudio bool) {
	l := s.local
	localOnly := r.URL.Query().Get("device") == "true"
	var b localBook
	var err error
	if localOnly {
		var saved bool
		b, saved = l.get(id)
		if !saved || l.localPath(b) == "" {
			offlineError(w, http.StatusNotFound, "book_not_local", "Книга ещё не сохранена на устройстве")
			return true, false
		}
	} else {
		b, err = s.obtainBook(r.Context(), id, nil)
	}
	if err != nil {
		if s.online.Load() && validBookID(id) {
			return false, errors.Is(err, errOpenRemoteAudiobook)
		}
		offlineError(w, 503, "offline_book", err.Error())
		return true, false
	}
	var opened *reader.Session
	if format.IsAudio(b.Record.Format) {
		opened, err = l.reader.OpenLocalAudio(r.Context(), l.localPath(b), b.Record.Format)
	} else {
		opened, err = l.reader.OpenWithTextEncoding(r.Context(), source.Locator{Path: l.localPath(b)}, b.Record.Format, b.Record.TextEncoding)
	}
	if err != nil {
		if !localOnly && s.online.Load() && !b.Record.DeviceBook {
			return false, format.IsAudio(b.Record.Format)
		}
		offlineError(w, 400, "invalid_book", err.Error())
		return true, false
	}
	doc := opened.Document
	l.mu.Lock()
	b = l.books[id]
	if b.Record.State.Status == "unread" || b.Record.State.Status == "" {
		b.Record.State.Status = "reading"
		b.Record.State.UpdatedAt = time.Now().UnixMilli()
		b.Pending = !b.Record.DeviceBook || b.ImportName != ""
		err = l.setLocked(id, b)
	}
	l.mu.Unlock()
	if err != nil {
		l.reader.CloseSession(opened.ID)
		offlineError(w, 500, "storage", "Не удалось записать состояние чтения")
		return true, false
	}
	s.wakeOffline()
	position, _ := reader.Restore(doc, b.Record.State.Position)
	toc := doc.TOC
	capabilities := doc.Capabilities
	nativePDF, pdf := opened.Handler.(*pdfandroid.Handler)
	localText := pdf && nativePDF.SupportsLocalText(r.Context()) || doc.Format == "djvu" && capabilities.Text
	capabilities.Text = capabilities.Text || localText
	pairedPDF := doc.Format == "pdf" && s.pair.origin != nil && validBookID(b.remoteID()) &&
		(!b.Record.DeviceBook || b.ImportTarget == l.profileKey)
	if doc.Capabilities.Text && !doc.Capabilities.FixedLayout || pairedPDF {
		l.rememberRemoteReader(opened.ID, id, doc.ContentID, doc.Format == "pdf" && b.Record.DeviceBook)
	}
	if !localOnly && doc.Format == "pdf" && !b.Record.DeviceBook {
		if upstream := s.remoteReader(r.Context(), opened.ID, false); upstream.ID != "" && upstream.Capabilities.Text {
			capabilities.Text = true
			if len(upstream.TOC) > 0 {
				toc = upstream.TOC
				capabilities.TOC = true
			}
		}
	}
	if toc == nil {
		toc = []book.TOCEntry{}
	}
	result := map[string]any{"id": opened.ID, "book_id": id, "content_id": doc.ContentID, "metadata": b.Record.Metadata,
		"format": doc.Format, "capabilities": capabilities, "chapter_count": len(doc.Chapters), "toc": toc, "pages": doc.Pages,
		"warnings": doc.Warnings, "resolved_encoding": doc.ResolvedEncoding, "position": position, "local_text": localText || doc.Format == "epub" && doc.Capabilities.FixedLayout && doc.Capabilities.Text,
		"pdf_ink": doc.Format == "pdf"}
	if doc.Audio != nil {
		result["audio"], result["chapter_count"] = doc.Audio, len(doc.Audio.Chapters)
	}
	offlineJSON(w, 200, result)
	return true, false
}

func (s *readerSession) readLocal(w http.ResponseWriter, r *http.Request) {
	l := s.local
	id := r.PathValue("session")
	if r.Method == http.MethodDelete {
		s.stopNativeReader(id)
		l.reader.CloseSession(id)
		s.closeRemoteReader(r.Context(), id)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	opened, err := l.reader.Get(id)
	if err != nil {
		offlineError(w, 404, "not_found", err.Error())
		return
	}
	path := r.URL.Path
	nativePDF, pdf := opened.Handler.(*pdfandroid.Handler)
	ocrRoute := r.Pattern == "GET /api/v1/reader/{session}/search" || r.Pattern == "GET /api/v1/reader/{session}/pages/{page}/text"
	wantsText := r.PathValue("index") != "" || ocrRoute
	if opened.Document.Format == "pdf" && ocrRoute && r.URL.Query().Get("ocr") == "true" && s.readRemotePDF(w, r, id, true, nil) {
		return
	}
	localText := wantsText && pdf && nativePDF.SupportsLocalText(r.Context())
	if !localText && opened.Document.Format == "pdf" && wantsText && s.readRemotePDF(w, r, id, false, nil) {
		return
	}
	switch {
	case r.Pattern == audioTrackRoute:
		index, err := strconv.Atoi(r.PathValue("track"))
		if err == nil && index >= 0 {
			err = l.reader.WithAudioTrack(r.Context(), id, index, func(mime string, track *io.SectionReader) {
				w.Header().Set("Content-Type", mime)
				http.ServeContent(w, r, "", time.Time{}, track)
			})
			if err == nil {
				return
			}
		}
	case r.PathValue("index") != "":
		index, err := strconv.Atoi(r.PathValue("index"))
		if err == nil && index >= 0 && index < len(opened.Document.Chapters) {
			if localText {
				page, err := nativePDF.ExtractPageText(r.Context(), opened.Path, index+1)
				if err != nil {
					offlineError(w, 422, "pdf_text", err.Error())
					return
				}
				offlineJSON(w, 200, pdfTextChapter(page))
				return
			}
			offlineJSON(w, 200, opened.Document.Chapters[index])
			return
		}
	case r.PathValue("resource") != "":
		if item, ok := opened.Document.Resources[r.PathValue("resource")]; ok {
			w.Header().Set("Content-Type", item.MIME)
			_, _ = w.Write(item.Data)
			return
		}
	case r.PathValue("page") != "":
		page, err := strconv.Atoi(r.PathValue("page"))
		if err != nil || page < 1 || page > opened.Document.Pages {
			break
		}
		if strings.HasSuffix(path, "/text") {
			value, err := l.reader.PageText(r.Context(), id, page)
			if err == nil {
				offlineJSON(w, 200, value)
				return
			}
			break
		}
		data, mime, err := l.reader.RenderPage(r.Context(), id, page, boundedInt(r.URL.Query().Get("dpi"), 120, 36, 240))
		if err == nil {
			w.Header().Set("Content-Type", mime)
			_, _ = w.Write(data)
			return
		}
	case strings.HasSuffix(path, "/search"):
		limit := boundedInt(r.URL.Query().Get("limit"), 100, 1, 100)
		if localText {
			items, total, err := searchLocalPDF(r.Context(), nativePDF, opened.Path, opened.Document.Pages, r.URL.Query().Get("q"), limit)
			if err != nil {
				offlineError(w, 422, "pdf_text", err.Error())
				return
			}
			offlineJSON(w, 200, map[string]any{"items": items, "total": total})
			return
		}
		items, total, err := reader.Search(r.Context(), opened.Document, r.URL.Query().Get("q"), limit)
		if err == nil {
			offlineJSON(w, 200, map[string]any{"items": items, "total": total})
			return
		}
	case r.Pattern == "POST /api/v1/reader/{session}/locate":
		var pos book.Position
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody)).Decode(&pos) == nil {
			location, err := reader.LocateAnnotation(r.Context(), opened.Document, pos)
			if err == nil {
				if opened.Document.Format == "pdf" && !pos.HasPDFGeometry() && s.online.Load() && validRawContentID(pos.ContentID) && pos.ContentID == opened.Document.ContentID {
					needsOCR := location.Status == "unresolved"
					if location.Status == "exact" && strings.TrimSpace(pos.Quote) != "" && len(opened.Document.Chapters[pos.Chapter].Blocks) == 0 {
						// Пустая глава принимает нулевое смещение, не подтверждая цитату на странице.
						layer, err := l.reader.PageText(r.Context(), id, pos.Chapter+1)
						needsOCR = err == nil && len(layer.Words) == 0
					}
					if needsOCR && s.readRemotePDF(w, r, id, true, &pos) {
						return
					}
				}
				offlineJSON(w, 200, location)
				return
			}
		}
	}
	offlineError(w, 404, "not_found", "Ресурс книги недоступен")
}
