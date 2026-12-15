package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/source"
)

func (s *readerSession) prefetchReading() bool {
	if s.local.audioDownloading() {
		return true
	}
	var page struct {
		Items []localRecord `json:"items"`
	}
	if err := s.fetchJSON(s.ctx, "/api/v1/reading/continue", "limit="+strconv.Itoa(offlineReadAhead), &page); err != nil {
		return true
	}
	for _, record := range page.Items {
		if err := s.ctx.Err(); err != nil {
			return true
		}
		if record.Location.URL != "" || localBookName(record.ID, record.Format) == "" {
			continue
		}
		if saved, ok := s.local.get(record.ID); ok && s.local.localPath(saved) != "" {
			s.observeRemote(record)
			if len(saved.Notes) == 0 {
				s.saveBookCover(s.ctx, record.ID)
				s.saveBookNotes(s.ctx, record.ID)
			}
			continue
		}
		if saved, ok := s.local.equivalentCopy(record.ID); ok {
			s.observeRemote(record)
			if len(saved.Notes) == 0 {
				s.saveBookNotes(s.ctx, record.ID)
			}
			continue
		}
		if _, err := s.obtainBook(s.ctx, record.ID, &record); err == nil {
			s.saveBookCover(s.ctx, record.ID)
			s.saveBookNotes(s.ctx, record.ID)
			return false
		}
	}
	return true
}

func (s *readerSession) obtainBook(ctx context.Context, id string, record *localRecord) (localBook, error) {
	return s.saveOfflineBook(ctx, id, record, nil)
}

func (s *readerSession) saveOfflineBook(ctx context.Context, id string, record *localRecord, audio *offlineAudioJob) (localBook, error) {
	if !validBookID(id) {
		return localBook{}, errors.New("некорректный идентификатор книги")
	}
	l := s.local
	if saved, ok := l.get(id); ok && l.localPath(saved) != "" {
		return saved, nil
	}
	if s.pair.origin == nil {
		return localBook{}, errors.New("книга ещё не сохранена на устройстве")
	}
	var downloaded localRecord
	if record == nil {
		if err := s.fetchJSON(ctx, "/api/v1/books/"+id, "", &downloaded); err != nil {
			return localBook{}, errors.New("книга ещё не сохранена на устройстве")
		}
	} else {
		downloaded = *record
	}
	name := localBookName(id, downloaded.Format)
	if id != downloaded.ID || name == "" || downloaded.Location.URL != "" {
		return localBook{}, errors.New("сервер не предоставил файл книги")
	}
	handler, err := l.formats.ForFormat(downloaded.Format)
	if err != nil {
		return localBook{}, err
	}
	if audio != nil && !format.IsAudio(downloaded.Format) {
		return localBook{}, errors.New("офлайн можно сохранить только аудиокнигу")
	}
	if audio == nil && (downloaded.Size > offlineBookBytes || l.audioDownloading()) {
		if format.IsAudio(downloaded.Format) {
			return localBook{}, errOpenRemoteAudiobook
		}
		return localBook{}, errors.New("файл пока недоступен на устройстве")
	}
	select {
	case l.downloadSlot <- struct{}{}:
		defer func() { <-l.downloadSlot }()
	case <-ctx.Done():
		return localBook{}, ctx.Err()
	}
	if saved, ok := l.get(id); ok && l.localPath(saved) != "" {
		return saved, nil
	}
	limit := l.freeSpace()
	client := s.client
	if audio != nil {
		limit = l.remainingSpace()
		client = s.audioClient
	}
	if limit <= 0 || downloaded.Size > limit {
		return localBook{}, errors.New("недостаточно места в локальной библиотеке")
	}
	if audio != nil && downloaded.Size > 0 {
		audio.total.Store(downloaded.Size)
		if err := checkAudioDiskSpace(l.dir, downloaded.Size); err != nil {
			return localBook{}, err
		}
	}
	result, err := s.upstreamWithClient(ctx, client, http.MethodGet, "/api/v1/books/"+id+"/download", "", nil)
	if err != nil {
		return localBook{}, err
	}
	defer result.Body.Close()
	if result.StatusCode != http.StatusOK || result.ContentLength > limit {
		return localBook{}, errors.New("сервер не предоставил файл книги или превышен лимит размера")
	}
	var input io.Reader = result.Body
	if audio != nil {
		size := result.ContentLength
		if downloaded.Size > 0 {
			if size >= 0 && size != downloaded.Size {
				return localBook{}, errors.New("размер файла изменился на сервере")
			}
			size = downloaded.Size
		}
		if size <= 0 {
			return localBook{}, errors.New("сервер не сообщил размер аудиокниги")
		}
		if err := checkAudioDiskSpace(l.dir, size); err != nil {
			return localBook{}, err
		}
		limit = size
		audio.total.Store(size)
		input = audioDownloadReader{ctx: ctx, body: result.Body, size: size, job: audio}
	}
	n, err := atomicOfflineFileContext(ctx, l.dir, name, input, limit)
	if err != nil {
		return localBook{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(filepath.Join(l.dir, name))
		}
	}()
	if audio != nil {
		if _, err := handler.Inspect(ctx, filepath.Join(l.dir, name)); err != nil {
			return localBook{}, fmt.Errorf("не удалось проверить сохранённую аудиокнигу: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return localBook{}, err
	}
	downloaded.Location.Path, downloaded.Location.Archive = "", ""
	downloaded.Location.Member, downloaded.Location.URL = "", ""
	downloaded.Availability, downloaded.Downloaded, downloaded.DeviceBook = "present", true, false
	b := localBook{Record: downloaded, Bytes: n, Remote: downloaded.State}
	l.mu.Lock()
	if previous, ok := l.books[id]; ok && previous.Pending {
		b.Record.State = previous.Record.State
		b.Remote, b.Pending, b.Conflict = previous.Remote, previous.Pending, previous.Conflict
	}
	err = l.setLockedContext(ctx, id, b)
	l.mu.Unlock()
	if err != nil {
		return localBook{}, err
	}
	committed = true
	return b, nil
}

func (s *readerSession) saveBookCover(ctx context.Context, id string) {
	if saved, ok := s.local.get(id); !ok || saved.CoverMIME != "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	r, err := s.upstream(ctx, http.MethodGet, "/api/v1/books/"+id+"/cover", "", nil)
	if err != nil {
		return
	}
	defer r.Body.Close()
	mime := r.Header.Get("Content-Type")
	switch mime {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
	default:
		return
	}
	if r.StatusCode != http.StatusOK {
		return
	}
	l := s.local
	if _, err = atomicOfflineFile(l.dir, localBookName(id, "cover"), r.Body, offlineCoverBytes); err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if b, ok := l.books[id]; ok {
		b.CoverMIME = mime
		_ = l.setLocked(id, b)
	}
}

func (l *localLibrary) freeSpace() int64 {
	return min(l.remainingSpace(), offlineBookBytes)
}

func (l *localLibrary) remainingSpace() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	free := int64(offlineDiskBytes)
	for _, b := range l.deviceBooks {
		free -= b.Bytes
	}
	for _, b := range l.books {
		if !b.Record.DeviceBook {
			free -= b.Bytes
		}
	}
	return free
}

func (s *readerSession) importLocal(ctx context.Context, path, name string) (string, error) {
	id, _, err := s.importLocalBook(ctx, path, name, book.Metadata{}, false)
	return id, err
}

func (s *readerSession) importLocalBook(ctx context.Context, path, name string, opds book.Metadata, reuseDownload bool) (string, bool, error) {
	if s.local == nil {
		return "", false, errors.New("локальная библиотека недоступна")
	}
	if name == "" {
		name = filepath.Base(path)
	}
	l := s.local
	handler, err := l.formats.ForPath(name)
	if err != nil {
		return "", false, err
	}
	input, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > offlineBookBytes {
		return "", false, errors.New("файл отсутствует, пуст или превышает ограничение размера")
	}
	select {
	case l.downloadSlot <- struct{}{}:
		defer func() { <-l.downloadSlot }()
	case <-ctx.Done():
		return "", false, ctx.Err()
	}
	digest := sha256.New()
	_, _ = io.WriteString(digest, "libreshelf-device\x00")
	var contents io.Writer = digest
	var unlinkedDigest hash.Hash
	if s.pair.origin != nil {
		_, _ = io.WriteString(digest, l.profileKey+"\x00")
		unlinkedDigest = sha256.New()
		_, _ = io.WriteString(unlinkedDigest, "libreshelf-device\x00")
		contents = io.MultiWriter(digest, unlinkedDigest)
	}
	readBytes, err := io.Copy(contents, source.LimitReadCloser(ctx, input, offlineBookBytes))
	if err != nil {
		return "", false, err
	}
	if readBytes != info.Size() {
		return "", false, errors.New("файл книги изменился во время импорта")
	}
	id := hex.EncodeToString(digest.Sum(nil)[:16])
	if saved, ok := l.get(id); ok && l.localPath(saved) != "" {
		return id, true, nil
	}
	if unlinkedDigest != nil {
		unlinkedID := hex.EncodeToString(unlinkedDigest.Sum(nil)[:16])
		if saved, ok := l.get(unlinkedID); ok && l.localPath(saved) != "" {
			return unlinkedID, true, nil
		}
		if reuseDownload {
			copyID, err := l.matchDownloadedBook(ctx, input, handler.ID(), info.Size())
			if copyID != "" || err != nil {
				return copyID, copyID != "", err
			}
		}
	}
	if _, err = input.Seek(0, io.SeekStart); err != nil {
		return "", false, err
	}
	if info.Size() > l.freeSpace() {
		return "", false, errors.New("закончился объём, выделенный для книг на устройстве")
	}
	var metadata book.Metadata
	var cover book.Resource
	inspector, inspectCover := handler.(coverInspector)
	if inspectCover {
		metadata, cover, err = inspector.InspectWithCover(ctx, path, offlineCoverBytes)
		cover = checkedOfflineCover(cover)
		metadata.CoverID = cover.ID
	} else {
		metadata, err = handler.Inspect(ctx, path)
	}
	if err != nil {
		return "", false, fmt.Errorf("не удалось прочитать книгу: %w", err)
	}
	if err = ctx.Err(); err != nil {
		return "", false, err
	}
	n := localBookName(id, handler.ID())
	limit := l.freeSpace()
	bytes, err := atomicOfflineFileContext(ctx, l.deviceDir, n, source.LimitReadCloser(ctx, input, limit+1), limit)
	if err != nil {
		return "", false, err
	}
	if handler.ID() == "txt" || handler.ID() == "djvu" {
		metadata.Title = cmp.Or(opds.Title, strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)))
	}
	if metadata.Title == "" {
		metadata.Title = name
		if format.IsComic(handler.ID()) {
			metadata.Title = strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
		}
		if opds.Title != "" {
			metadata.Title = opds.Title
		}
	}
	if len(metadata.Authors) == 0 {
		metadata.Authors = opds.Authors
	}
	if format.IsComic(handler.ID()) {
		inferred := book.InferComicFilename(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)))
		if metadata.Series == "" {
			metadata.Series = inferred.Series
		}
		if metadata.SeriesVolume == "" {
			metadata.SeriesVolume = inferred.SeriesVolume
		}
		if metadata.SeriesNumber == "" && metadata.SeriesIndex <= 0 {
			metadata.SeriesNumber, metadata.SeriesIndex = inferred.SeriesNumber, inferred.SeriesIndex
		}
	}
	if metadata.Description == "" {
		metadata.Description = opds.Description
	}
	b := localBook{Bytes: bytes, ImportName: filepath.Base(name), Remote: recordState{Status: "unread"}, Record: localRecord{ID: id, Format: handler.ID(), Metadata: metadata, Availability: "present", Downloaded: true, DeviceBook: true,
		Size: bytes, AddedAt: time.Now().UnixMilli(), State: recordState{Status: "unread"}}}
	if s.pair.origin != nil {
		b.ImportTarget = l.profileKey
	}
	if inspectCover {
		l.storeOfflineCover(&b, cover)
	}
	l.mu.Lock()
	err = l.setLockedContext(ctx, id, b)
	l.mu.Unlock()
	if err != nil {
		_ = os.Remove(filepath.Join(l.deviceDir, n))
		if b.CoverMIME != "" {
			_ = os.Remove(filepath.Join(l.deviceDir, localBookName(id, "cover")))
		}
		return "", false, err
	}
	s.wakeOffline()
	return id, false, nil
}

func (l *localLibrary) matchDownloadedBook(ctx context.Context, input *os.File, kind string, size int64) (string, error) {
	l.mu.Lock()
	var candidates []localRecord
	for _, cached := range l.books {
		record := cached.Record
		if record.Downloaded && !record.DeviceBook && cached.Bytes == size && record.Format == kind && validBookID(record.ID) {
			candidates = append(candidates, record)
		}
	}
	l.mu.Unlock()
	if len(candidates) == 0 {
		return "", nil
	}
	slices.SortFunc(candidates, func(a, b localRecord) int {
		if recent := cmp.Compare(b.State.UpdatedAt, a.State.UpdatedAt); recent != 0 {
			return recent
		}
		return strings.Compare(a.ID, b.ID)
	})
	cache, err := os.OpenRoot(l.dir)
	if err != nil {
		return "", ctx.Err()
	}
	defer cache.Close()
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		saved, err := cache.Open(localBookName(candidate.ID, kind))
		if err != nil {
			continue
		}
		identical, err := sameDownloadedBytes(ctx, input, saved, size)
		_ = saved.Close()
		if err != nil {
			return "", err
		}
		if identical {
			return candidate.ID, nil
		}
	}
	return "", ctx.Err()
}

func sameDownloadedBytes(ctx context.Context, input, saved *os.File, size int64) (bool, error) {
	before, err := saved.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() != size {
		return false, nil
	}
	var received, downloaded [32 << 10]byte
	for offset := int64(0); offset < size; {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		chunk := min(int64(len(received)), size-offset)
		if _, err := input.ReadAt(received[:chunk], offset); err != nil {
			return false, err
		}
		if _, err := saved.ReadAt(downloaded[:chunk], offset); err != nil || !bytes.Equal(received[:chunk], downloaded[:chunk]) {
			return false, nil
		}
		offset += chunk
	}
	info, err := input.Stat()
	if err != nil {
		return false, err
	}
	if info.Size() != size {
		return false, errors.New("полученный файл изменился во время сравнения")
	}
	after, err := saved.Stat()
	return err == nil && after.Size() == size && after.ModTime().Equal(before.ModTime()), ctx.Err()
}

func (s *readerSession) saveBookNotes(ctx context.Context, id string) {
	revision := s.local.currentNotesRevision()
	var notes json.RawMessage
	if err := s.fetchJSON(ctx, "/api/v1/books/"+id+"/annotations", "", &notes); err != nil {
		return
	}
	s.cacheBookNotes(id, notes, revision)
}

func (s *readerSession) cacheBookNotes(id string, notes []byte, revision uint64) {
	var page annotationPage
	if err := json.Unmarshal(notes, &page); err != nil {
		return
	}
	l := s.local
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.notesRevision != revision {
		return
	}
	for key, b := range l.books {
		if b.remoteID() != id || len(b.NoteChanges) != 0 {
			continue
		}
		items := slices.Clone(page.Items)
		cards := localReviewCards(b)
		for index := range items {
			items[index] = b.localNote(items[index])
			// Старый сервер возвращает заметку без локально сохранённой карточки.
			if items[index].Review == nil {
				items[index].Review = cards[items[index].ID]
			}
		}
		b.Notes, _ = json.Marshal(annotationPage{Items: items})
		_ = l.setLocked(key, b)
	}
}
