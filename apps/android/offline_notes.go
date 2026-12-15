package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"libreshelf/book"
	"libreshelf/web"
)

type localAnnotation struct {
	ID        string           `json:"id"`
	BookID    string           `json:"book_id"`
	BookTitle string           `json:"book_title"`
	Kind      string           `json:"kind"`
	Title     string           `json:"title"`
	Text      string           `json:"text"`
	Color     string           `json:"color"`
	Tags      []string         `json:"tags,omitempty"`
	Review    *book.ReviewCard `json:"review,omitempty"`
	Position  book.Position    `json:"position"`
	CreatedAt int64            `json:"created_at"`
	UpdatedAt int64            `json:"updated_at"`
}

type localNoteChange struct {
	Base     int64            `json:"base"`
	Revision int64            `json:"revision"`
	Delete   bool             `json:"delete,omitempty"`
	Conflict bool             `json:"conflict,omitempty"`
	Server   *localAnnotation `json:"server,omitempty"`
}

type annotationPage struct {
	Items      []localAnnotation `json:"items"`
	PendingIDs []string          `json:"pending_ids,omitempty"`
}

func localAnnotations(b localBook) []localAnnotation {
	var page annotationPage
	_ = json.Unmarshal(b.Notes, &page)
	return page.Items
}

func annotationIndex(items []localAnnotation, id string) int {
	return slices.IndexFunc(items, func(item localAnnotation) bool { return item.ID == id })
}

func localReviewCards(b localBook) map[string]*book.ReviewCard {
	cards := make(map[string]*book.ReviewCard)
	for _, note := range localAnnotations(b) {
		if note.Review != nil {
			cards[note.ID] = note.Review
		}
	}
	return cards
}

func (s *readerSession) deviceNotes(w http.ResponseWriter, r *http.Request) bool {
	path, id := r.URL.Path, r.PathValue("id")
	if id == "" {
		return false
	}
	if path == "/api/v1/books/"+id+"/annotations" {
		item, cached := s.local.get(id)
		if !cached {
			return false
		}
		if r.Method == http.MethodPost {
			return s.changeLocalNote(w, r, id, "")
		}
		pending, online := s.local.hasPendingNoteChanges(id), s.online.Load()
		if item.Record.DeviceBook || pending || !online {
			if item.AnchorEquivalence != nil && !pending && online {
				s.saveBookNotes(r.Context(), item.remoteID())
			}
			s.listLocalNotes(w, r, id)
			return true
		}
		return false
	}
	if strings.HasPrefix(path, "/api/v1/annotations/") {
		if r.Method == http.MethodGet {
			return s.readLocalNote(w, r, id)
		}
		return s.changeLocalNote(w, r, "", id)
	}
	return false
}

func (s *readerSession) readLocalNote(w http.ResponseWriter, r *http.Request, id string) bool {
	l := s.local
	online := s.online.Load()
	l.mu.Lock()
	defer l.mu.Unlock()
	if validBookID(id) {
		var selected localBook
		var note localAnnotation
		var selectedPending bool
		for _, item := range l.books {
			if r.Context().Err() != nil {
				return false
			}
			change, pending := item.NoteChanges[id]
			if change.Delete {
				offlineError(w, http.StatusNotFound, "not_found", "Заметка недоступна в текущем профиле")
				return true
			}
			if online && item.remoteID() != "" && !pending {
				continue
			}
			notes := localAnnotations(item)
			if index := annotationIndex(notes, id); index >= 0 && (selected.Record.ID == "" ||
				pending && !selectedPending || pending == selectedPending && preferredLocalCopy(item.Record, selected.Record)) {
				selected, note, selectedPending = item, notes[index], pending
			}
		}
		if selected.Record.ID != "" {
			if r.URL.Query().Get("format") == "markdown" {
				w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
				_, _ = io.WriteString(w, localAnnotationMarkdown(r, note, selected.Record).String())
			} else {
				offlineJSON(w, http.StatusOK, note)
			}
			return true
		}
		if online {
			return false
		}
	}
	offlineError(w, http.StatusNotFound, "not_found", "Заметка недоступна в текущем профиле")
	return true
}

var errNotesChanged = errors.New("Заметки изменились во время загрузки")

func (l *localLibrary) currentNotesRevision() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.notesRevision
}

func (b localBook) localNote(note localAnnotation) localAnnotation {
	note.BookID, note.Position = b.Record.ID, b.localAnchor(note.Position)
	return note
}

func (l *localLibrary) storeCachedNote(b localBook, id string, note *localAnnotation) error {
	items := localAnnotations(b)
	index := annotationIndex(items, id)
	if note == nil {
		if index < 0 {
			return nil
		}
		items = slices.Delete(items, index, index+1)
	} else if index >= 0 {
		updated := b.localNote(*note)
		if updated.Review == nil {
			updated.Review = items[index].Review
		}
		items[index] = updated
	} else if len(items) < 10000 {
		items = append(items, b.localNote(*note))
	} else {
		return nil
	}
	data, _ := json.Marshal(annotationPage{Items: items})
	if len(data) > 8<<20 {
		// Если новая версия не помещается, прежняя больше не является свежим кешем.
		if index < 0 {
			return nil
		}
		data, _ = json.Marshal(annotationPage{Items: slices.Delete(items, index, index+1)})
	}
	b.Notes = data
	return l.setLocked(b.Record.ID, b)
}

// updateEquivalentNote применяет ответ сервера только к локальным копиям текущего профиля.
func (l *localLibrary) updateEquivalentNote(id string, serverNote *localAnnotation, revision uint64) (localAnnotation, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.notesRevision != revision {
		return localAnnotation{}, false, errNotesChanged
	}
	if serverNote == nil {
		l.notesRevision++
	}
	var best localBook
	for _, b := range l.books {
		if b.AnchorEquivalence == nil || b.ImportTarget != l.profileKey ||
			(serverNote != nil && b.RemoteID != serverNote.BookID) {
			continue
		}
		if _, pending := b.NoteChanges[id]; pending {
			continue
		}
		if serverNote != nil && l.localPath(b) != "" && (best.Record.ID == "" || preferredLocalCopy(b.Record, best.Record)) {
			best = b
		}
		_ = l.storeCachedNote(b, id, serverNote)
	}
	if serverNote != nil && best.Record.ID != "" {
		return best.localNote(*serverNote), true, nil
	}
	return localAnnotation{}, false, nil
}

func (l *localLibrary) hasPendingNoteChanges(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.pendingNoteChangesLocked(id)) != 0
}

func (l *localLibrary) pendingNoteChangesLocked(id string) map[string]localNoteChange {
	pending := map[string]localNoteChange{}
	remoteID := ""
	if selected, found := l.books[id]; found && (!selected.Record.DeviceBook || selected.ImportTarget == l.profileKey) {
		remoteID = selected.remoteID()
	}
	// Правка может ожидать отправки на другой локальной копии той же книги.
	for key, b := range l.books {
		if id != "" && id != key && (remoteID == "" || b.remoteID() != remoteID ||
			b.Record.DeviceBook && b.ImportTarget != l.profileKey) {
			continue
		}
		for noteID, change := range b.NoteChanges {
			if previous, ok := pending[noteID]; !ok || change.Revision > previous.Revision {
				pending[noteID] = change
			}
		}
	}
	return pending
}

func (s *readerSession) listLocalNotes(w http.ResponseWriter, r *http.Request, id string) {
	l := s.local
	l.mu.Lock()
	defer l.mu.Unlock()
	query := r.URL.Query()
	if id == "" {
		id = query.Get("book_id")
	}
	kind, term, tag := query.Get("kind"), strings.ToLower(query.Get("q")), strings.TrimSpace(query.Get("tag"))
	cards := query.Get("cards") == "true" || query.Get("format") == "tsv"
	var pending map[string]localNoteChange
	if query.Get("notes_scope") == "device" || id != "" {
		pending = l.pendingNoteChangesLocked(id)
	}
	items := []localAnnotation{}
	for key, b := range l.books {
		if id != "" && id != key {
			continue
		}
		for _, note := range localAnnotations(b) {
			if cards && note.Review == nil {
				continue
			}
			if change, ok := pending[note.ID]; ok && (change.Delete || note.UpdatedAt != change.Revision) {
				continue
			}
			if (kind == "" || note.Kind == kind) && (tag == "" || slices.ContainsFunc(note.Tags, func(value string) bool { return strings.EqualFold(tag, value) })) &&
				strings.Contains(strings.ToLower(note.Title+" "+note.Text+" "+note.BookTitle+" "+strings.Join(note.Tags, " ")), term) {
				items = append(items, note)
			}
		}
	}
	slices.SortFunc(items, func(a, b localAnnotation) int { return cmp.Compare(b.UpdatedAt, a.UpdatedAt) })
	if r.URL.Path == "/api/v1/annotations/export" {
		switch query.Get("format") {
		case "tsv":
			w.Header().Set("Content-Disposition", `attachment; filename="foliowake-cards.tsv"`)
			w.Header().Set("Content-Type", "text/tab-separated-values; charset=utf-8")
			if _, err := io.WriteString(w, web.ReviewTSVHeader); err != nil {
				return
			}
			seen := map[string]bool{}
			for _, note := range items {
				if seen[note.ID] {
					continue
				}
				seen[note.ID] = true
				if err := web.WriteReviewTSV(w, note.Review, note.Tags, web.ExportAnnotationLink(r, note.ID)); err != nil {
					return
				}
			}
			return
		case "json":
			w.Header().Set("Content-Disposition", `attachment; filename="libreshelf-notes.json"`)
			offlineJSON(w, 200, items)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="libreshelf-notes.md"`)
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		_, _ = io.WriteString(w, "# Заметки LibreShelf\n\n")
		for _, note := range items {
			_, _ = io.WriteString(w, localAnnotationMarkdown(r, note, l.books[note.BookID].Record).String())
		}
		return
	}
	offlineJSON(w, 200, annotationPage{Items: items, PendingIDs: slices.Sorted(maps.Keys(pending))})
}

func localAnnotationMarkdown(r *http.Request, a localAnnotation, record localRecord) web.AnnotationMarkdown {
	return web.AnnotationMarkdown{
		Title: a.Title, BookTitle: cmp.Or(record.Metadata.Title, a.BookTitle), Format: record.Format, Text: a.Text,
		Author: strings.Join(record.Metadata.Authors, ", "), Position: a.Position, Tags: a.Tags,
		Link: web.ExportAnnotationLink(r, a.ID),
	}
}

func (s *readerSession) changeLocalNote(w http.ResponseWriter, r *http.Request, bookID, noteID string) bool {
	l := s.local
	l.mu.Lock()
	defer l.mu.Unlock()
	var item localBook
	var index = -1
	var items []localAnnotation
	if bookID != "" {
		item = l.books[bookID]
		items = localAnnotations(item)
	} else {
		for id, saved := range l.books {
			notes := localAnnotations(saved)
			if at := annotationIndex(notes, noteID); at >= 0 && (index < 0 || notes[at].UpdatedAt > items[index].UpdatedAt) {
				bookID, item, items, index = id, saved, notes, at
			}
		}
	}
	if bookID == "" || item.Record.ID == "" {
		return false
	}
	if len(items) >= 10000 && index == -1 {
		offlineError(w, 400, "invalid_request", "Достигнут предел количества заметок книги")
		return true
	}
	positionOnly := strings.HasSuffix(r.URL.Path, "/position")
	var positionBody json.RawMessage
	if positionOnly {
		var incoming book.Position
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody))
		if decoder.Decode(&positionBody) != nil || json.Unmarshal(positionBody, &incoming) != nil {
			offlineError(w, 400, "invalid_request", "Некорректные сведения заметки")
			return true
		}
		for id, saved := range l.books {
			pair := saved.AnchorEquivalence
			if pair == nil || saved.ImportTarget != l.profileKey || saved.RemoteID != item.remoteID() ||
				incoming.ContentID != pair.UploadedContentID {
				continue
			}
			candidate := localAnnotations(saved)
			if at := annotationIndex(candidate, noteID); at >= 0 {
				bookID, item, items, index = id, saved, candidate, at
				break
			}
		}
		if target := item.remoteID(); validBookID(target) {
			for id, sibling := range l.books {
				_, pending := sibling.NoteChanges[noteID]
				if pending && id != bookID && sibling.remoteID() == target &&
					(item.AnchorEquivalence != nil || sibling.AnchorEquivalence != nil) {
					offlineError(w, 409, "note_conflict", "Сначала синхронизируйте правку заметки в другой копии книги")
					return true
				}
			}
		}
	}
	now := time.Now().UnixMilli()
	var original localAnnotation
	if index >= 0 {
		original = items[index]
	} else {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			offlineError(w, 500, "storage", "Не удалось создать идентификатор заметки")
			return true
		}
		noteID = hex.EncodeToString(random[:])
	}
	change, pending := item.NoteChanges[noteID]
	if !pending {
		change.Base = original.UpdatedAt
	}
	change.Revision = max(max(change.Revision, original.UpdatedAt)+1, now)
	change.Delete = r.Method == http.MethodDelete
	note := original
	if change.Delete {
		items = slices.Delete(items, index, index+1)
	} else {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody))
		var err error
		if positionOnly {
			err = json.Unmarshal(positionBody, &note.Position)
			note.Position = item.localAnchor(note.Position)
			if original.Position.HasPDFGeometry() || note.Position.HasPDFGeometry() {
				offlineError(w, 400, "invalid_request", "Пометку PDF нельзя перенести как текстовую привязку")
				return true
			}
		} else {
			patch := struct {
				localAnnotation
				Base *int64 `json:"updated_at_base"`
			}{localAnnotation: note}
			var body json.RawMessage
			err = decoder.Decode(&body)
			if err == nil {
				err = json.Unmarshal(body, &patch)
			}
			if err == nil && patch.Base != nil && *patch.Base != original.UpdatedAt {
				target := item.remoteID()
				_, queued := l.pendingNoteChangesLocked(bookID)[noteID]
				if r.Method == http.MethodPatch && patch.Review != nil && *patch.Base > original.UpdatedAt &&
					s.online.Load() && s.reviewCardsRemote.Load() && !queued && validBookID(target) &&
					(!item.Record.DeviceBook || item.ImportTarget == l.profileKey) {
					// Редактор мог прочитать с сервера более свежую версию, чем скачанная копия.
					revision := l.notesRevision
					l.mu.Unlock()
					var remote localAnnotation
					fetchErr := s.fetchJSON(r.Context(), "/api/v1/annotations/"+noteID, "", &remote)
					l.mu.Lock()
					current, exists := l.books[bookID]
					if fetchErr == nil && remote.ID == noteID && remote.BookID == target && remote.UpdatedAt == *patch.Base &&
						revision == l.notesRevision && exists && current.remoteID() == target &&
						(!current.Record.DeviceBook || current.ImportTarget == l.profileKey) {
						currentItems := localAnnotations(current)
						if at := annotationIndex(currentItems, noteID); at >= 0 && currentItems[at].UpdatedAt <= remote.UpdatedAt {
							item, items, index = current, currentItems, at
							original = current.localNote(remote)
							change.Base = remote.UpdatedAt
							change.Revision = max(remote.UpdatedAt+1, time.Now().UnixMilli())
							patch.localAnnotation = original
							err = json.Unmarshal(body, &patch)
						}
					}
				}
				if *patch.Base != original.UpdatedAt {
					offlineError(w, http.StatusConflict, "annotation_conflict", "Заметка уже изменена в другом сеансе")
					return true
				}
			}
			note = patch.localAnnotation
			if original.Position.HasPDFGeometry() && !note.Position.HasPDFGeometry() {
				note.Position = original.Position
			}
		}
		if err != nil || !validateLocalNote(&note, item.Record.Format) {
			offlineError(w, 400, "invalid_request", "Некорректные сведения заметки")
			return true
		}
		note.ID, note.BookID, note.BookTitle = noteID, bookID, item.Record.Metadata.Title
		note.CreatedAt, note.UpdatedAt = original.CreatedAt, change.Revision
		if index < 0 {
			note.CreatedAt = now
			items = append(items, note)
		} else {
			items[index] = note
		}
	}
	if !item.Record.DeviceBook || item.ImportName != "" {
		item.NoteChanges = maps.Clone(item.NoteChanges)
		if item.NoteChanges == nil {
			item.NoteChanges = map[string]localNoteChange{}
		}
		item.NoteChanges[noteID] = change
	}
	item.Notes, _ = json.Marshal(annotationPage{Items: items})
	if len(item.Notes) > 8<<20 {
		offlineError(w, 400, "invalid_request", "Достигнут предел размера заметок книги")
		return true
	}
	if err := l.setLocked(bookID, item); err != nil {
		offlineError(w, 500, "storage", "Не удалось записать заметку на устройстве")
		return true
	}
	l.notesRevision++
	s.wakeOffline()
	if change.Delete || positionOnly {
		offlineJSON(w, 200, map[string]bool{"ok": true})
	} else {
		offlineJSON(w, 200, note)
	}
	return true
}

func validateLocalNote(note *localAnnotation, format string) bool {
	if !note.Review.Valid() || !slices.Contains([]string{"bookmark", "note", "highlight"}, note.Kind) || len(note.Title) > 4096 || len(note.Text) > 1<<20 || len(note.Tags) > 16 || len(note.Color) > 64 {
		return false
	}
	p := note.Position
	if p.HasPDFGeometry() && (note.Kind != "note" || format != "pdf" || !p.ValidPDFGeometry()) {
		return false
	}
	if p.Chapter < 0 || p.Block < 0 || p.Offset < 0 || p.Page < 0 || p.Fraction < 0 || p.Fraction > 1 || len(p.Quote) > 8192 {
		return false
	}
	tags := make([]string, 0, len(note.Tags))
	for _, value := range note.Tags {
		value = strings.TrimSpace(value)
		if len([]rune(value)) > 48 || strings.ContainsRune(value, ',') || strings.ContainsFunc(value, unicode.IsControl) {
			return false
		}
		if value != "" && !slices.ContainsFunc(tags, func(tag string) bool { return strings.EqualFold(tag, value) }) {
			tags = append(tags, value)
		}
	}
	note.Tags = tags
	if note.Color == "" {
		note.Color = "blue"
	}
	return true
}

func (s *readerSession) syncLocalNotes() {
	type pair struct{ book, note string }
	l := s.local
	l.mu.Lock()
	var dirty []pair
	reviewRemote := s.reviewCardsRemote.Load()
	for id, b := range l.books {
		if b.remoteID() == "" || len(b.NoteChanges) == 0 {
			continue
		}
		var cards map[string]*book.ReviewCard
		if !reviewRemote {
			cards = localReviewCards(b)
		}
		for noteID, change := range b.NoteChanges {
			if !change.Conflict && len(dirty) < 50 && (change.Delete || cards[noteID] == nil) {
				dirty = append(dirty, pair{id, noteID})
			}
		}
	}
	l.mu.Unlock()
	for _, entry := range dirty {
		if s.ctx.Err() != nil || !s.online.Load() {
			return
		}
		s.syncLocalNote(entry.book, entry.note)
	}
}

func (s *readerSession) syncLocalNote(id, noteID string) {
	l := s.local
	b, exists := l.get(id)
	change, pending := b.NoteChanges[noteID]
	if !exists || !pending || change.Conflict {
		return
	}
	remoteID := b.remoteID()
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	items := localAnnotations(b)
	index := annotationIndex(items, noteID)
	method, path, query := http.MethodPatch, "/api/v1/annotations/"+noteID, ""
	var body io.Reader
	if change.Delete {
		method = http.MethodDelete
		if change.Base != 0 {
			query = "updated_at_base=" + strconv.FormatInt(change.Base, 10)
		}
	} else {
		if index < 0 {
			return
		}
		if change.Base == 0 {
			method, path = http.MethodPost, "/api/v1/books/"+remoteID+"/annotations"
		}
		note := items[index]
		if (note.Review != nil && !s.reviewCardsRemote.Load()) || (note.Position.Ink != "" && !s.pdfInk.Load()) {
			return
		}
		note.BookID, note.Position = remoteID, b.serverAnchor(note.Position)
		encoded, _ := json.Marshal(struct {
			localAnnotation
			Base int64 `json:"updated_at_base,omitempty"`
		}{note, change.Base})
		body = bytes.NewReader(encoded)
	}
	response, err := s.upstream(ctx, method, path, query, body)
	if err != nil {
		return
	}
	defer response.Body.Close()
	code := response.StatusCode
	var remote *localAnnotation
	if code == http.StatusConflict || code == http.StatusNotFound && !change.Delete {
		var page annotationPage
		if s.fetchJSON(ctx, "/api/v1/books/"+remoteID+"/annotations", "", &page) != nil {
			return
		}
		if at := annotationIndex(page.Items, noteID); at >= 0 {
			remote = &page.Items[at]
		}
		if change.Delete && remote == nil || !change.Delete && remote != nil && sameLocalNote(items[index], b.localNote(*remote)) {
			code = http.StatusOK
		} else {
			code = http.StatusConflict
		}
	} else if !change.Delete && code == http.StatusOK {
		remote = &localAnnotation{}
		if json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(remote) != nil || remote.ID != noteID || remote.BookID != remoteID {
			return
		}
		if change.Base == 0 && !sameLocalNote(items[index], b.localNote(*remote)) {
			code = http.StatusConflict
		}
	}
	if !change.Delete && items[index].Review != nil && (code == http.StatusOK || code == http.StatusNoContent) &&
		(remote == nil || remote.Review == nil) {
		return
	}
	if code != http.StatusOK && code != http.StatusNoContent && code != http.StatusConflict && !(code == http.StatusNotFound && change.Delete) {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	current := l.books[id]
	next, pending := current.NoteChanges[noteID]
	if !pending || next.Base != change.Base || next.Conflict || current.remoteID() != remoteID {
		return
	}
	current.NoteChanges = maps.Clone(current.NoteChanges)
	if code == http.StatusConflict {
		next.Conflict = true
		if remote != nil {
			projected := current.localNote(*remote)
			next.Server = &projected
		} else {
			next.Server = nil
		}
		current.NoteChanges[noteID] = next
	} else if next.Revision != change.Revision {
		if remote != nil {
			next.Base = remote.UpdatedAt
		} else {
			next.Base = 0
		}
		current.NoteChanges[noteID] = next
	} else {
		// Сохраняем ожидающую правку, пока обновление кеша всех копий не завершилось.
		if change.Delete || remote != nil {
			for copyID, cached := range l.books {
				if copyID == id || cached.remoteID() != remoteID ||
					(cached.Record.DeviceBook && cached.ImportTarget != l.profileKey) ||
					(cached.AnchorEquivalence == nil && current.AnchorEquivalence == nil) {
					continue
				}
				if _, pending := cached.NoteChanges[noteID]; pending {
					continue
				}
				if l.storeCachedNote(cached, noteID, remote) != nil {
					return
				}
			}
		}
		delete(current.NoteChanges, noteID)
		if remote != nil && !change.Delete {
			items = localAnnotations(current)
			if at := annotationIndex(items, noteID); at >= 0 {
				items[at] = current.localNote(*remote)
				current.Notes, _ = json.Marshal(annotationPage{Items: items})
			}
		}
	}
	if l.setLocked(id, current) == nil {
		l.notesRevision++
	}
}

func sameLocalNote(a, b localAnnotation) bool {
	return a.Kind == b.Kind && a.Title == b.Title && a.Text == b.Text && a.Color == b.Color && a.Position == b.Position && slices.Equal(a.Tags, b.Tags) &&
		(a.Review == b.Review || a.Review != nil && b.Review != nil && *a.Review == *b.Review)
}
