package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"libreshelf/format"
	"libreshelf/source"
	"libreshelf/source/opds"
)

const (
	opdsCatalogFile = "opds.json"
	maxOPDSCatalogs = 128
	maxOPDSSnapshot = 1 << 20
)

func opdsHomeClient(client *http.Client) *http.Client {
	if client == nil {
		return nil
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		return client
	}
	transport = transport.Clone()
	// Сервер отвечает после полной загрузки файла и сохранения в архив.
	transport.ResponseHeaderTimeout = 75 * time.Second
	copy := *client
	copy.Transport = transport
	return &copy
}

func (s *readerSession) serveOPDS(w http.ResponseWriter, r *http.Request) bool {
	acquire := r.Pattern == "POST /api/v1/sources/{id}/acquire"
	if !acquire && r.Pattern != "GET /api/v1/sources/{id}/browse" {
		return false
	}
	var body []byte
	if acquire {
		var err error
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
		if err != nil {
			offlineError(w, http.StatusBadRequest, "invalid_request", "Не удалось прочитать запрос загрузки книги")
			return true
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()

	if s.pair.origin != nil && (s.online.Load() || acquire) {
		var input io.Reader
		if acquire {
			input = bytes.NewReader(body)
		}
		remote, err := s.newRequest(ctx, r.Method, r.URL.Path, r.URL.RawQuery, input)
		if err == nil {
			remote.Header.Set("X-LibreShelf-Client", "android")
			if acquire {
				remote.Header.Set("Content-Type", "application/json")
			}
			reply, err := s.opdsHome.Do(remote)
			if err == nil {
				defer reply.Body.Close()
				s.forwardOPDSReply(w, r, reply, acquire)
				return true
			}
		} else if !isLegacyHTTPConnectionError(err) {
			offlineError(w, http.StatusBadRequest, "invalid_request", "Не удалось подготовить запрос OPDS")
			return true
		}
		if ctx.Err() != nil {
			offlineError(w, http.StatusBadGateway, "server_unavailable", "Не удалось дождаться ответа домашнего сервера")
			return true
		}
		s.online.Store(false)
	}

	def, ok := s.local.opdsSource(r.PathValue("id"))
	if !ok {
		offlineError(w, http.StatusServiceUnavailable, "opds_unavailable", "Для доступа с устройства откройте этот каталог при подключённом домашнем сервере")
		return true
	}
	if acquire {
		s.saveOPDSOnDevice(ctx, w, def, body)
		return true
	}
	s.browseOPDSOnDevice(ctx, w, r, def)
	return true
}

func (s *readerSession) forwardOPDSReply(w http.ResponseWriter, r *http.Request, reply *http.Response, acquire bool) {
	if reply.StatusCode == http.StatusUnauthorized {
		s.online.Store(false)
		offlineError(w, http.StatusForbidden, "session_expired", "Сеанс доступа истёк. Подключитесь к серверу заново")
		return
	}
	if reply.StatusCode >= 300 && reply.StatusCode < 400 {
		offlineError(w, http.StatusBadGateway, "server_unavailable", "Сервер вернул перенаправление")
		return
	}
	s.online.Store(true)
	w.Header().Set("Content-Type", reply.Header.Get("Content-Type"))
	query := r.URL.Query()
	if !acquire && reply.StatusCode == http.StatusOK && !query.Has("q") && query.Get("url") == "" {
		// Подключённый профиль получает исходный адрес из подтверждённой корневой страницы.
		var prefix bytes.Buffer
		cacheable := io.TeeReader(io.LimitReader(reply.Body, 4<<20), &prefix)
		var feed struct {
			Title string `json:"title"`
			URL   string `json:"url"`
		}
		if json.NewDecoder(cacheable).Decode(&feed) == nil {
			s.local.observeOPDSRoot(r.PathValue("id"), feed.Title, feed.URL)
		}
		w.WriteHeader(reply.StatusCode)
		_, _ = io.Copy(w, io.MultiReader(&prefix, reply.Body))
		return
	}
	w.WriteHeader(reply.StatusCode)
	_, _ = io.Copy(w, reply.Body)
}

func (s *readerSession) browseOPDSOnDevice(ctx context.Context, w http.ResponseWriter, r *http.Request, def source.Definition) {
	ctx, err := source.WithHTTPOrigin(ctx, def.URL)
	if err != nil {
		offlineError(w, http.StatusBadRequest, "opds_unavailable", err.Error())
		return
	}
	provider := opds.New()
	args := r.URL.Query()
	var feed source.Feed
	if args.Has("q") {
		feed, err = provider.Search(ctx, def, args.Get("q"), args.Get("mode"))
	} else {
		feed, err = provider.Browse(ctx, def, args.Get("url"))
	}
	if err != nil {
		offlineError(w, http.StatusBadGateway, "opds_unavailable", err.Error())
		return
	}
	offlineJSON(w, http.StatusOK, feed)
}

func (s *readerSession) saveOPDSOnDevice(ctx context.Context, w http.ResponseWriter, def source.Definition, body []byte) {
	var entry source.Entry
	if err := json.Unmarshal(body, &entry); err != nil {
		offlineError(w, http.StatusBadRequest, "invalid_request", "Не удалось прочитать сведения о публикации")
		return
	}
	id, err := s.acquireLocalOPDS(ctx, def, entry)
	if err != nil {
		offlineError(w, http.StatusBadGateway, "opds_download_failed", err.Error())
		return
	}
	saved, _ := s.local.get(id)
	offlineJSON(w, http.StatusOK, saved.Record.withSeriesGroup())
}

func (s *readerSession) acquireLocalOPDS(ctx context.Context, def source.Definition, entry source.Entry) (string, error) {
	ctx, err := source.WithOPDSAcquisition(ctx, def)
	if err != nil {
		return "", err
	}
	address, err := source.RequestHTTPURL(ctx, entry.Location.URL)
	if err != nil {
		return "", err
	}
	select {
	case s.opdsDownload <- struct{}{}:
		defer func() { <-s.opdsDownload }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	l := s.local
	limit := l.freeSpace()
	if limit <= 0 || entry.Size > limit {
		return "", errors.New("недостаточно места для книги на устройстве")
	}
	resolver := source.NewResolver(source.ResolveOptions{MaxBytes: limit, MaxDownloadBytes: limit})
	defer resolver.Close()
	input, err := resolver.Open(ctx, source.Locator{URL: address.String()})
	if err != nil {
		return "", err
	}
	defer input.Close()

	handler, err := l.formats.ForFormat(entry.Format)
	if err != nil {
		handler, _ = l.formats.ForPath(address.Path)
	}
	filename, err := stageOPDSPublication(ctx, l.dir, input, limit)
	if err != nil {
		return "", err
	}
	defer os.Remove(filename)
	content, handler, err := unwrapLocalOPDS(ctx, l, filename, handler, limit)
	if err != nil {
		return "", err
	}
	if content != filename {
		defer os.Remove(content)
	}
	if handler == nil {
		return "", errors.New("формат книги OPDS не поддерживается на устройстве")
	}
	name := strings.TrimSpace(entry.Metadata.Title)
	if name == "" {
		name = strings.TrimSuffix(path.Base(address.Path), path.Ext(address.Path))
	}
	id, _, err := s.importLocalBook(ctx, content, name+"."+handler.ID(), entry.Metadata, false)
	return id, err
}

func stageOPDSPublication(ctx context.Context, dir string, input io.Reader, limit int64) (string, error) {
	tmp, err := os.CreateTemp(dir, ".pending-opds-*")
	if err != nil {
		return "", err
	}
	n, err := io.Copy(tmp, source.LimitReadCloser(ctx, io.NopCloser(input), limit))
	err = errors.Join(err, tmp.Close())
	if err != nil || n == 0 {
		_ = os.Remove(tmp.Name())
		if err == nil {
			err = errors.New("каталог вернул пустой файл")
		}
		return "", err
	}
	return tmp.Name(), nil
}

func unwrapLocalOPDS(ctx context.Context, l *localLibrary, filename string, handler format.Handler, limit int64) (string, format.Handler, error) {
	archive, err := zip.OpenReader(filename)
	if errors.Is(err, zip.ErrFormat) {
		return filename, handler, nil
	}
	if err != nil {
		return "", nil, err
	}
	defer archive.Close()
	const maxEntries = 100000
	member, detected, err := l.formats.SelectOPDSArchiveMember(ctx, &archive.Reader, handler, maxEntries, limit)
	if err != nil || member == nil {
		return filename, detected, err
	}
	input, err := member.Open()
	if err != nil {
		return "", nil, err
	}
	defer input.Close()
	content, err := stageOPDSPublication(ctx, l.dir, input, limit)
	return content, detected, err
}

func readOPDSCatalogs(dir string) []source.Definition {
	file, err := os.Open(filepath.Join(dir, opdsCatalogFile))
	if errors.Is(err, os.ErrNotExist) {
		return []source.Definition{source.DefaultOPDS()}
	}
	if err != nil {
		return nil
	}
	defer file.Close()
	var items []source.Definition
	if json.NewDecoder(io.LimitReader(file, maxOPDSSnapshot)).Decode(&items) != nil || len(items) > maxOPDSCatalogs {
		return nil
	}
	return items
}

func (l *localLibrary) opdsSource(id string) (source.Definition, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, item := range l.opds {
		if item.ID == id && item.URL != "" {
			return item, true
		}
	}
	return source.Definition{}, false
}

func (l *localLibrary) cacheOPDSCatalogs(response []byte) {
	var list struct {
		Items []source.Definition `json:"items"`
	}
	if json.Unmarshal(response, &list) != nil || list.Items == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	items := make([]source.Definition, 0, min(len(list.Items), maxOPDSCatalogs))
	for _, def := range list.Items {
		if def.Kind != "opds" || !def.Enabled || def.ID == "" {
			continue
		}
		if def.URL == "" {
			for _, saved := range l.opds {
				if saved.ID == def.ID {
					def.URL = saved.URL
					break
				}
			}
		}
		if def.URL != "" {
			if _, err := source.ValidateHTTPURL(def.URL); err != nil {
				continue
			}
		}
		items = append(items, source.Definition{ID: def.ID, Kind: "opds", Name: def.Name, URL: def.URL, Enabled: true})
		if len(items) == maxOPDSCatalogs {
			break
		}
	}
	l.writeOPDSCatalogs(items)
}

func (l *localLibrary) observeOPDSRoot(id, name, address string) {
	if _, err := source.ValidateHTTPURL(address); err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	items := append([]source.Definition(nil), l.opds...)
	for i, def := range items {
		if def.ID != id {
			continue
		}
		if def.URL == "" {
			items[i].URL = address
			l.writeOPDSCatalogs(items)
		}
		return
	}
	if len(items) < maxOPDSCatalogs {
		l.writeOPDSCatalogs(append(items, source.Definition{ID: id, Name: name, Kind: "opds", URL: address, Enabled: true}))
	}
}

func (l *localLibrary) writeOPDSCatalogs(items []source.Definition) {
	data, err := json.Marshal(items)
	if err != nil || len(data) > maxOPDSSnapshot {
		return
	}
	previous, _ := json.Marshal(l.opds)
	if bytes.Equal(previous, data) {
		return
	}
	if _, err := atomicOfflineFile(l.dir, opdsCatalogFile, bytes.NewReader(data), maxOPDSSnapshot); err == nil {
		l.opds = items
	}
}

func (l *localLibrary) offlineOPDSSources() []source.Definition {
	l.mu.Lock()
	defer l.mu.Unlock()
	result := []source.Definition{}
	for _, def := range l.opds {
		if def.URL != "" {
			result = append(result, def)
		}
	}
	return result
}
