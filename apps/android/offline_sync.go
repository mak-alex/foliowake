package main

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"time"

	"libreshelf/book"
	"libreshelf/format"
)

const comicAliasBatchSize = 16

type localPatch struct {
	Position           *book.Position `json:"position,omitempty"`
	Base               *book.Position `json:"position_base,omitempty"`
	StateUpdatedAtBase *int64         `json:"state_updated_at_base,omitempty"`
	Status             *string        `json:"status,omitempty"`
	StatusBase         *string        `json:"status_base,omitempty"`
	Favorite           *bool          `json:"favorite,omitempty"`
	Rating             *int           `json:"rating,omitempty"`
}

func (s *readerSession) wakeOffline() {
	select {
	case s.local.wake <- struct{}{}:
	default:
	}
}

func (s *readerSession) patchLocal(w http.ResponseWriter, id string, p localPatch) {
	l := s.local
	l.mu.Lock()
	defer l.mu.Unlock()
	b, exists := l.books[id]
	if !exists {
		offlineError(w, 404, "not_found", "Книга ещё не сохранена на устройстве")
		return
	}
	if p.Base != nil && (p.Position == nil || b.Record.State.Position != *p.Base) {
		offlineError(w, 409, "position_conflict", "Позиция уже изменена на этом устройстве")
		return
	}
	if p.StatusBase != nil && b.Record.State.Status != *p.StatusBase {
		offlineError(w, 409, "position_conflict", "Статус чтения уже изменён на этом устройстве")
		return
	}
	if p.Position != nil {
		pos := *p.Position
		if pos.Ink != "" || pos.Fraction < 0 || pos.Fraction > 1 || pos.Page < 0 || pos.Chapter < 0 || pos.Block < 0 || pos.Offset < 0 || len(pos.Quote) > 8192 {
			offlineError(w, 400, "invalid_request", "Некорректная позиция книги")
			return
		}
		b.Record.State.Position = pos
	}
	if p.Status != nil {
		switch *p.Status {
		case "unread", "reading", "planned", "finished":
			b.Record.State.Status = *p.Status
		default:
			offlineError(w, 400, "invalid_request", "Неизвестный статус чтения")
			return
		}
	}
	if p.Rating != nil {
		if *p.Rating < 0 || *p.Rating > 5 {
			offlineError(w, 400, "invalid_request", "Оценка выходит за пределы диапазона")
			return
		}
		b.Record.State.Rating = *p.Rating
	}
	if p.Favorite != nil {
		b.Record.State.Favorite = *p.Favorite
	}
	b.Pending = !b.Record.DeviceBook || b.ImportName != ""
	b.Record.State.UpdatedAt = time.Now().UnixMilli()
	if err := l.setLocked(id, b); err != nil {
		offlineError(w, 500, "storage", "Не удалось сохранить позицию на устройстве")
		return
	}
	if b.Pending && !b.Conflict {
		s.wakeOffline()
	}
	offlineJSON(w, 200, struct {
		localRecord
		StatePending bool `json:"state_pending,omitempty"`
	}{b.Record.withSeriesGroup(), b.pendingBookState()})
}

func (b localBook) pendingBookState() bool {
	return b.Pending && (b.Record.State.Status != b.Remote.Status ||
		b.Record.State.Favorite != b.Remote.Favorite || b.Record.State.Rating != b.Remote.Rating)
}

func (s *readerSession) syncOffline() {
	l := s.local
	if l == nil || s.pair.origin == nil || s.ctx.Err() != nil {
		return
	}
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	if !s.online.Load() {
		s.comicAliasCursor = ""
		s.nextAliasRefresh = time.Time{}
		s.comicProofRetry = comicProofRetry{}
	}
	var comicIDs []string
	refreshAliases := s.verifyComicDetails || time.Now().After(s.nextAliasRefresh)
	if refreshAliases {
		s.verifyComicDetails = s.pair.origin.Scheme == "https"
		comicIDs = l.comicAliasBatch(s.comicAliasCursor)
	}
	series, err := s.probeCatalog(s.ctx, comicIDs)
	if err != nil {
		return
	}
	if s.offlineWrites.Load() {
		for _, id := range s.pendingImports() {
			if s.ctx.Err() != nil {
				return
			}
			s.syncDeviceImport(id)
		}
	}
	l.mu.Lock()
	ids := []string{}
	for id, b := range l.books {
		if b.Pending && !b.Conflict && (!b.Record.DeviceBook || b.RemoteID != "") {
			ids = append(ids, id)
		}
	}
	l.mu.Unlock()
	for _, id := range ids {
		if s.ctx.Err() != nil || !s.online.Load() {
			return
		}
		s.syncBookPosition(id)
	}
	if s.offlineWrites.Load() {
		s.syncLocalNotes()
		s.adoptShelves()
		s.syncLocalShelves()
		if s.studyNotesRemote.Load() {
			s.syncStudyNotes()
		}
	}
	// Сверка файла не должна задерживать отправку позиции и других пользовательских правок.
	if !s.online.Load() || s.ctx.Err() != nil {
		return
	}
	checked := len(comicIDs)
	retry := false
	if s.verifyComicDetails && len(series) != 0 {
		checked, retry = s.verifyOneComic(comicIDs, series)
	}
	if checked > 0 && (checked < len(comicIDs) || len(comicIDs) == comicAliasBatchSize) {
		s.comicAliasCursor = comicIDs[checked-1]
	} else if refreshAliases && !retry {
		s.comicAliasCursor = ""
		s.nextAliasRefresh = time.Now().Add(time.Minute)
		s.verifyComicDetails = false
		s.comicProofRetry = comicProofRetry{}
	}
}

func (l *localLibrary) comicAliasBatch(after string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var ids []string
	for _, b := range l.books {
		if id := b.remoteID(); id > after && validBookID(id) && format.IsComic(b.Record.Format) &&
			(!b.Record.DeviceBook || b.ImportTarget == l.profileKey) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	return ids[:min(len(ids), comicAliasBatchSize)]
}

func (l *localLibrary) refreshComicAliases(ids []string, aliases map[string][]string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for id, b := range l.books {
		remoteID := b.remoteID()
		if b.Record.DeviceBook && b.ImportTarget != l.profileKey || !slices.Contains(ids, remoteID) ||
			slices.Equal(b.Record.SeriesAliases, aliases[remoteID]) {
			continue
		}
		b.Record.SeriesAliases = slices.Clone(aliases[remoteID])
		_ = l.setLocked(id, b)
	}
}

func (s *readerSession) syncBookPosition(id string) {
	l := s.local
	b, ok := l.get(id)
	if !ok || !b.Pending || b.Conflict {
		return
	}
	remoteID := b.remoteID()
	if !validBookID(remoteID) {
		return
	}
	requested, original := b.Record.State, b.Remote
	base := b.localState(original)
	ctx, cancel := context.WithTimeout(s.ctx, 4*time.Second)
	defer cancel()
	patch := localPatch{}
	if requested.Position != base.Position {
		outgoing := b.serverAnchor(requested.Position)
		patch.Position, patch.Base = &outgoing, &original.Position
	}
	if requested.Status != original.Status && requested.Status != "" {
		patch.Status = &requested.Status
	}
	if requested.Rating != original.Rating {
		patch.Rating = &requested.Rating
	}
	if requested.Favorite != original.Favorite {
		patch.Favorite = &requested.Favorite
	}
	if !s.offlineWrites.Load() && (patch.Status != nil || patch.Rating != nil || patch.Favorite != nil) {
		if patch.Position == nil {
			return
		}
		patch.Status, patch.Rating, patch.Favorite = nil, nil, nil
		requested.Status, requested.Rating, requested.Favorite = original.Status, original.Rating, original.Favorite
	}
	if patch == (localPatch{}) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if current := l.books[id]; current.Record.State == requested {
			current.Pending = false
			_ = l.setLocked(id, current)
		}
		return
	}
	if patch.Status != nil || patch.Rating != nil || patch.Favorite != nil {
		patch.StateUpdatedAtBase = &original.UpdatedAt
	}
	jsonBody, _ := json.Marshal(patch)
	response, err := s.upstream(ctx, http.MethodPatch, "/api/v1/books/"+remoteID+"/state", "", bytes.NewReader(jsonBody))
	if err != nil {
		return
	}
	var remote localRecord
	code := response.StatusCode
	if code == http.StatusOK {
		err = json.NewDecoder(response.Body).Decode(&remote)
	}
	_ = response.Body.Close()
	if code == http.StatusConflict {
		err = s.fetchJSON(ctx, "/api/v1/books/"+remoteID, "", &remote)
	} else if code != http.StatusOK {
		return
	}
	if err != nil || remote.ID != remoteID {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	current := l.books[id]
	if !current.Pending || current.Remote != original {
		return
	}
	current.Remote = remote.State
	server := current.localState(remote.State)
	// При потере ответа повторное чтение той же позиции подтверждает сохранение.
	if code == http.StatusConflict && (readingChangedOnBoth(base.Position, requested.Position, server.Position) ||
		readingChangedOnBoth(original.Status, requested.Status, remote.State.Status) ||
		readingChangedOnBoth(original.Rating, requested.Rating, remote.State.Rating)) {
		current.Conflict = true
	} else if code == http.StatusOK {
		current.Record.State = mergeReadingState(current.Record.State, requested, server)
	} else {
		current.Record.State = mergeReadingState(current.Record.State, base, server)
	}
	current.Pending = !sameReadingState(current.Record.State, server)
	_ = l.setLocked(id, current)
}

func (s *readerSession) observeRemote(record localRecord) {
	l := s.local
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := []string{record.ID}
	for id, b := range l.books {
		if b.RemoteID == record.ID {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		b, ok := l.books[id]
		if !ok || b.remoteID() != record.ID {
			continue
		}
		changed := (!b.Record.DeviceBook || b.ImportTarget == l.profileKey) && !slices.Equal(b.Record.SeriesAliases, record.SeriesAliases)
		if changed {
			b.Record.SeriesAliases = slices.Clone(record.SeriesAliases)
		}
		if !b.Pending && b.Remote != record.State {
			// Сведения о смене дистанционной позиции используются только в следующем открытии книги.
			b.Record.State, b.Remote = b.localState(record.State), record.State
			changed = true
		}
		if changed {
			_ = l.setLocked(id, b)
		}
	}
}

func (b localBook) remoteID() string {
	if b.Record.DeviceBook {
		return b.RemoteID
	}
	return b.Record.ID
}

func (s *readerSession) localConflicts(w http.ResponseWriter, r *http.Request) {
	l := s.local
	l.mu.Lock()
	defer l.mu.Unlock()
	items := []map[string]any{}
	for id, b := range l.books {
		if b.Conflict {
			server := b.localState(b.Remote)
			items = append(items, map[string]any{"id": id, "title": b.Record.Metadata.Title, "format": b.Record.Format, "local": b.Record.State.Position, "server": server.Position,
				"local_state": b.Record.State, "server_state": server})
		}
		for noteID, change := range b.NoteChanges {
			if !change.Conflict {
				continue
			}
			var local *localAnnotation
			if notes := localAnnotations(b); !change.Delete {
				if index := annotationIndex(notes, noteID); index >= 0 {
					local = &notes[index]
				}
			}
			items = append(items, map[string]any{"id": noteID, "kind": "annotation", "title": b.Record.Metadata.Title, "local_note": local, "server_note": change.Server})
		}
	}
	for id, item := range l.shelves {
		if item.Conflict {
			items = append(items, map[string]any{"id": id, "kind": "collection", "title": item.Collection.Name,
				"local_collection": item.Collection, "server_collection": item.Server})
		}
	}
	for id, item := range l.study.Notes {
		if item.Conflict != "" {
			items = append(items, map[string]any{"id": id, "kind": "study_note", "title": item.view().Title, "collection_id": item.Base.CollectionID})
		}
	}
	offlineJSON(w, 200, map[string]any{"items": items})
}

func (s *readerSession) resolveLocalConflict(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var choice struct {
		Keep string `json:"keep"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&choice); err != nil || choice.Keep != "server" && choice.Keep != "local" {
		offlineError(w, 400, "invalid_request", "Выберите версию устройства или сервера")
		return
	}
	l, id := s.local, r.PathValue("id")
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.books[id]
	if !ok || !b.Conflict {
		if s.resolveShelfConflict(w, id, choice.Keep) {
			return
		}
		s.resolveLocalNoteConflict(w, r, choice.Keep)
		return
	}
	b.Conflict = false
	if choice.Keep == "server" {
		b.Record.State = b.localState(b.Remote)
		b.Pending = false
	}
	if err := l.setLocked(id, b); err != nil {
		offlineError(w, 500, "storage", "Не удалось сохранить выбор")
		return
	}
	s.wakeOffline()
	offlineJSON(w, 200, b.Record.withSeriesGroup())
}

func (s *readerSession) resolveLocalNoteConflict(w http.ResponseWriter, r *http.Request, keep string) {
	l, noteID := s.local, r.PathValue("id")
	for id, item := range l.books {
		change := item.NoteChanges[noteID]
		if !change.Conflict {
			continue
		}
		item.NoteChanges = maps.Clone(item.NoteChanges)
		if keep == "local" {
			change.Base = 0
			if change.Server != nil {
				change.Base = change.Server.UpdatedAt
			}
			change.Conflict, change.Server = false, nil
			item.NoteChanges[noteID] = change
		} else {
			delete(item.NoteChanges, noteID)
			items := localAnnotations(item)
			index := annotationIndex(items, noteID)
			if index >= 0 {
				items = slices.Delete(items, index, index+1)
			}
			if change.Server != nil {
				items = append(items, *change.Server)
			}
			item.Notes, _ = json.Marshal(annotationPage{Items: items})
		}
		if err := l.setLocked(id, item); err != nil {
			offlineError(w, 500, "storage", "Не удалось сохранить выбор заметки")
			return
		}
		l.notesRevision++
		s.wakeOffline()
		offlineJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	offlineError(w, 404, "not_found", "Конфликт уже разрешён")
}
