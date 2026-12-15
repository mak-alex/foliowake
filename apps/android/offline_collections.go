package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

type localCollection struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Query       string `json:"query"`
	Count       int    `json:"count"`
	CreatedAt   int64  `json:"created_at"`
}

type shelfSnapshot struct {
	Collection localCollection  `json:"collection"`
	Base       *localCollection `json:"base,omitempty"`
	Revision   int64            `json:"revision,omitempty"`
	Deleted    bool             `json:"deleted,omitempty"`
	Conflict   bool             `json:"conflict,omitempty"`
	Server     *localCollection `json:"server,omitempty"`
	Members    map[string]bool  `json:"members,omitempty"`
	Changes    map[string]bool  `json:"changes,omitempty"`
	Target     string           `json:"target,omitempty"`
}

type shelfPage struct {
	Items []localCollection `json:"items"`
}

type localCollectionView struct {
	localCollection
	SyncPending  bool `json:"sync_pending,omitempty"`
	SyncConflict bool `json:"sync_conflict,omitempty"`
}

const offlineShelvesFile = "collections.json"

func readShelves(dir string) (map[string]shelfSnapshot, error) {
	data, err := os.ReadFile(filepath.Join(dir, offlineShelvesFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var items map[string]shelfSnapshot
	if err := json.Unmarshal(data, &items); err != nil || items == nil {
		return nil, errors.New("не удалось прочитать локальные полки")
	}
	return items, nil
}

func writeShelves(dir string, items map[string]shelfSnapshot) error {
	data, err := json.Marshal(items)
	if err != nil {
		return err
	}
	_, err = atomicOfflineFile(dir, offlineShelvesFile, bytes.NewReader(data), int64(len(data)))
	return err
}

func (l *localLibrary) putShelfLocked(id string, item *shelfSnapshot) error {
	items := maps.Clone(l.shelves)
	if item == nil {
		delete(items, id)
	} else {
		items[id] = *item
	}
	if err := writeShelves(l.dir, items); err != nil {
		return err
	}
	l.shelves = items
	l.shelvesReady = true
	l.shelfVersion++
	return nil
}

func (l *localLibrary) shelf(id string) (shelfSnapshot, bool) {
	item, ok := l.shelves[id]
	return item, ok && (item.Target == "" || item.Target == l.profileKey)
}

func (item shelfSnapshot) pending() bool { return item.Revision != 0 || len(item.Changes) != 0 }

func (item shelfSnapshot) includesBook(book localBook) bool {
	if add, exists := item.Changes[book.Record.ID]; exists {
		return add
	}
	id := book.remoteID()
	if add, exists := item.Changes[id]; exists {
		return add
	}
	return item.Members[id]
}

func (s *readerSession) deviceShelves(w http.ResponseWriter, r *http.Request) bool {
	const path = "/api/v1/collections"
	if r.URL.Path != path && !strings.HasPrefix(r.URL.Path, path+"/") || r.URL.Path == path+"/members" {
		return false
	}
	l := s.local
	l.mu.Lock()
	defer l.mu.Unlock()
	items := []localCollectionView{}
	id := r.PathValue("id")
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		pending := false
		for key := range l.shelves {
			item, ok := l.shelf(key)
			if !ok {
				continue
			}
			pending = pending || item.pending()
			if item.Deleted {
				continue
			}
			view := localCollectionView{item.Collection, item.pending(), item.Conflict}
			if view.Query == "" {
				view.Count = 0
				for member := range item.Members {
					if add, changed := item.Changes[member]; !changed || add {
						view.Count++
					}
				}
				for member, add := range item.Changes {
					if add && !item.Members[member] {
						view.Count++
					}
				}
			}
			items = append(items, view)
		}
		if s.online.Load() && !pending && (!l.shelvesReady || !s.offlineWrites.Load()) {
			return false
		}
		slices.SortFunc(items, func(a, b localCollectionView) int { return strings.Compare(a.Name, b.Name) })
		w.Header().Set("Cache-Control", "no-store")
		offlineJSON(w, 200, struct {
			Items    []localCollectionView `json:"items"`
			Revision uint64                `json:"shelf_revision"`
		}{items, l.shelfVersion})
		return true
	}
	item, exists := l.shelf(id)
	if r.Method == http.MethodDelete && r.Pattern == "DELETE /api/v1/collections/{id}" {
		for _, note := range l.study.Notes {
			if note.Base.CollectionID == id && note.Mutation != nil {
				offlineError(w, 409, "study_note_conflict", "Сначала синхронизируйте конспекты этой полки")
				return true
			}
		}
		// Повтор офлайн-удаления не должен обойти проверку конспектов на сервере.
		if exists && item.Deleted {
			offlineJSON(w, 200, map[string]bool{"ok": true})
			return true
		}
	}
	if id != "" && (!exists || item.Deleted) {
		if s.online.Load() {
			return false
		}
		offlineError(w, 404, "not_found", "Коллекция ещё не сохранена на устройстве")
		return true
	}
	if r.URL.Path == path || r.URL.Path == path+"/"+id {
		if r.Method == http.MethodDelete {
			item.Deleted = true
		} else {
			var value localCollection
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768)).Decode(&value); err != nil {
				offlineError(w, 400, "invalid_request", "Некорректные сведения коллекции")
				return true
			}
			value.Name = strings.TrimSpace(value.Name)
			if value.Name == "" || len(value.Name) > 512 || len(value.Description) > 8192 || len(value.Query) > 16384 {
				offlineError(w, 400, "invalid_request", "Некорректные сведения коллекции")
				return true
			}
			if _, err := url.ParseQuery(value.Query); err != nil {
				offlineError(w, 400, "invalid_request", "Некорректное условие умной коллекции")
				return true
			}
			if id == "" {
				var random [16]byte
				if _, err := rand.Read(random[:]); err != nil {
					offlineError(w, 500, "storage", "Не удалось создать идентификатор коллекции")
					return true
				}
				id, item.Collection.CreatedAt = hex.EncodeToString(random[:]), time.Now().UnixMilli()
			}
			value.ID, value.CreatedAt = id, item.Collection.CreatedAt
			item.Collection = value
		}
		item.Revision = max(item.Revision+1, time.Now().UnixMilli())
	} else {
		if item.Collection.Query != "" {
			offlineError(w, 400, "invalid_request", "Книги умной коллекции выбираются её условиями")
			return true
		}
		ids := []string{r.PathValue("book_id")}
		add := r.Method == http.MethodPost
		if add {
			var value struct {
				IDs []string `json:"book_ids"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody)).Decode(&value); err != nil || len(value.IDs) > 10000 {
				offlineError(w, 400, "invalid_request", "Некорректный список книг")
				return true
			}
			ids = value.IDs
		}
		item.Changes = maps.Clone(item.Changes)
		if item.Changes == nil {
			item.Changes = map[string]bool{}
		}
		for _, bookID := range ids {
			if !validBookID(bookID) {
				offlineError(w, 400, "invalid_request", "Некорректный идентификатор книги")
				return true
			}
			if b, ok := l.books[bookID]; ok && b.remoteID() != "" {
				bookID = b.remoteID()
			}
			item.Changes[bookID] = add
		}
	}
	if err := l.putShelfLocked(id, &item); err != nil {
		offlineError(w, 500, "storage", "Не удалось сохранить коллекцию на устройстве")
		return true
	}
	s.wakeOffline()
	offlineJSON(w, 200, localCollectionView{item.Collection, item.pending(), item.Conflict})
	return true
}

func (s *readerSession) adoptShelves() {
	l := s.local
	l.mu.Lock()
	defer l.mu.Unlock()
	local, err := readShelves(l.deviceDir)
	if err != nil || len(local) == 0 {
		return
	}
	claimed := false
	for id, item := range local {
		if item.Target == "" {
			item.Target, claimed = l.profileKey, true
			local[id] = item
		}
	}
	if claimed && writeShelves(l.deviceDir, local) != nil {
		return
	}
	transferred := false
	for id, item := range local {
		if item.Target != l.profileKey {
			continue
		}
		if _, exists := l.shelves[id]; exists || l.putShelfLocked(id, &item) == nil {
			delete(local, id)
			transferred = true
		}
	}
	if transferred {
		_ = writeShelves(l.deviceDir, local)
	}
}

func (s *readerSession) refreshShelves() bool {
	l := s.local
	l.mu.Lock()
	revision := l.shelfVersion
	l.mu.Unlock()
	var remote shelfPage
	if s.fetchJSON(s.ctx, "/api/v1/collections", "", &remote) != nil {
		return false
	}
	var members map[string][]string
	if s.fetchJSON(s.ctx, "/api/v1/collections/members", "", &members) != nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if s.ctx.Err() != nil || revision != l.shelfVersion {
		return false
	}
	items := maps.Clone(l.shelves)
	for id, item := range items {
		if !item.pending() {
			delete(items, id)
		}
	}
	for i, view := range remote.Items {
		item := items[view.ID]
		if item.Revision == 0 {
			item.Collection, item.Base = view, &remote.Items[i]
		}
		item.Members = make(map[string]bool, len(members[view.ID]))
		for _, id := range members[view.ID] {
			item.Members[id] = true
		}
		items[view.ID] = item
	}
	if !l.shelvesReady || !reflect.DeepEqual(items, l.shelves) {
		if writeShelves(l.dir, items) != nil {
			return false
		}
		l.shelves = items
		l.shelvesReady = true
		l.shelfVersion++
	}
	return true
}

func (s *readerSession) syncLocalShelves() {
	l := s.local
	l.mu.Lock()
	var ids []string
	for id, item := range l.shelves {
		if item.pending() && !item.Conflict && len(ids) < 50 {
			ids = append(ids, id)
		}
	}
	l.mu.Unlock()
	for _, id := range ids {
		if s.ctx.Err() != nil || !s.online.Load() {
			return
		}
		if s.syncShelfDetails(id) {
			s.syncShelfMembers(id)
		}
	}
}

func (s *readerSession) syncShelfDetails(id string) bool {
	l := s.local
	l.mu.Lock()
	item, ok := l.shelf(id)
	l.mu.Unlock()
	if !ok || item.Conflict {
		return false
	}
	if item.Revision == 0 {
		return !item.Deleted
	}
	method, path := http.MethodPatch, "/api/v1/collections/"+id
	if item.Deleted {
		method = http.MethodDelete
	} else if item.Base == nil {
		method, path = http.MethodPost, "/api/v1/collections"
	}
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	var body []byte
	if item.Deleted {
		body, _ = json.Marshal(map[string]*localCollection{"base": item.Base})
	} else {
		body, _ = json.Marshal(struct {
			localCollection
			Base   *localCollection `json:"base,omitempty"`
			Absent bool             `json:"expected_absent,omitempty"`
		}{item.Collection, item.Base, item.Base == nil})
	}
	res, err := s.upstream(ctx, method, path, "", bytes.NewReader(body))
	if err != nil {
		return false
	}
	code := res.StatusCode
	var remote *localCollection
	if !item.Deleted && code == http.StatusOK {
		remote = &localCollection{}
		err = json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(remote)
	}
	_ = res.Body.Close()
	if err != nil || remote != nil && remote.ID != id {
		return false
	}
	if code == http.StatusConflict {
		var page shelfPage
		if s.fetchJSON(ctx, "/api/v1/collections", "", &page) != nil {
			return false
		}
		for i, view := range page.Items {
			if view.ID == id {
				remote = &page.Items[i]
			}
		}
		if item.Deleted && remote == nil || remote != nil && sameShelfDetails(item.Collection, *remote) && !item.Deleted {
			code = http.StatusOK
		}
	} else if code != http.StatusOK && code != http.StatusNoContent {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	current, ok := l.shelf(id)
	if !ok || current.Conflict {
		return false
	}
	if code == http.StatusConflict {
		current.Conflict, current.Server = true, remote
		_ = l.putShelfLocked(id, &current)
		return false
	}
	if current.Revision == item.Revision {
		if current.Deleted {
			_ = l.putShelfLocked(id, nil)
			return false
		}
		current.Revision = 0
	}
	current.Base = remote
	return l.putShelfLocked(id, &current) == nil && !current.Deleted
}

func sameShelfDetails(a, b localCollection) bool {
	return a.Name == b.Name && a.Description == b.Description && a.Query == b.Query
}

func (s *readerSession) syncShelfMembers(id string) {
	l := s.local
	l.mu.Lock()
	item, ok := l.shelf(id)
	l.mu.Unlock()
	if !ok || item.Base == nil || item.Deleted || item.Conflict || item.Collection.Query != "" {
		return
	}
	sent := 0
	for bookID, add := range item.Changes {
		if s.ctx.Err() != nil || !s.online.Load() || sent == 50 {
			return
		}
		remoteID := bookID
		l.mu.Lock()
		b, cached := l.books[bookID]
		_, deviceOnly := l.deviceBooks[bookID]
		l.mu.Unlock()
		if cached {
			remoteID = b.remoteID()
		} else if deviceOnly {
			continue
		}
		if remoteID != "" {
			s.syncShelfMember(id, bookID, remoteID, add)
			sent++
		}
	}
}

func (s *readerSession) syncShelfMember(id, bookID, remoteID string, add bool) {
	path, method := "/api/v1/collections/"+id+"/books", http.MethodPost
	var body io.Reader
	if add {
		data, _ := json.Marshal(map[string][]string{"book_ids": {remoteID}})
		body = bytes.NewReader(data)
	} else {
		path, method = path+"/"+remoteID, http.MethodDelete
	}
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	res, err := s.upstream(ctx, method, path, "", body)
	if err != nil {
		return
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNoContent {
		return
	}
	l := s.local
	l.mu.Lock()
	defer l.mu.Unlock()
	item, ok := l.shelf(id)
	if !ok {
		return
	}
	item.Changes, item.Members = maps.Clone(item.Changes), maps.Clone(item.Members)
	if item.Members == nil {
		item.Members = map[string]bool{}
	}
	if add {
		item.Members[remoteID] = true
	} else {
		delete(item.Members, remoteID)
	}
	if desired, pending := item.Changes[bookID]; pending && desired == add {
		delete(item.Changes, bookID)
	}
	_ = l.putShelfLocked(id, &item)
}

func (s *readerSession) resolveShelfConflict(w http.ResponseWriter, id, keep string) bool {
	l := s.local
	item, ok := l.shelf(id)
	if !ok || !item.Conflict {
		return false
	}
	item.Base = item.Server
	item.Conflict, item.Server = false, nil
	var next *shelfSnapshot
	if keep == "local" {
		next = &item
	} else if item.Base != nil {
		item.Collection, item.Deleted, item.Revision = *item.Base, false, 0
		next = &item
	}
	if err := l.putShelfLocked(id, next); err != nil {
		offlineError(w, 500, "storage", "Не удалось сохранить выбранную версию коллекции")
		return true
	}
	s.wakeOffline()
	offlineJSON(w, 200, map[string]bool{"ok": true})
	return true
}
