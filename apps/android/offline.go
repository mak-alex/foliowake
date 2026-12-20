package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"libreshelf-android/internal/djvuandroid"
	"libreshelf-android/internal/pdfandroid"
	"libreshelf-android/internal/phononandroid"
	"libreshelf/book"
	"libreshelf/config"
	"libreshelf/format"
	"libreshelf/format/audio"
	"libreshelf/format/cbr"
	"libreshelf/format/djvu"
	"libreshelf/format/epub"
	"libreshelf/format/fb2"
	"libreshelf/format/mobi"
	"libreshelf/format/txt"
	"libreshelf/reader"
	"libreshelf/source"
)

const (
	offlineBookBytes  = 128 << 20
	offlineDiskBytes  = 1 << 30
	offlineCoverBytes = 4 << 20
	offlineReadAhead  = 24
)

type localLibrary struct {
	dir             string
	deviceDir       string
	profileKey      string
	mu              sync.Mutex
	books           map[string]localBook
	deviceBooks     map[string]localBook
	shelves         map[string]shelfSnapshot
	shelvesReady    bool
	shelfVersion    uint64
	study           localStudyLibrary
	studyErr        error
	opds            []source.Definition
	preferences     *config.Store
	reader          *reader.Manager
	formats         *format.Registry
	downloadSlot    chan struct{}
	audioDownloadMu sync.Mutex
	audioDownload   *offlineAudioJob
	wake            chan struct{}
	syncMu          sync.Mutex
	importActive    *deviceImportProgress
	importFailed    map[string]importFailure
	importsSent     int
	remoteMu        sync.Mutex
	readers         map[string]onlineReader
	audioMu         sync.Mutex
	audioFiles      map[string]nativeAudioEntry
	audioBytes      int64

	notesRevision uint64
}

type recordState struct {
	Status    string        `json:"status"`
	Position  book.Position `json:"position"`
	Favorite  bool          `json:"favorite"`
	Rating    int           `json:"rating"`
	UpdatedAt int64         `json:"updated_at"`
}

type localRecord struct {
	ID             string         `json:"id"`
	SourceID       string         `json:"source_id"`
	LibraryID      string         `json:"library_id,omitempty"`
	Metadata       book.Metadata  `json:"metadata"`
	Format         string         `json:"format"`
	SeriesAliases  []string       `json:"series_aliases,omitempty"`
	SeriesGroup    string         `json:"series_group,omitempty"`
	TextEncoding   string         `json:"text_encoding,omitempty"`
	Size           int64          `json:"size"`
	Location       source.Locator `json:"location"`
	Availability   string         `json:"availability"`
	IndexDeleted   bool           `json:"index_deleted,omitempty"`
	MetadataSource string         `json:"metadata_source"`
	CoverSource    string         `json:"cover_source"`
	MetadataState  string         `json:"metadata_state"`
	AddedAt        int64          `json:"added_at"`
	UpdatedAt      int64          `json:"updated_at"`
	State          recordState    `json:"state"`
	Downloaded     bool           `json:"downloaded,omitempty"`
	DeviceBook     bool           `json:"device_book,omitempty"`
	SearchRemoteID string         `json:"search_remote_id,omitempty"`
}

type localBook struct {
	Record            localRecord                `json:"record"`
	Bytes             int64                      `json:"bytes"`
	CoverMIME         string                     `json:"cover_mime,omitempty"`
	CoverChecked      bool                       `json:"cover_checked,omitempty"`
	Remote            recordState                `json:"remote"`
	Pending           bool                       `json:"pending,omitempty"`
	Conflict          bool                       `json:"conflict,omitempty"`
	Notes             json.RawMessage            `json:"notes,omitempty"`
	NoteChanges       map[string]localNoteChange `json:"note_changes,omitempty"`
	ImportName        string                     `json:"import_name,omitempty"`
	ImportTarget      string                     `json:"import_target,omitempty"`
	RemoteID          string                     `json:"remote_id,omitempty"`
	AnchorEquivalence *anchorEquivalence         `json:"anchor_equivalence,omitempty"`
}

func newOfflineSession(ctx context.Context, pair pairing, client *http.Client, dataDir string) (*readerSession, error) {
	return openOfflineSession(newReaderSession(ctx, pair, client), dataDir)
}

func openOfflineSession(s *readerSession, dataDir string) (*readerSession, error) {
	pair := s.pair
	originKey := "local"
	if pair.origin != nil {
		profile := pair.storageOrigin()
		if pair.accountID != "" {
			profile += "\x00" + pair.accountID
		}
		hash := sha256.Sum256([]byte(profile))
		originKey = hex.EncodeToString(hash[:])
	}
	local, err := openLocalLibrary(dataDir, originKey, pair.accountID != "" && !pair.device)
	if err != nil {
		s.close()
		return nil, err
	}
	s.local = local
	s.opdsHome = opdsHomeClient(s.client)
	s.opdsDownload = make(chan struct{}, 1)
	s.mux.HandleFunc("GET /android/status", s.localStatus)
	for _, method := range []string{"GET", "POST", "DELETE"} {
		s.mux.HandleFunc(method+" /android/audiobook-download/{id}", s.audioDownloadHTTP)
	}
	s.mux.HandleFunc("GET /android/nearby", s.nearbyHTTP)
	s.mux.HandleFunc("POST /android/nearby", s.nearbyHTTP)
	s.mux.HandleFunc("GET /android/discovery", s.localDiscovery)
	s.mux.HandleFunc("GET /android/series/order", s.localSeriesOrder)
	s.mux.HandleFunc("GET /android/share", s.share)
	s.mux.HandleFunc("POST /android/share", s.share)
	s.mux.HandleFunc("GET /android/conflicts", s.localConflicts)
	s.mux.HandleFunc("POST /android/conflicts/{id}", s.resolveLocalConflict)
	s.mux.HandleFunc("GET /android/narration", s.nativeNarration)
	s.mux.HandleFunc("POST /android/narration", s.nativeNarration)
	if phononandroid.Supported() {
		s.mux.HandleFunc("GET /android/narration-model", s.localShtormModelsHTTP)
		s.mux.HandleFunc("POST /android/narration-model", s.localShtormModelsHTTP)
	}
	stop, done := s.close, make(chan struct{})
	s.close = sync.OnceFunc(func() {
		stop()
		// Новая сессия прочитает тот же локальный манифест после завершения записи.
		s.nearbyJobs.wait()
		local.waitAudioDownload()
		<-done
		// Уже начатая запись конспекта должна завершиться до открытия новой сессии.
		local.mu.Lock()
		local.mu.Unlock()
		if s.opdsHome != s.client {
			s.opdsHome.CloseIdleConnections()
		}
		local.reader.Close()
	})
	go func() {
		defer close(done)
		if pair.origin == nil {
			return
		}
		if s.syncReady != nil {
			select {
			case <-s.syncReady:
			case <-s.ctx.Done():
				return
			}
		}
		timer := time.NewTicker(8 * time.Second)
		defer timer.Stop()
		nextShelf := time.Time{}
		nextCollections := time.Time{}
		wasOnline := false
		for {
			s.syncOffline()
			online := s.online.Load()
			if online && s.offlineWrites.Load() && (!wasOnline || time.Now().After(nextCollections)) {
				if s.refreshShelves() {
					nextCollections = time.Now().Add(time.Minute)
				} else {
					nextCollections = time.Now().Add(8 * time.Second)
				}
			}
			wasOnline = online
			if s.online.Load() && time.Now().After(nextShelf) {
				if s.prefetchReading() {
					nextShelf = time.Now().Add(time.Minute)
				}
			}
			select {
			case <-s.ctx.Done():
				return
			case <-timer.C:
			case <-local.wake:
			}
		}
	}()
	return s, nil
}

func openLocalLibrary(dataDir, key string, claimedOnly bool) (*localLibrary, error) {
	dir := filepath.Join(dataDir, "offline", key)
	deviceDir := filepath.Join(dataDir, "offline", "local")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	prefsPath := filepath.Join(dataDir, "reading-settings.json")
	if key != "local" {
		profilePath := filepath.Join(dir, "reading-settings.json")
		if _, err := os.Stat(profilePath); errors.Is(err, os.ErrNotExist) {
			// При первом входе переносим пользовательские предпочтения из старого общего файла.
			previous, err := config.Open(prefsPath)
			if err != nil {
				return nil, err
			}
			old := previous.Snapshot()
			settings := config.Default()
			settings.Appearance, settings.Reader, settings.Library = old.Appearance, old.Reader, old.Library
			data, err := json.Marshal(settings)
			if err != nil {
				return nil, err
			}
			if _, err := atomicOfflineFile(dir, filepath.Base(profilePath), strings.NewReader(string(data)), maxRequestBody); err != nil {
				return nil, err
			}
		} else if err != nil {
			return nil, err
		}
		prefsPath = profilePath
	}
	prefs, err := config.Open(prefsPath)
	if err != nil {
		return nil, err
	}
	shelves, err := readShelves(dir)
	if err != nil {
		return nil, err
	}
	l := &localLibrary{dir: dir, deviceDir: deviceDir, profileKey: key, preferences: prefs, books: map[string]localBook{}, deviceBooks: map[string]localBook{}, downloadSlot: make(chan struct{}, 1), wake: make(chan struct{}, 1), readers: map[string]onlineReader{}}
	l.shelvesReady = shelves != nil
	if shelves == nil {
		shelves = map[string]shelfSnapshot{}
	}
	l.shelves = shelves
	l.study, l.studyErr = readStudyLibrary(dir)
	l.opds = readOPDSCatalogs(dir)
	directories := []string{deviceDir}
	if dir != deviceDir {
		directories = append(directories, dir)
	}
	for _, base := range directories {
		if err := os.MkdirAll(base, 0700); err != nil {
			return nil, err
		}
		var savedBooks map[string]localBook
		saved, err := os.ReadFile(filepath.Join(base, "library.json"))
		if err == nil {
			if err := json.Unmarshal(saved, &savedBooks); err != nil || savedBooks == nil {
				return nil, errors.New("не удалось прочитать локальную библиотеку")
			}
			for id, item := range savedBooks {
				if base == deviceDir {
					l.deviceBooks[id] = item
					if item.ImportTarget != key && (claimedOnly || item.ImportTarget != "") {
						continue
					}
				}
				l.books[id] = item
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		for _, path := range []string{base, filepath.Join(base, "render")} {
			entries, err := os.ReadDir(path)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			for _, entry := range entries {
				name := entry.Name()
				if entry.IsDir() {
					continue
				}
				id, kind, _ := strings.Cut(name, ".")
				orphanAudio := path == base && validBookID(id) && format.IsAudio(kind) && savedBooks[id].Record.Format != kind
				if orphanAudio || strings.HasPrefix(name, ".pending-") || strings.HasPrefix(name, ".prepare-") || strings.HasPrefix(name, ".page-") {
					_ = os.Remove(filepath.Join(path, name))
				}
			}
		}
	}
	registry := format.NewRegistry()
	opts := format.Options{MaxFileBytes: offlineBookBytes}
	audioOpts := format.Options{MaxFileBytes: offlineDiskBytes}
	for _, handler := range []format.Handler{fb2.New(opts), epub.New(opts), mobi.New(opts), mobi.NewAZW3(opts), txt.New(opts), pdfandroid.New(opts), cbr.New(opts), cbr.NewCBZ(opts), audio.NewMP3(audioOpts), audio.NewM4B(audioOpts), audio.NewAlbum(audioOpts)} {
		if err := registry.Register(handler); err != nil {
			return nil, err
		}
	}
	if decoder, err := djvuandroid.NewDecoder(); err == nil {
		if program, err := decoder.Program(); err == nil && program != "" {
			handler, err := djvu.NewExecutable(opts, program)
			if err == nil {
				if err := registry.Register(handler); err != nil {
					return nil, err
				}
			}
		}
	}
	l.formats = registry
	l.reader, err = reader.New(registry, source.NewResolver(source.ResolveOptions{MaxBytes: offlineBookBytes}), reader.Options{
		CacheDir: filepath.Join(dir, "render"), MaxFileBytes: offlineBookBytes, MaxCacheBytes: 256 << 20, MaxDocuments: 2,
	})
	return l, err
}

func validBookID(id string) bool {
	if len(id) != 32 || strings.ToLower(id) != id {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func localBookName(id, kind string) string {
	if validBookID(id) {
		switch kind {
		case "fb2", "epub", "mobi", "azw", "prc", "azw3", "kf8", "txt", "pdf", "djvu", "cbr", "cbz", "mp3", "m4b", "audiobook", "cover":
			return id + "." + kind
		}
	}
	return ""
}

func (l *localLibrary) get(id string) (localBook, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.books[id]
	return b, ok
}

func (l *localLibrary) setLocked(id string, b localBook) error {
	return l.setLockedContext(context.Background(), id, b)
}

func (l *localLibrary) setLockedContext(ctx context.Context, id string, b localBook) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	previous, had := l.books[id]
	previousDevice, hadDevice := l.deviceBooks[id]
	l.books[id] = b
	shard := l.deviceBooks
	if b.Record.DeviceBook {
		l.deviceBooks[id] = b
	} else {
		shard = make(map[string]localBook)
		for key, item := range l.books {
			if !item.Record.DeviceBook {
				shard[key] = item
			}
		}
	}
	serialized, err := json.Marshal(shard)
	if err == nil {
		_, err = atomicOfflineFileContext(ctx, l.bookDir(b.Record), "library.json", strings.NewReader(string(serialized)), int64(len(serialized)))
	}
	if err != nil {
		if had {
			l.books[id] = previous
		} else {
			delete(l.books, id)
		}
		if b.Record.DeviceBook && hadDevice {
			l.deviceBooks[id] = previousDevice
		} else if b.Record.DeviceBook {
			delete(l.deviceBooks, id)
		}
	}
	return err
}

func (l *localLibrary) bookDir(book localRecord) string {
	if book.DeviceBook {
		return l.deviceDir
	}
	return l.dir
}

func atomicOfflineFile(dir, name string, input io.Reader, limit int64) (int64, error) {
	return atomicOfflineFileContext(context.Background(), dir, name, input, limit)
}

func atomicOfflineFileContext(ctx context.Context, dir, name string, input io.Reader, limit int64) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	f, err := os.CreateTemp(dir, ".pending-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(f.Name())
	n, err := io.Copy(f, io.LimitReader(input, limit+1))
	if err == nil && (n <= 0 || n > limit) {
		err = errors.New("книга превышает доступное место или файл пуст")
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return n, os.Rename(f.Name(), filepath.Join(dir, name))
}

func (l *localLibrary) localPath(b localBook) string {
	name := localBookName(b.Record.ID, b.Record.Format)
	if name == "" || b.Bytes == 0 {
		return ""
	}
	p := filepath.Join(l.bookDir(b.Record), name)
	if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() || info.Size() != b.Bytes {
		return ""
	}
	return p
}

func (s *readerSession) upstream(ctx context.Context, method, path, query string, body io.Reader) (*http.Response, error) {
	return s.upstreamWithClient(ctx, s.client, method, path, query, body)
}

func (s *readerSession) upstreamWithClient(ctx context.Context, client *http.Client, method, path, query string, body io.Reader) (*http.Response, error) {
	req, err := s.newRequest(ctx, method, path, query, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-LibreShelf-Client", "android")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(req)
	// An endpoint error does not establish that the authenticated home server is offline.
	if s.local != nil && ctx.Err() == nil && !transportTimedOut(err) && (err != nil || response.StatusCode < 500) {
		s.online.Store(err == nil && response.StatusCode != http.StatusUnauthorized)
	}
	return response, err
}

func (s *readerSession) fetchJSON(ctx context.Context, path, query string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	r, err := s.upstream(ctx, http.MethodGet, path, query, nil)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("сервер вернул HTTP %d", r.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(out)
}
