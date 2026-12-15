package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"libreshelf/book"
	"libreshelf/web"
)

const studyLibraryFile = "study-notes.json"
const maxStudyLibrary = 8 << 20
const maxStudySnapshot = 512 << 10

type localStudyLibrary struct {
	Enabled bool                  `json:"enabled"`
	Notes   map[string]studyDraft `json:"notes"`
}

type studyDraft struct {
	Base     book.StudyNote          `json:"base"`
	Mutation *book.StudyNoteMutation `json:"mutation,omitempty"`
	Queued   *book.StudyNoteMutation `json:"queued,omitempty"`
	Quote    *book.StudyQuote        `json:"quote,omitempty"`
	Remote   *book.StudyNote         `json:"remote,omitempty"`
	Conflict string                  `json:"conflict,omitempty"`
}

type studyView struct {
	book.StudyNote
	Pending      bool            `json:"sync_pending,omitempty"`
	DraftVersion string          `json:"draft_version,omitempty"`
	Conflict     string          `json:"sync_conflict,omitempty"`
	Remote       *book.StudyNote `json:"server_note,omitempty"`
}

func readStudyLibrary(dir string) (localStudyLibrary, error) {
	state := localStudyLibrary{Notes: map[string]studyDraft{}}
	file, err := os.Open(filepath.Join(dir, studyLibraryFile))
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxStudyLibrary+1))
	if err == nil && len(raw) <= maxStudyLibrary {
		err = json.Unmarshal(raw, &state)
	}
	if err != nil || state.Notes == nil || len(raw) > maxStudyLibrary {
		return state, errors.New("не удалось прочитать локальные конспекты")
	}
	return state, nil
}

func (l *localLibrary) writeStudyLocked() error {
	raw, err := json.Marshal(l.study)
	if err != nil {
		return err
	}
	size := len(raw)
	for _, item := range l.study.Notes {
		if item.Mutation != nil && item.Remote == nil {
			size += maxStudySnapshot + 1024
		}
	}
	if size > maxStudyLibrary {
		return errors.New("достигнут предел места для локальных конспектов")
	}
	_, err = atomicOfflineFile(l.dir, studyLibraryFile, bytes.NewReader(raw), maxStudyLibrary)
	return err
}

func (l *localLibrary) putStudyLocked(id string, draft studyDraft) error {
	old, exists := l.study.Notes[id]
	l.study.Notes[id] = draft
	if err := l.writeStudyLocked(); err != nil {
		if exists {
			l.study.Notes[id] = old
		} else {
			delete(l.study.Notes, id)
		}
		return err
	}
	return nil
}

func (s *readerSession) enableOfflineStudyNotes() {
	l := s.local
	l.mu.Lock()
	defer l.mu.Unlock()
	if s.ctx.Err() != nil || l.study.Enabled || l.studyErr != nil {
		return
	}
	l.study.Enabled = true
	if l.writeStudyLocked() != nil {
		l.study.Enabled = false
	}
}

func (d studyDraft) view() studyView {
	view := studyView{StudyNote: d.Base, Pending: d.Mutation != nil, Conflict: d.Conflict, Remote: d.Remote}
	if d.Mutation != nil {
		edit := d.Mutation
		if d.Queued != nil {
			edit = d.Queued
		}
		view.Title, view.Body, view.DraftVersion = edit.Title, edit.Body, edit.OperationID
		if d.Quote != nil {
			view.Citations = append(slices.Clone(d.Base.Citations), *d.Quote)
		}
	}
	return view
}

func (s *readerSession) deviceStudyNotes(w http.ResponseWriter, r *http.Request) bool {
	switch r.Pattern {
	case "GET /api/v1/collections/{id}/study-notes", "POST /api/v1/collections/{id}/study-notes",
		"GET /api/v1/collections/{id}/study-notes/{note_id}", "PATCH /api/v1/collections/{id}/study-notes/{note_id}",
		"GET /api/v1/collections/{id}/study-notes/{note_id}/markdown":
	default:
		return false
	}
	shelf, id := r.PathValue("id"), r.PathValue("note_id")
	l := s.local
	l.mu.Lock()
	enabled := l.study.Enabled && l.studyErr == nil && s.pair.origin != nil
	l.mu.Unlock()
	if !enabled {
		offlineError(w, 503, "study_unavailable", "Для конспектов нужен подключённый сервер с поддержкой синхронизации")
		return true
	}
	if !validBookID(shelf) || id != "" && !validBookID(id) {
		offlineError(w, 404, "not_found", "Конспект недоступен")
		return true
	}
	if r.Method == http.MethodPost || r.Method == http.MethodPatch {
		s.saveLocalStudy(w, r, shelf, id)
		return true
	}
	if id == "" {
		s.listLocalStudy(w, r, shelf)
		return true
	}
	view, found := s.readLocalStudy(r.Context(), shelf, id)
	if !found {
		offlineError(w, 404, "not_found", "Конспект ещё не сохранён на устройстве")
	} else if strings.HasSuffix(r.URL.Path, "/markdown") {
		web.WriteStudyNoteMarkdown(w, r, view.StudyNote)
	} else {
		offlineJSON(w, 200, view)
	}
	return true
}

func studyPath(shelf, id string) string {
	path := "/api/v1/collections/" + shelf + "/study-notes"
	if id != "" {
		path += "/" + id
	}
	return path
}

func newStudyID() string {
	var id [16]byte
	_, _ = rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func (s *readerSession) listLocalStudy(w http.ResponseWriter, r *http.Request, shelf string) {
	items := map[string]studyView{}
	term := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	complete := false
	if s.online.Load() && s.studyNotesRemote.Load() {
		var page struct{ Items []book.StudyNote }
		query := url.Values{"q": {term}}.Encode()
		if s.fetchJSON(r.Context(), studyPath(shelf, ""), query, &page) == nil {
			complete = true
			for _, item := range page.Items {
				items[item.ID] = studyView{StudyNote: item}
			}
		}
	}
	l := s.local
	l.mu.Lock()
	for id, item := range l.study.Notes {
		if item.Base.CollectionID != shelf || complete && item.Mutation == nil {
			continue
		}
		view := item.view()
		if strings.Contains(strings.ToLower(view.Title+"\n"+view.Body), term) {
			view.Body, view.Citations, view.Remote = "", nil, nil
			items[id] = view
		} else {
			delete(items, id)
		}
	}
	l.mu.Unlock()
	list := make([]studyView, 0, len(items))
	for _, view := range items {
		list = append(list, view)
	}
	slices.SortFunc(list, func(a, b studyView) int {
		return cmp.Or(strings.Compare(a.Title, b.Title), strings.Compare(a.ID, b.ID))
	})
	offlineJSON(w, 200, map[string]any{"items": list, "cached": !complete})
}

func (s *readerSession) readLocalStudy(ctx context.Context, shelf, id string) (studyView, bool) {
	l := s.local
	l.mu.Lock()
	old, cached := l.study.Notes[id]
	l.mu.Unlock()
	cached = cached && old.Base.CollectionID == shelf
	if cached && old.Mutation != nil && old.Conflict == "" || !s.online.Load() || !s.studyNotesRemote.Load() {
		return old.view(), cached
	}
	var remote book.StudyNote
	if err := s.fetchJSON(ctx, studyPath(shelf, id), "", &remote); err != nil || !validStudyResponse(remote, shelf, id) {
		return old.view(), cached
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if s.ctx.Err() != nil || ctx.Err() != nil {
		return studyView{}, false
	}
	if current, ok := l.study.Notes[id]; ok && current.Base.CollectionID == shelf {
		if current.Mutation != nil {
			if current.Conflict != "" && (current.Remote == nil || current.Remote.Revision <= remote.Revision) {
				current.Remote = &remote
				_ = l.putStudyLocked(id, current)
			}
			return current.view(), true
		}
		if current.Base.Revision > remote.Revision {
			return current.view(), true
		}
	}
	item := studyDraft{Base: remote}
	_ = l.putStudyLocked(id, item)
	return item.view(), true
}

func validStudyResponse(note book.StudyNote, shelf, id string) bool {
	if note.ID != id || note.CollectionID != shelf || note.Validate() != nil {
		return false
	}
	data, err := json.Marshal(note)
	return err == nil && len(data) <= maxStudySnapshot
}

func (s *readerSession) saveLocalStudy(w http.ResponseWriter, r *http.Request, shelf, id string) {
	var input struct {
		Title        string `json:"title"`
		Body         string `json:"body"`
		CitationID   string `json:"citation_id"`
		Revision     int64  `json:"revision"`
		DraftVersion string `json:"draft_version"`
		Resolve      string `json:"resolve"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody)).Decode(&input) != nil {
		offlineError(w, 400, "invalid_request", "Некорректные сведения конспекта")
		return
	}
	l := s.local
	l.mu.Lock()
	defer l.mu.Unlock()
	if s.ctx.Err() != nil || r.Context().Err() != nil {
		offlineError(w, 503, "session_closed", "Сеанс библиотеки закрыт")
		return
	}
	item, cached := l.study.Notes[id]
	if id == "" {
		c, ok := l.shelf(shelf)
		if !ok || c.Deleted || c.Collection.Query != "" {
			offlineError(w, 404, "not_found", "Обычная полка ещё не сохранена на устройстве")
			return
		}
		id = newStudyID()
		item = studyDraft{Base: book.StudyNote{ID: id, CollectionID: shelf}}
	} else if !cached || item.Base.CollectionID != shelf {
		offlineError(w, 404, "not_found", "Конспект ещё не сохранён на устройстве")
		return
	}
	if item.Mutation != nil && input.DraftVersion != item.view().DraftVersion {
		offlineError(w, 409, "study_note_conflict", "Черновик уже изменён")
		return
	}
	queued := item.Mutation != nil && item.Conflict == ""
	if queued {
		if input.Resolve != "" || input.CitationID != "" || input.Revision != item.Base.Revision {
			offlineError(w, 409, "study_note_conflict", "Сначала синхронизируйте предыдущую правку конспекта")
			return
		}
	} else if item.Mutation != nil {
		unconfirmed := item.Base.Revision == 0 && item.Conflict == "study_quote_conflict" && input.Revision == 0
		updated := item.Remote != nil && input.Revision == item.Remote.Revision
		if !unconfirmed && !updated || item.Conflict == "" ||
			input.Resolve != "merge" && input.Resolve != "quote_as_text" {
			offlineError(w, 409, "study_note_conflict", "Сначала завершите отправку или сверку сохранённого черновика")
			return
		}
		if input.CitationID != "" || item.Conflict == "study_quote_conflict" && input.Resolve != "quote_as_text" {
			offlineError(w, 400, "invalid_request", "Сохраните выбранную офлайн цитату в тексте или завершите сверку без новой ссылки")
			return
		}
		if item.Remote != nil {
			item.Base = *item.Remote
		}
		if item.Quote != nil {
			idx := slices.IndexFunc(item.Base.Citations, func(q book.StudyQuote) bool { return q.AnnotationID == item.Quote.AnnotationID })
			if input.Resolve == "quote_as_text" || idx >= 0 && item.Base.Citations[idx].Quote != item.Quote.Quote {
				input.Body += "\n\n" + item.Quote.Quote + "\n" + item.Quote.Title + "\nlibreshelf://annotation/" + item.Quote.AnnotationID
				item.Quote = nil
			} else if idx >= 0 {
				item.Quote = nil
			}
		}
		item.Conflict, item.Remote, item.Queued = "", nil, nil
	} else if input.Resolve != "" || input.Revision != item.Base.Revision {
		offlineError(w, 409, "study_note_conflict", "Конспект уже изменён")
		return
	}
	if input.CitationID != "" {
		item.Quote = l.studyQuoteLocked(input.CitationID)
		if item.Quote == nil {
			offlineError(w, 400, "study_quote_unavailable", "Цитата ещё не сохранена в этом профиле устройства")
			return
		}
		if slices.ContainsFunc(item.Base.Citations, func(q book.StudyQuote) bool { return q.AnnotationID == input.CitationID }) {
			offlineError(w, 400, "invalid_request", "Цитата уже есть в конспекте")
			return
		}
	}
	m := book.StudyNoteMutation{NoteID: id, OperationID: newStudyID(), Title: strings.TrimSpace(input.Title), Body: input.Body, Revision: item.Base.Revision}
	if queued {
		// Подтверждение может потеряться, поэтому отправленная операция сохраняется неизменной.
		item.Queued = &m
	} else {
		if item.Quote != nil {
			hash := sha256.Sum256([]byte(item.Quote.Quote))
			m.CitationID, m.CitationSHA256 = item.Quote.AnnotationID, hex.EncodeToString(hash[:])
		}
		item.Mutation = &m
	}
	view := item.view()
	proposed := view.StudyNote
	proposed.Revision++
	if queued {
		proposed.Revision++
	}
	if err := proposed.Validate(); err != nil {
		offlineError(w, 400, "invalid_request", err.Error())
		return
	}
	if !validStudyResponse(proposed, shelf, id) {
		offlineError(w, 400, "invalid_request", "Конспект слишком большой для сохранения на устройстве")
		return
	}
	if err := l.putStudyLocked(id, item); err != nil {
		offlineError(w, 500, "storage", err.Error())
		return
	}
	s.wakeOffline()
	offlineJSON(w, 200, view)
}

func (l *localLibrary) studyQuoteLocked(id string) *book.StudyQuote {
	var quote *book.StudyQuote
	var revision int64
	for _, b := range l.books {
		if b.remoteID() == "" || b.Record.DeviceBook && b.ImportTarget != l.profileKey {
			continue
		}
		if _, pending := b.NoteChanges[id]; pending {
			return nil
		}
		for _, a := range localAnnotations(b) {
			if a.ID == id && a.UpdatedAt >= revision && strings.TrimSpace(a.Position.Quote) != "" {
				if quote != nil && a.UpdatedAt == revision && quote.Quote != a.Position.Quote {
					return nil
				}
				revision = a.UpdatedAt
				quote = &book.StudyQuote{AnnotationID: id, Quote: a.Position.Quote, Title: b.Record.Metadata.Title,
					Author: strings.Join(b.Record.Metadata.Authors, ", "), Format: b.Record.Format, Page: a.Position.Page, Chapter: a.Position.Chapter}
			}
		}
	}
	return quote
}

func (s *readerSession) syncStudyNotes() {
	l := s.local
	l.mu.Lock()
	var ids []string
	for id, item := range l.study.Notes {
		if item.Mutation == nil || item.Conflict != "" {
			continue
		}
		// До подтверждения создания полки сервер ещё не принимает её конспекты.
		shelf, cached := l.shelf(item.Base.CollectionID)
		if cached && shelf.Base == nil && shelf.Revision != 0 && !shelf.Deleted {
			continue
		}
		ids = append(ids, id)
	}
	l.mu.Unlock()
	slices.Sort(ids)
	for _, id := range ids[:min(4, len(ids))] {
		if s.ctx.Err() != nil || !s.online.Load() {
			return
		}
		s.syncStudyNote(id)
	}
}

func (s *readerSession) syncStudyNote(id string) {
	l := s.local
	l.mu.Lock()
	item := l.study.Notes[id]
	l.mu.Unlock()
	if item.Mutation == nil || item.Conflict != "" {
		return
	}
	shelf := item.Base.CollectionID
	op := item.Mutation.OperationID
	path := studyPath(shelf, id)
	method, target := http.MethodPatch, path
	if item.Mutation.Revision == 0 {
		method, target = http.MethodPost, studyPath(shelf, "")
	}
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	raw, _ := json.Marshal(item.Mutation)
	response, err := s.upstream(ctx, method, target, "", bytes.NewReader(raw))
	if err != nil {
		return
	}
	defer response.Body.Close()
	var serverNote book.StudyNote
	switch response.StatusCode {
	case http.StatusOK:
		if json.NewDecoder(io.LimitReader(response.Body, maxStudySnapshot+1)).Decode(&serverNote) != nil || !validStudyResponse(serverNote, shelf, id) ||
			serverNote.Revision != item.Mutation.Revision+1 || serverNote.Title != item.Mutation.Title || serverNote.Body != item.Mutation.Body {
			return
		}
		if item.Quote != nil && !slices.ContainsFunc(serverNote.Citations, func(q book.StudyQuote) bool {
			return q.AnnotationID == item.Quote.AnnotationID && q.Quote == item.Quote.Quote
		}) {
			return
		}
		item = studyDraft{Base: serverNote}
	case http.StatusConflict, http.StatusBadRequest, http.StatusNotFound:
		var issue struct{ Code string }
		_ = json.NewDecoder(io.LimitReader(response.Body, 32<<10)).Decode(&issue)
		item.Conflict = "study_note_conflict"
		if issue.Code == "study_quote_conflict" {
			item.Conflict = issue.Code
		}
		if s.fetchJSON(ctx, path, "", &serverNote) == nil && validStudyResponse(serverNote, shelf, id) {
			item.Remote = &serverNote
		}
	default:
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	current := l.study.Notes[id]
	if s.ctx.Err() == nil && current.Mutation != nil && current.Mutation.OperationID == op && current.Conflict == "" {
		if current.Queued != nil {
			if item.Mutation == nil {
				next := *current.Queued
				next.Revision = item.Base.Revision
				item.Mutation = &next
			} else {
				item.Queued = current.Queued
			}
		}
		if err := l.putStudyLocked(id, item); err == nil && item.Mutation != nil && item.Conflict == "" {
			s.wakeOffline()
		}
	}
}
