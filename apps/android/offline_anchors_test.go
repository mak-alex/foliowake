package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/epub"
	"libreshelf/reader"
)

func TestFixedEPUBHasLocalChaptersOffline(t *testing.T) {
	path, _ := writeAnchorTestEPUB(t, `<meta property="rendition:layout">pre-paginated</meta>`)
	s := newReaderSession(t.Context(), pairing{}, nil)
	t.Cleanup(s.close)
	var err error
	s.local, err = openLocalLibrary(t.TempDir(), "local", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.local.reader.Close)
	id, err := s.importLocal(t.Context(), path, "Книга.epub")
	if err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodPost, s.androidOrigin()+"/api/v1/books/"+id+"/open", nil))
	var opened struct {
		onlineReader
		LocalText bool `json:"local_text"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &opened) != nil {
		t.Fatalf("открытие EPUB без сервера, HTTP %d: %s", w.Code, w.Body.String())
	}
	if !opened.Capabilities.Text || !opened.Capabilities.FixedLayout || !opened.LocalText {
		t.Fatalf("офлайн-ридеру не объявлены локальные главы EPUB: %+v", opened)
	}
	w = httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, s.androidOrigin()+"/api/v1/reader/"+opened.ID+"/chapters/0", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Повторяющаяся фраза.") {
		t.Fatalf("глава EPUB без сервера, HTTP %d: %s", w.Code, w.Body.String())
	}
}

func TestSyncedEPUBKeepsExactAnchorsForEachOriginal(t *testing.T) {
	const remoteID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const profile = "equivalent-epub-profile"
	const bookmarkID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const unknownID = "cccccccccccccccccccccccccccccccc"
	first := `<dc:creator>Ada</dc:creator>`
	second := `<dc:creator>Bea</dc:creator>`
	localPath, localDoc := writeAnchorTestEPUB(t, first+second)
	_, serverDoc := writeAnchorTestEPUB(t, second+first)
	if localDoc.ContentID == serverDoc.ContentID {
		t.Fatal("у оригиналов должны быть разные хеши")
	}
	original, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatal(err)
	}
	pair := anchorEquivalence{Kind: epubAnchorEquivalence, UploadedContentID: localDoc.ContentID, RetainedContentID: serverDoc.ContentID}
	remotePosition := book.Position{ContentID: serverDoc.ContentID, Chapter: 0, Block: 1, Offset: 7, Page: 1, Quote: "Повторяющаяся фраза.", Fraction: .6}
	serverState := recordState{Position: remotePosition, Status: "reading", UpdatedAt: 41}
	serverBookmark := localAnnotation{ID: bookmarkID, BookID: remoteID, Kind: "bookmark", Position: book.Position{ContentID: serverDoc.ContentID, Block: 1, Offset: 7}, UpdatedAt: 40}
	unknown := localAnnotation{ID: unknownID, BookID: remoteID, Kind: "bookmark", Position: book.Position{ContentID: "sha256:" + strings.Repeat("3", 64), Block: 1}}
	var mutex sync.Mutex
	var sentNote localAnnotation
	var sentState localPatch
	var requests []string
	badProof, serverDeleted, disconnect := true, false, false
	bookPath := "/api/v1/books/" + remoteID
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mutex.Lock()
		defer mutex.Unlock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		record := func() localRecord { return localRecord{ID: remoteID, Format: "epub", State: serverState} }
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/imports/books":
			if got := r.Header.Get("X-Foliowake-Anchor-Equivalence"); got != epubAnchorEquivalence {
				t.Errorf("поддержка переноса якорей: %q", got)
			}
			multipart, err := r.MultipartReader()
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			part, err := multipart.NextPart()
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			data, err := io.ReadAll(part)
			if err != nil || !bytes.Equal(data, original) {
				t.Errorf("загружен другой EPUB: %d, %v", len(data), err)
			}
			confirmed := pair
			if badProof {
				confirmed.UploadedContentID = confirmed.RetainedContentID
			}
			offlineJSON(w, 200, map[string]any{"items": []any{struct {
				localRecord
				Duplicate bool              `json:"duplicate"`
				Anchor    anchorEquivalence `json:"anchor_equivalence"`
			}{record(), true, confirmed}}})
		case "GET /api/v1/annotations/" + bookmarkID:
			if disconnect {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				_ = conn.Close()
				return
			}
			if serverDeleted {
				http.NotFound(w, r)
				return
			}
			offlineJSON(w, 200, serverBookmark)
		case "GET " + bookPath + "/annotations":
			offlineJSON(w, 200, annotationPage{Items: []localAnnotation{serverBookmark, unknown}})
		case "POST " + bookPath + "/annotations":
			if err := json.NewDecoder(r.Body).Decode(&sentNote); err != nil {
				t.Error(err)
			}
			sentNote.UpdatedAt = 44
			offlineJSON(w, 200, sentNote)
		case "PATCH " + bookPath + "/state":
			if err := json.NewDecoder(r.Body).Decode(&sentState); err != nil {
				t.Error(err)
			}
			if sentState.Base == nil || *sentState.Base != serverState.Position || sentState.Position == nil {
				t.Errorf("основание правки не совпало с серверным: %+v", sentState)
				w.WriteHeader(http.StatusConflict)
				return
			}
			serverState.Position, serverState.UpdatedAt = *sentState.Position, 43
			offlineJSON(w, 200, record())
		case "POST " + bookPath + "/open":
			offlineJSON(w, 200, onlineReader{ID: "epub-server-reader", BookID: remoteID, ContentID: serverDoc.ContentID, Capabilities: serverDoc.Capabilities})
		case "GET /api/v1/reading/continue":
			offlineJSON(w, 200, map[string]any{"items": []localRecord{record()}})
		default:
			t.Errorf("неожиданный запрос: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	s := newReaderSession(t.Context(), pairing{origin: origin}, server.Client())
	t.Cleanup(s.close)
	s.local, err = openLocalLibrary(dataDir, profile, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.local.reader.Close)
	s.online.Store(true)
	s.offlineWrites.Store(true)
	id, err := s.importLocal(t.Context(), localPath, "Книга.epub")
	if err != nil {
		t.Fatal(err)
	}
	if reason := s.syncDeviceImport(id); reason != "rejected" {
		t.Fatalf("неверный SHA файла принят: %q", reason)
	}
	if saved, _ := s.local.get(id); saved.RemoteID != "" || saved.AnchorEquivalence != nil {
		t.Fatalf("неверное подтверждение записано: %+v", saved)
	}
	mutex.Lock()
	badProof = false
	mutex.Unlock()
	if reason := s.syncDeviceImport(id); reason != "" {
		t.Fatalf("не удалось подтвердить эквивалентный EPUB: %s", reason)
	}
	localPosition := remotePosition
	localPosition.ContentID = localDoc.ContentID
	if saved, _ := s.local.get(id); saved.RemoteID != remoteID || saved.AnchorEquivalence == nil || *saved.AnchorEquivalence != pair ||
		saved.Record.State.Position != localPosition || saved.Remote.Position != remotePosition {
		t.Fatalf("локальная и серверная позиции смешались: %+v", saved)
	}
	request := func(method, path string, body any, result any) {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, s.androidOrigin()+path, bytes.NewReader(data)))
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: HTTP %d, %s", method, path, w.Code, w.Body)
		}
		if result != nil && json.Unmarshal(w.Body.Bytes(), result) != nil {
			t.Fatalf("неверный ответ %s: %s", path, w.Body)
		}
	}
	localBookPath := "/api/v1/books/" + id
	var opened struct {
		ID        string        `json:"id"`
		ContentID string        `json:"content_id"`
		Position  book.Position `json:"position"`
	}
	request(http.MethodPost, localBookPath+"/open", nil, &opened)
	if opened.ContentID != localDoc.ContentID || opened.Position != localPosition {
		t.Fatalf("читалка перескочила к первому повтору цитаты: %+v", opened)
	}
	if remote := s.remoteReader(t.Context(), opened.ID, false); remote.ID == "" || remote.ContentID != serverDoc.ContentID {
		t.Fatalf("серверная сессия не приняла доказанное соответствие: %+v", remote)
	}
	if doc, _, native := s.nativeReader(opened.ID); !native || doc.Document.ContentID != localDoc.ContentID {
		t.Fatal("серверная сессия подменила локальный ContentID")
	}
	s.prefetchReading()
	s.online.Store(false)
	var notes annotationPage
	request(http.MethodGet, localBookPath+"/annotations", nil, &notes)
	s.online.Store(true)
	if len(notes.Items) != 2 {
		t.Fatalf("серверные закладки не получены: %+v", notes)
	}
	for _, note := range notes.Items {
		location, err := reader.LocateAnnotation(t.Context(), localDoc, note.Position)
		if note.ID == bookmarkID && (err != nil || location.Status != "exact" || note.Position.Block != 1 || note.Position.Offset != 7 || note.BookID != id) {
			t.Fatalf("серверная закладка без цитаты потеряла якорь: %+v, %v", note, err)
		}
		if note.ID == unknownID && (err != nil || note.Position != unknown.Position || location.Status != "unresolved") {
			t.Fatalf("неизвестный ContentID был заменён: %+v, %v", note, err)
		}
	}
	mutex.Lock()
	serverBookmark.Title = "Заголовок обновлён на другом устройстве"
	mutex.Unlock()
	notePath := "/api/v1/annotations/" + bookmarkID
	var direct localAnnotation
	request(http.MethodGet, notePath, nil, &direct)
	if direct.BookID != id || direct.Position.ContentID != localDoc.ContentID || direct.Title != serverBookmark.Title {
		t.Fatalf("прямая ссылка ведёт к другому оригиналу: %+v", direct)
	}
	mutex.Lock()
	disconnect = true
	mutex.Unlock()
	var cached localAnnotation
	request(http.MethodGet, notePath, nil, &cached)
	if !sameLocalNote(cached, direct) {
		t.Fatalf("при обрыве не открылась обновлённая кешированная заметка: %+v", cached)
	}
	mutex.Lock()
	disconnect, serverDeleted = false, true
	mutex.Unlock()
	s.online.Store(true)
	for _, online := range []bool{true, false} {
		s.online.Store(online)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, s.androidOrigin()+notePath, nil))
		if w.Code != http.StatusNotFound {
			t.Fatalf("удалённая заметка вернулась из кеша online=%t: %d %s", online, w.Code, w.Body)
		}
	}
	s.online.Store(true)
	var added localAnnotation
	request(http.MethodPost, localBookPath+"/annotations", localAnnotation{Kind: "bookmark", Position: book.Position{ContentID: localDoc.ContentID, Block: 1, Offset: 7}}, &added)
	s.syncLocalNote(id, added.ID)
	localPosition.Block, localPosition.Offset = 0, 0
	request(http.MethodPatch, localBookPath+"/state", localPatch{Position: &localPosition}, nil)
	s.syncBookPosition(id)
	s.prefetchReading()
	stored, _ := s.local.get(id)
	mutex.Lock()
	defer mutex.Unlock()
	if sentNote.BookID != remoteID || sentNote.Position.ContentID != serverDoc.ContentID || sentNote.Position.Offset != 7 ||
		sentState.Position == nil || sentState.Position.ContentID != serverDoc.ContentID || sentState.Position.Block != 0 ||
		stored.Record.State.Position != localPosition || stored.Pending || stored.Conflict || len(stored.NoteChanges) != 0 {
		t.Fatalf("правки не дошли в обе стороны: %+v, %+v, %+v", sentNote, sentState, stored)
	}
	for _, request := range requests {
		if strings.HasSuffix(request, "/download") {
			t.Fatal("синхронизация скачала уже сохранённый эквивалентный EPUB")
		}
	}
	persisted, err := openLocalLibrary(dataDir, profile, false)
	if err != nil {
		t.Fatal(err)
	}
	defer persisted.reader.Close()
	restored, _ := persisted.get(id)
	if restored.AnchorEquivalence == nil || *restored.AnchorEquivalence != pair || restored.RemoteID != remoteID {
		t.Fatalf("связка потерялась после открытия хранилища: %+v", restored)
	}
	content, err := os.ReadFile(s.local.localPath(stored))
	if err != nil || !bytes.Equal(content, original) {
		t.Fatal("сохранённый оригинал был заменён")
	}
}

func writeAnchorTestEPUB(t *testing.T, authors string, comments ...string) (string, *book.Document) {
	t.Helper()
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	if len(comments) != 0 {
		if err := archive.SetComment(comments[0]); err != nil {
			t.Fatal(err)
		}
	}
	for _, member := range []struct{ name, text string }{
		{"META-INF/container.xml", `<container><rootfiles><rootfile full-path="EPUB/package.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`},
		{"EPUB/package.opf", `<package xmlns="http://www.idpf.org/2007/opf" unique-identifier="publication" version="3.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:identifier id="publication">anchor-edition-test</dc:identifier><dc:title>Книга</dc:title><dc:language>ru</dc:language>` + authors +
			`</metadata><manifest><item id="chapter" href="chapter.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="chapter"/></spine></package>`},
		{"EPUB/chapter.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><body><p>Повторяющаяся фраза.</p><p>Начало Повторяющаяся фраза.</p></body></html>`},
	} {
		writer, err := archive.Create(member.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(writer, member.text); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "Книга.epub")
	if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	document, err := epub.New(format.Options{}).Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	return path, document
}

func TestEquivalentEPUBReattachChoosesMatchingOriginal(t *testing.T) {
	const remoteID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const noteID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const profile = "equivalent-epub-reattach"
	first := `<dc:creator>Ada</dc:creator>`
	second := `<dc:creator>Bea</dc:creator>`
	pathB, b := writeAnchorTestEPUB(t, first+second)
	pathC, c := writeAnchorTestEPUB(t, first+second, "original archive comment")
	_, a := writeAnchorTestEPUB(t, second+first)
	var mutex sync.Mutex
	var paused, deleted bool
	started, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	notePath := "/api/v1/annotations/" + noteID
	remote := localAnnotation{ID: noteID, BookID: remoteID, Kind: "bookmark", Color: "blue", Position: book.Position{ContentID: a.ContentID}, UpdatedAt: 1}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != notePath {
			t.Errorf("неожиданный запрос: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mutex.Lock()
		if r.Method == http.MethodGet {
			snapshot, pause := remote, paused
			paused = false
			mutex.Unlock()
			if pause {
				close(started)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
			offlineJSON(w, http.StatusOK, snapshot)
			return
		}
		defer mutex.Unlock()
		switch r.Method {
		case http.MethodPatch:
			if err := json.NewDecoder(r.Body).Decode(&remote); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			remote.UpdatedAt++
			offlineJSON(w, http.StatusOK, remote)
		case http.MethodDelete:
			deleted = true
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer target.Close()
	defer unblock.Do(func() { close(release) })
	origin, err := url.Parse(target.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := newReaderSession(t.Context(), pairing{origin: origin}, target.Client())
	defer s.close()
	s.local, err = openLocalLibrary(t.TempDir(), profile, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.local.reader.Close()
	s.online.Store(true)
	s.offlineWrites.Store(true)
	bind := func(path, contentID string) string {
		id, err := s.importLocal(t.Context(), path, "Книга.epub")
		if err != nil {
			t.Fatal(err)
		}
		s.local.mu.Lock()
		saved := s.local.books[id]
		saved.ImportTarget, saved.RemoteID = profile, remoteID
		saved.AnchorEquivalence = &anchorEquivalence{Kind: epubAnchorEquivalence, UploadedContentID: contentID, RetainedContentID: a.ContentID}
		err = s.local.setLocked(id, saved)
		s.local.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	idB, idC := bind(pathB, b.ContentID), bind(pathC, c.ContentID)
	if idB == idC {
		t.Fatal("the two actual variants were not distinct")
	}
	for i := 0; i < 64; i++ {
		mutex.Lock()
		cache, _ := json.Marshal(annotationPage{Items: []localAnnotation{remote}})
		mutex.Unlock()
		s.cacheBookNotes(remoteID, cache, s.local.currentNotesRevision())
		position := book.Position{ContentID: b.ContentID, Block: 1, Offset: 7}
		body, _ := json.Marshal(position)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("PATCH", s.androidOrigin()+"/api/v1/annotations/"+noteID+"/position", bytes.NewReader(body)))
		if w.Code != 200 {
			t.Fatalf("reattach HTTP %d %s", w.Code, w.Body)
		}
		savedB, _ := s.local.get(idB)
		savedC, _ := s.local.get(idC)
		_, pendingB := savedB.NoteChanges[noteID]
		_, pendingC := savedC.NoteChanges[noteID]
		if !pendingB || pendingC {
			t.Fatalf("запись привязана к другой локальной копии: B=%t C=%t", pendingB, pendingC)
		}
		s.syncLocalNote(idB, noteID)
		savedC, _ = s.local.get(idC)
		sibling := localAnnotations(savedC)
		if len(sibling) != 1 || sibling[0].Position.ContentID != c.ContentID || sibling[0].Position.Block != 1 ||
			sibling[0].Position.Offset != 7 || sibling[0].BookID != idC {
			t.Fatalf("подтверждённая правка не перенесена во вторую копию: %+v", sibling)
		}
		mutex.Lock()
		got := remote.Position.ContentID
		mutex.Unlock()
		if got != a.ContentID {
			t.Fatalf("reattachment from B sent B as the server raw identity when C was selected, attempt %d", i)
		}
	}

	requestNote := func(method string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, s.androidOrigin()+notePath, nil))
		return w
	}
	mutex.Lock()
	paused = true
	oldList, _ := json.Marshal(annotationPage{Items: []localAnnotation{remote}})
	mutex.Unlock()
	listRevision := s.local.currentNotesRevision()
	oldResponse := make(chan *httptest.ResponseRecorder, 1)
	go func() { oldResponse <- requestNote(http.MethodGet) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("чтение заметки не дошло до сервера")
	}
	if w := requestNote(http.MethodDelete); w.Code != http.StatusOK {
		t.Fatalf("удаление заметки: HTTP %d %s", w.Code, w.Body)
	}
	s.syncLocalNote(idB, noteID)
	s.syncLocalNote(idC, noteID)
	mutex.Lock()
	acknowledged := deleted
	mutex.Unlock()
	if !acknowledged {
		t.Fatal("сервер не подтвердил удаление")
	}
	for _, id := range []string{idB, idC} {
		cached, _ := s.local.get(id)
		if len(localAnnotations(cached)) != 0 || len(cached.NoteChanges) != 0 {
			t.Fatalf("после подтверждения удаления осталась заметка или ожидающая правка: %+v", cached)
		}
	}
	unblock.Do(func() { close(release) })
	if w := <-oldResponse; w.Code != http.StatusConflict {
		t.Fatalf("просроченный ответ был принят: HTTP %d %s", w.Code, w.Body)
	}
	s.cacheBookNotes(remoteID, oldList, listRevision)
	s.online.Store(false)
	if w := requestNote(http.MethodGet); w.Code != http.StatusNotFound {
		t.Fatalf("офлайн открылась удалённая заметка: HTTP %d %s", w.Code, w.Body)
	}
}
