// Package reader подготавливает ресурсы и управляет ограниченными сессиями чтения.
package reader

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/source"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	maxPageBytes = 64 << 20
	maxSessions  = 128
)

// Options ограничивает кэш и число одновременно удерживаемых документов.
type Options struct {
	PDFOCRDir     string
	CacheDir      string
	MaxFileBytes  int64
	MaxCacheBytes int64
	MaxDocuments  int
}

// Session объединяет неизменяемый документ с подготовленным физическим файлом.
type Session struct {
	ID             string
	ProfileID      string
	BookID         string
	Document       *book.Document
	Path           string
	Handler        format.Handler
	LastUsed       time.Time
	fileBytes      int64
	encoding       string
	localAudioFile os.FileInfo
}

// PreparedFile закрепляет конкретный файл; значение нельзя копировать после использования.
type PreparedFile struct {
	Path    string
	once    sync.Once
	release func()
}

// Close освобождает закрепление; повторное закрытие не изменяет состояние кэша.
func (p *PreparedFile) Close() error {
	if p != nil {
		p.once.Do(func() {
			if p.release != nil {
				p.release()
			}
		})
	}
	return nil
}

type filePin struct {
	references int
	bytes      int64
}

// ErrCacheBusy является временной нехваткой бюджета; состояние исходной книги не повреждено.
var ErrCacheBusy = errors.New("кэш занят текущими операциями; завершите их или увеличьте размер кэша")

// Manager не зависит от каталога: привязку к пользовательскому BookID задаёт прикладной слой.
type Manager struct {
	mu            sync.Mutex
	cacheMu       sync.Mutex
	registry      *format.Registry
	resolver      source.Resolver
	options       Options
	sessions      map[string]*Session
	leases        map[string]filePin
	prepareSlots  chan struct{}
	renderSlots   chan struct{}
	pageTextSlot  chan struct{}
	ocrSlot       chan struct{}
	pdfExportSlot chan struct{}
	openSlots     chan struct{}
	inspectSlots  chan struct{}
	metadataSlots chan struct{}
}

// New создаёт менеджер с явными внешними зависимостями.
func New(registry *format.Registry, resolver source.Resolver, opts Options) (*Manager, error) {
	if registry == nil || resolver == nil {
		return nil, errors.New("обработчики и источник ресурсов обязательны")
	}
	if opts.MaxFileBytes <= 0 {
		opts.MaxFileBytes = 128 << 20
	}
	if opts.MaxCacheBytes <= 0 {
		opts.MaxCacheBytes = 512 << 20
	}
	if opts.MaxCacheBytes < opts.MaxFileBytes {
		return nil, errors.New("кэш документов должен вмещать хотя бы один максимальный файл")
	}
	if opts.MaxDocuments <= 0 {
		opts.MaxDocuments = 3
	}
	if err := os.MkdirAll(opts.CacheDir, 0700); err != nil {
		return nil, err
	}
	return &Manager{registry: registry, resolver: resolver, options: opts,
		sessions: map[string]*Session{}, leases: map[string]filePin{},
		prepareSlots: make(chan struct{}, 3), renderSlots: make(chan struct{}, 2),
		pageTextSlot: make(chan struct{}, 1), ocrSlot: make(chan struct{}, 1), pdfExportSlot: make(chan struct{}, 1),
		openSlots: make(chan struct{}, 1), inspectSlots: make(chan struct{}, 1),
		metadataSlots: make(chan struct{}, 3)}, nil
}

// Acquire создаёт ограниченную копию и закрепляет её до вызова Close у результата.
func (m *Manager) Acquire(ctx context.Context, loc source.Locator, formatID string) (*PreparedFile, error) {
	return m.acquire(ctx, loc, formatID, true)
}

// AcquirePreservingSessions закрепляет копию до Close, сохраняя открытые книги.
func (m *Manager) AcquirePreservingSessions(ctx context.Context, loc source.Locator, formatID string) (*PreparedFile, error) {
	return m.acquire(ctx, loc, formatID, false)
}

func (m *Manager) acquire(ctx context.Context, loc source.Locator, formatID string, evictSessions bool) (*PreparedFile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	extension := strings.ToLower(strings.TrimPrefix(formatID, "."))
	if extension == "" {
		extension = strings.TrimPrefix(filepath.Ext(loc.Member), ".")
		if extension == "" {
			extension = strings.TrimPrefix(filepath.Ext(loc.Path), ".")
		}
	}
	if !safeExtension(extension) {
		return nil, errors.New("неподдерживаемое расширение ресурса")
	}
	cachedPath := ""
	if loc.URL != "" {
		sum := sha256.Sum256([]byte(loc.URL))
		cachedPath = filepath.Join(m.options.CacheDir, hex.EncodeToString(sum[:])+"."+extension)
		if file, found, err := m.cachedFile(ctx, cachedPath, evictSessions); found || err != nil {
			return file, err
		}
	}
	select {
	case m.prepareSlots <- struct{}{}:
		defer func() { <-m.prepareSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if cachedPath != "" {
		if file, found, err := m.cachedFile(ctx, cachedPath, evictSessions); found || err != nil {
			return file, err
		}
	}
	input, err := m.resolver.Open(ctx, loc)
	if err != nil {
		return nil, err
	}
	defer input.Close()
	output, err := os.CreateTemp(m.options.CacheDir, ".prepare-*")
	if err != nil {
		return nil, err
	}
	temporary := output.Name()
	defer os.Remove(temporary)
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(output, hash), io.LimitReader(contextReader{ctx, input}, m.options.MaxFileBytes+1))
	if err == nil && n > m.options.MaxFileBytes {
		err = errors.New("файл превышает ограничение размера")
	}
	closeErr := output.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if n == 0 {
		return nil, errors.New("источник вернул пустой файл")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cachedPath == "" {
		cachedPath = filepath.Join(m.options.CacheDir, hex.EncodeToString(hash.Sum(nil))+"."+extension)
	}
	return m.publishFile(ctx, temporary, cachedPath, n, loc.URL != "", evictSessions)
}

// cachedFile совмещает поиск и закрепление под одной короткой критической секцией.
func (m *Manager) cachedFile(ctx context.Context, path string, evictSessions bool) (*PreparedFile, bool, error) {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, errors.New("подготовленный ресурс должен быть обычным файлом")
	}
	if info.Size() == 0 {
		return nil, false, nil
	}
	if info.Size() > m.options.MaxFileBytes {
		return nil, true, errors.New("файл превышает ограничение размера")
	}
	if err := m.pinLocked(path, info.Size(), evictSessions); err != nil {
		return nil, true, err
	}
	if err := m.makeRoomLocked(ctx, 0, path); err != nil {
		m.unpin(path)
		return nil, true, err
	}
	_ = os.Chtimes(path, time.Now(), time.Now())
	return m.prepared(path), true, nil
}

// publishFile резервирует место до атомарной публикации; сетевой ввод здесь не выполняется.
func (m *Manager) publishFile(ctx context.Context, temporary, path string, size int64, remote, evictSessions bool) (*PreparedFile, error) {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	oldSize := int64(0)
	rename := true
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return nil, errors.New("подготовленный ресурс должен быть обычным файлом")
		}
		oldSize = info.Size()
		if oldSize > 0 && (oldSize == size || remote) {
			size = oldSize
			rename = false
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if size > m.options.MaxFileBytes {
		return nil, errors.New("файл превышает ограничение размера")
	}
	if err := m.pinLocked(path, size, evictSessions); err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			m.unpin(path)
		}
	}()
	if err := m.makeRoomLocked(ctx, size-oldSize, path); err != nil {
		return nil, err
	}
	if rename {
		if err := os.Rename(temporary, path); err != nil {
			return nil, err
		}
	}
	_ = os.Chtimes(path, time.Now(), time.Now())
	committed = true
	return m.prepared(path), nil
}

func (m *Manager) pinLocked(path string, size int64, evictSessions bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	paths := map[string]int64{path: size}
	for name, pin := range m.leases {
		if name == path && pin.bytes != size {
			return ErrCacheBusy
		}
		paths[name] = pin.bytes
	}
	if !evictSessions {
		for _, session := range m.sessions {
			if session.localAudioFile == nil {
				paths[session.Path] = max(paths[session.Path], session.fileBytes)
			}
		}
	}
	var total int64
	for _, bytes := range paths {
		total += bytes
	}
	if total > m.options.MaxCacheBytes {
		return ErrCacheBusy
	}
	pin := m.leases[path]
	pin.references++
	pin.bytes = size
	m.leases[path] = pin
	if evictSessions {
		m.trimSessionsLocked(path, nil)
	}
	return nil
}

func (m *Manager) prepared(path string) *PreparedFile {
	return &PreparedFile{Path: path, release: func() {
		m.unpin(path)
		_ = m.Trim(context.Background())
	}}
}

func (m *Manager) unpin(path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pin, ok := m.leases[path]
	if !ok {
		return
	}
	pin.references--
	if pin.references == 0 {
		delete(m.leases, path)
	} else {
		m.leases[path] = pin
	}
}

// trimSessionsLocked учитывает объединение физических путей сессий и выполняющихся операций.
func (m *Manager) trimSessionsLocked(keepPath string, keepDocument *book.Document) {
	for {
		paths := make(map[string]int64, len(m.leases)+len(m.sessions))
		documents := make(map[*book.Document]*Session, len(m.sessions))
		for path, pin := range m.leases {
			paths[path] = pin.bytes
		}
		for _, session := range m.sessions {
			if session.localAudioFile == nil {
				paths[session.Path] = max(paths[session.Path], session.fileBytes)
			}
			last := documents[session.Document]
			if last == nil || last.LastUsed.Before(session.LastUsed) {
				documents[session.Document] = session
			}
		}
		var total int64
		for _, size := range paths {
			total += size
		}
		if len(documents) <= m.options.MaxDocuments && total <= m.options.MaxCacheBytes {
			return
		}
		var oldest *Session
		for _, session := range documents {
			if session.Document != keepDocument && (total <= m.options.MaxCacheBytes || session.Path != keepPath) &&
				(oldest == nil || session.LastUsed.Before(oldest.LastUsed)) {
				oldest = session
			}
		}
		if oldest == nil {
			return
		}
		for id, session := range m.sessions {
			if session.Document == oldest.Document {
				delete(m.sessions, id)
			}
		}
	}
}

// Prepare возвращает путь без гарантии удержания; длительное чтение требует Acquire и Close.
func (m *Manager) Prepare(ctx context.Context, loc source.Locator, formatID string) (string, error) {
	prepared, err := m.Acquire(ctx, loc, formatID)
	if err != nil {
		return "", err
	}
	path := prepared.Path
	_ = prepared.Close()
	return path, nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
func safeExtension(value string) bool {
	if len(value) > 16 || value == "" {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// Open резервирует исполнитель до подготовки и закрепляет выбранный файл на время разбора.
func (m *Manager) Open(ctx context.Context, loc source.Locator, formatID string) (*Session, error) {
	return m.OpenWithTextEncoding(ctx, loc, formatID, "")
}

// OpenWithTextEncoding различает варианты разбора одного подготовленного файла.
func (m *Manager) OpenWithTextEncoding(ctx context.Context, loc source.Locator, formatID, encoding string) (*Session, error) {
	return m.OpenForProfile(ctx, loc, formatID, encoding, "")
}

// OpenForProfile создаёт отдельный сеанс владельца при совместном использовании документа в кэше.
func (m *Manager) OpenForProfile(ctx context.Context, loc source.Locator, formatID, encoding, profile string) (*Session, error) {
	return m.OpenForBook(ctx, loc, formatID, encoding, profile, "")
}

// OpenForBook связывает сеанс с конкретной записью каталога.
func (m *Manager) OpenForBook(ctx context.Context, loc source.Locator, formatID, encoding, profile, bookID string) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case m.openSlots <- struct{}{}:
		defer func() { <-m.openSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	handler, err := m.documentHandler(formatID, encoding)
	if err != nil {
		return nil, err
	}
	prepared, err := m.Acquire(ctx, loc, formatID)
	if err != nil {
		return nil, err
	}
	defer prepared.Close()
	m.mu.Lock()
	for _, session := range m.sessions {
		if session.Path == prepared.Path && session.encoding == encoding {
			next := *session
			next.ProfileID = profile
			next.BookID = bookID
			opened := m.newSessionLocked(next)
			m.mu.Unlock()
			return opened, nil
		}
	}
	m.mu.Unlock()
	document, err := handler.Open(ctx, prepared.Path)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	clearCacheTitle(document, prepared.Path)
	setEncodingContentID(document)
	m.cacheMu.Lock()
	m.mu.Lock()
	pin := m.leases[prepared.Path]
	session := m.newSessionLocked(Session{ProfileID: profile, BookID: bookID, Document: document, Path: prepared.Path, Handler: handler, fileBytes: pin.bytes, encoding: encoding})
	m.mu.Unlock()
	m.cacheMu.Unlock()
	return session, nil
}

// newSessionLocked ограничивает число независимых открытий при общем документе.
func (m *Manager) newSessionLocked(session Session) *Session {
	if len(m.sessions) >= max(maxSessions, m.options.MaxDocuments) {
		var oldest *Session
		for _, candidate := range m.sessions {
			if oldest == nil || candidate.LastUsed.Before(oldest.LastUsed) {
				oldest = candidate
			}
		}
		delete(m.sessions, oldest.ID)
	}
	session.ID = rand.Text()
	session.LastUsed = time.Now()
	m.sessions[session.ID] = &session
	m.trimSessionsLocked(session.Path, session.Document)
	copy := session
	return &copy
}

// Get обновляет время обращения; нормализованный документ остаётся неизменяемым.
func (m *Manager) Get(id string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	session := m.sessions[id]
	if session == nil {
		return nil, errors.New("сессия чтения завершена; откройте книгу повторно")
	}
	session.LastUsed = time.Now()
	copy := *session
	return &copy, nil
}

// CloseSession освобождает документ без удаления пользовательского прогресса.
func (m *Manager) CloseSession(id string) { m.mu.Lock(); delete(m.sessions, id); m.mu.Unlock() }

// Close освобождает ссылки на документы после остановки клиентов.
func (m *Manager) Close() { m.mu.Lock(); m.sessions = map[string]*Session{}; m.mu.Unlock() }

// Inspect использует отдельный исполнитель и не вытесняет интерактивные сессии при нехватке бюджета.
func (m *Manager) Inspect(ctx context.Context, loc source.Locator, formatID string, fn func(*book.Document) error) error {
	return m.InspectWithTextEncoding(ctx, loc, formatID, "", fn)
}

// InspectWithTextEncoding разбирает документ без создания пользовательской сессии.
func (m *Manager) InspectWithTextEncoding(ctx context.Context, loc source.Locator, formatID, encoding string, fn func(*book.Document) error) error {
	return m.inspect(ctx, loc, formatID, encoding, false, false, false, fn)
}

// InspectMetadata извлекает сведения без заполнения кэша чтения, если формат поддерживает поток.
func (m *Manager) InspectMetadata(ctx context.Context, loc source.Locator, formatID, encoding string, needLanguage bool, fn func(*book.Document) error) error {
	return m.inspect(ctx, loc, formatID, encoding, true, needLanguage, false, fn)
}

// InspectArchiveMetadata разрешает параллельный потоковый разбор локальных архивов.
func (m *Manager) InspectArchiveMetadata(ctx context.Context, loc source.Locator, formatID, encoding string, needLanguage bool, fn func(*book.Document) error) error {
	if loc.URL != "" || loc.Archive == "" || loc.Member == "" {
		return errors.New("требуется запись локального архива")
	}
	return m.inspect(ctx, loc, formatID, encoding, true, needLanguage, true, fn)
}

func (m *Manager) inspect(ctx context.Context, loc source.Locator, formatID, encoding string, metadataOnly, needLanguage, parallel bool, fn func(*book.Document) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if fn == nil {
		return errors.New("не задан приёмник документа")
	}
	if metadataOnly {
		select {
		case m.metadataSlots <- struct{}{}:
			defer func() { <-m.metadataSlots }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if !parallel {
		select {
		case m.inspectSlots <- struct{}{}:
			defer func() { <-m.inspectSlots }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	handler, err := m.documentHandler(formatID, encoding)
	if err != nil {
		return err
	}
	if metadataOnly && loc.URL == "" {
		fast, supported := handler.(interface {
			ReadMetadata(context.Context, io.Reader) (*book.Document, error)
		})
		name := loc.Path
		if loc.Member != "" {
			name = loc.Member
		}
		if supported && strings.EqualFold(filepath.Ext(name), "."+handler.ID()) {
			input, err := m.resolver.Open(ctx, loc)
			if err != nil {
				return err
			}
			doc, err := fast.ReadMetadata(ctx, source.LimitReadCloser(ctx, input, m.options.MaxFileBytes))
			_ = input.Close()
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if !needLanguage || (doc.Metadata.Language != "" && doc.Metadata.Language != "und") {
				return fn(doc)
			}
		}
	}
	if parallel {
		select {
		case m.inspectSlots <- struct{}{}:
			defer func() { <-m.inspectSlots }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	prepared, err := m.AcquirePreservingSessions(ctx, loc, formatID)
	if err != nil {
		return err
	}
	defer prepared.Close()
	document, err := handler.Open(ctx, prepared.Path)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	clearCacheTitle(document, prepared.Path)
	setEncodingContentID(document)
	return fn(document)
}

// setEncodingContentID сохраняет прежний адрес автодекодирования и различает альтернативные варианты текста.
func setEncodingContentID(doc *book.Document) {
	if doc.EncodingVariant != "" {
		sum := sha256.Sum256([]byte(doc.EncodingVariant + "\x00" + doc.ContentID))
		doc.ContentID = "sha256:" + hex.EncodeToString(sum[:])
	}
}

func (m *Manager) documentHandler(formatID, encoding string) (format.Handler, error) {
	handler, err := m.registry.ForFormat(formatID)
	if err != nil || encoding == "" {
		return handler, err
	}
	decoder, ok := handler.(format.TextEncodingHandler)
	if !ok {
		return nil, errors.New("выбор кодировки доступен только для текстовой книги")
	}
	return decoder.WithTextEncoding(encoding)
}

func (m *Manager) sessionFile(ctx context.Context, id string) (*Session, *PreparedFile, error) {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	session, err := m.Get(id)
	if err != nil {
		return nil, nil, err
	}
	info, err := os.Stat(session.Path)
	if err != nil {
		return nil, nil, err
	}
	if err := m.pinLocked(session.Path, info.Size(), false); err != nil {
		return nil, nil, err
	}
	return session, m.prepared(session.Path), nil
}

// RenderPage закрепляет исходник PDF, не удерживая глобальную блокировку во время Poppler.
func (m *Manager) RenderPage(ctx context.Context, id string, page, dpi int) ([]byte, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	select {
	case m.renderSlots <- struct{}{}:
		defer func() { <-m.renderSlots }()
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
	session, prepared, err := m.sessionFile(ctx, id)
	if err != nil {
		return nil, "", err
	}
	defer prepared.Close()
	renderer, ok := session.Handler.(format.PageRenderer)
	if !ok {
		return nil, "", errors.New("формат не поддерживает фиксированные страницы")
	}
	if page < 1 || (session.Document.Pages > 0 && page > session.Document.Pages) {
		return nil, "", errors.New("страница отсутствует")
	}
	if dpi < 72 || dpi > 240 {
		dpi = 120
	}
	prefix := "page"
	if session.Document.Format == "pdf" {
		prefix = "page-cropbox"
	}
	path := filepath.Join(m.options.CacheDir, fmt.Sprintf("%s-%s-%d-%d.png", prefix, strings.TrimPrefix(session.Document.ContentID, "sha256:"), page, dpi))
	if data, ok, err := m.cachedPage(ctx, path); ok || err != nil {
		return data, "image/png", err
	}
	data, mime, err := renderer.RenderPage(ctx, prepared.Path, page, dpi)
	if err != nil {
		return nil, "", err
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if len(data) > maxPageBytes {
		return nil, "", errors.New("изображение страницы превышает предел")
	}
	if mime == "image/png" {
		_ = m.storePage(ctx, path, data)
	}
	return data, mime, nil
}

func (m *Manager) cachedPage(ctx context.Context, path string) ([]byte, bool, error) {
	m.cacheMu.Lock()
	file, err := os.Open(path)
	if err == nil {
		_ = os.Chtimes(path, time.Now(), time.Now())
	}
	m.cacheMu.Unlock()
	if err != nil {
		return nil, false, nil
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(contextReader{ctx, file}, maxPageBytes+1))
	if err != nil {
		return nil, false, err
	}
	if len(data) == 0 || len(data) > maxPageBytes {
		return nil, false, nil
	}
	return data, true, nil
}

func (m *Manager) storePage(ctx context.Context, path string, data []byte) error {
	if int64(len(data)) > m.options.MaxCacheBytes {
		return ErrCacheBusy
	}
	file, err := os.CreateTemp(m.options.CacheDir, ".page-*")
	if err != nil {
		return err
	}
	temporary := file.Name()
	defer os.Remove(temporary)
	for rest := data; len(rest) > 0; {
		if err := ctx.Err(); err != nil {
			_ = file.Close()
			return err
		}
		n, writeErr := file.Write(rest[:min(len(rest), 64<<10)])
		if writeErr != nil {
			_ = file.Close()
			return writeErr
		}
		if n == 0 {
			_ = file.Close()
			return io.ErrShortWrite
		}
		rest = rest[n:]
	}
	if err := file.Close(); err != nil {
		return err
	}
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		return nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := m.makeRoomLocked(ctx, int64(len(data)), path); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

// Hit задаёт совпадение в текстовом представлении независимо от вёрстки клиента.
type Hit struct {
	Chapter int    `json:"chapter"`
	Block   int    `json:"block"`
	Offset  int    `json:"offset"`
	Text    string `json:"text"`
}

// Search ищет текст в уже открытом документе с ограничением выдачи и отменой.
func Search(ctx context.Context, doc *book.Document, query string, limit int) ([]Hit, int, error) {
	out := []Hit{}
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return out, 0, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	total := 0
	for ci, c := range doc.Chapters {
		if err := ctx.Err(); err != nil {
			return nil, total, err
		}
		for bi, b := range c.Blocks {
			text := strings.ToLower(b.Text)
			start := 0
			for start < len(text) {
				at := strings.Index(text[start:], query)
				if at < 0 {
					break
				}
				at += start
				total++
				if len(out) < limit {
					runes := []rune(b.Text)
					pos := utf8.RuneCountInString(text[:at])
					lo := pos - 70
					if lo < 0 {
						lo = 0
					}
					hi := pos + utf8.RuneCountInString(query) + 140
					if hi > len(runes) {
						hi = len(runes)
					}
					out = append(out, Hit{ci, bi, pos, string(runes[lo:hi])})
				}
				start = at + len(query)
			}
		}
	}
	return out, total, nil
}

// Restore проверяет версию документа и при изменении ищет сохранённый текстовый контекст.
func Restore(doc *book.Document, p book.Position) (book.Position, bool) {
	changed := p.ContentID != "" && p.ContentID != doc.ContentID
	p.ContentID = doc.ContentID
	if doc.Audio != nil {
		// Смещение аудиопозиции хранится в миллисекундах от начала дорожки.
		if changed || p.Chapter < 0 || p.Chapter >= len(doc.Audio.Chapters) || p.Offset < 0 {
			p = book.Position{ContentID: doc.ContentID}
		}
		return p, changed
	}
	if changed && p.Quote != "" {
		for ci, c := range doc.Chapters {
			for bi, b := range c.Blocks {
				if pos := strings.Index(b.Text, p.Quote); pos >= 0 {
					p.Chapter = ci
					p.Block = bi
					p.Offset = utf8.RuneCountInString(b.Text[:pos])
					return p, true
				}
			}
		}
	}
	if p.Chapter >= len(doc.Chapters) {
		p.Chapter = 0
		p.Block = 0
		p.Offset = 0
	}
	if p.Chapter >= 0 && p.Chapter < len(doc.Chapters) && p.Block >= len(doc.Chapters[p.Chapter].Blocks) {
		p.Block = 0
		p.Offset = 0
	}
	if p.Page < 1 {
		p.Page = 1
	}
	if doc.Pages > 0 && p.Page > doc.Pages {
		p.Page = doc.Pages
	}
	return p, changed
}

// Trim очищает только опубликованные незакреплённые файлы; частные временные файлы ему не принадлежат.
func (m *Manager) Trim(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !m.cacheMu.TryLock() {
		return nil
	}
	defer m.cacheMu.Unlock()
	return m.makeRoomLocked(ctx, 0, "")
}

// makeRoomLocked резервирует extra байтов до публикации; вызывающая сторона удерживает cacheMu.
func (m *Manager) makeRoomLocked(ctx context.Context, extra int64, keepPath string) error {
	m.mu.Lock()
	pinned := make(map[string]bool, len(m.sessions)+len(m.leases)+1)
	for _, session := range m.sessions {
		pinned[session.Path] = true
	}
	for path := range m.leases {
		pinned[path] = true
	}
	pinned[keepPath] = true
	m.mu.Unlock()
	entries, err := os.ReadDir(m.options.CacheDir)
	if err != nil {
		return err
	}
	type item struct {
		path    string
		size    int64
		touched time.Time
	}
	var candidates []item
	total := extra
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		path := filepath.Join(m.options.CacheDir, entry.Name())
		total += info.Size()
		if !pinned[path] {
			candidates = append(candidates, item{path, info.Size(), info.ModTime()})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].touched.Equal(candidates[j].touched) {
			return candidates[i].path < candidates[j].path
		}
		return candidates[i].touched.Before(candidates[j].touched)
	})
	var removalError error
	for _, candidate := range candidates {
		if total <= m.options.MaxCacheBytes {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.Remove(candidate.path); err == nil || errors.Is(err, os.ErrNotExist) {
			total -= candidate.size
		} else {
			removalError = errors.Join(removalError, err)
		}
	}
	if total > m.options.MaxCacheBytes {
		return errors.Join(ErrCacheBusy, removalError)
	}
	return nil
}

// clearCacheTitle исключает техническое имя подготовленного файла из библиографических сведений.
func clearCacheTitle(doc *book.Document, path string) {
	base := filepath.Base(path)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	if doc.Metadata.Title == base || doc.Metadata.Title == stem {
		doc.Metadata.Title = ""
	}
}
