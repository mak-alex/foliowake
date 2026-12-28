// Package service связывает независимые модули в единый прикладной API.
package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"libreshelf/cache"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/format"
	formats "libreshelf/format/builtin"
	"libreshelf/instance"
	"libreshelf/jobs"
	"libreshelf/metadata"
	"libreshelf/metadata/fantlab"
	"libreshelf/metadata/openlibrary"
	"libreshelf/narration"
	"libreshelf/reader"
	"libreshelf/registry"
	"libreshelf/source"
	sources "libreshelf/source/builtin"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Version является версией прикладного протокола и поставки.
const Version = "0.3.10"

// Options задаёт размещение данных без зависимости от CLI или оконной среды.
type Options struct {
	DataDir    string
	ConfigPath string
}

// App является точкой композиции; долгие операции выполняются через Jobs или контекст запроса.
type App struct {
	Catalog           *catalog.Store
	Covers            *cache.Disk
	coverMu           sync.Mutex
	coverPending      map[string]bool
	coverQueue        chan coverRequest
	Settings          *config.Store
	Jobs              *jobs.Scheduler
	Reader            *reader.Manager
	Narration         *narration.Engine
	Sources           *source.Registry
	Formats           *format.Registry
	Resolver          *source.DefaultResolver
	DataDir           string
	Metadata          *registry.Registry[metadata.Provider]
	candidates        candidateCache
	ctx               context.Context
	cancel            context.CancelFunc
	wg                sync.WaitGroup
	scanMu            sync.Mutex
	activeScans       map[string]string
	enrichMu          sync.Mutex
	activeEnrich      string
	enrichFolder      string
	folderEnrichJobs  map[string]string
	enrichWorkers     int
	archiveForeground atomic.Pointer[time.Time]
	healthMu          sync.RWMutex
	sourceHealth      map[string]string
	inpxChecks        map[string]inpxCheck
	facetMu           sync.Mutex
	facetCache        map[facetCacheKey]facetSnapshot
	facetLoads        map[facetCacheKey]*facetLoad
	managedImport     chan struct{}
	audiobookFolder   sync.Mutex
	shtormInstallMu   sync.Mutex
	shtormInstallJob  string
	shtormInstaller   *shtormInstaller
	pdfOCR            pdfOCRState
	closeOnce         sync.Once
	closeErr          error
	owner             *instance.Lock
}

// DefaultDataDir выбирает пользовательский каталог согласно правилам операционной системы.
func DefaultDataDir() string {
	if portable := nearbyPortableDir(); portable != "" {
		return portable
	}
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	return filepath.Join(base, "libreshelf")
}

// New открывает хранилища и регистрирует встроенные адаптеры явно.
func New(ctx context.Context, opts Options) (*App, error) {
	if opts.DataDir == "" {
		opts.DataDir = DefaultDataDir()
	}
	absolute, err := filepath.Abs(opts.DataDir)
	if err != nil {
		return nil, err
	}
	opts.DataDir = absolute
	if err = os.MkdirAll(opts.DataDir, 0700); err != nil {
		return nil, err
	}
	owner, err := instance.Acquire(opts.DataDir)
	if err != nil {
		return nil, err
	}
	owned := false
	defer func() {
		if !owned {
			_ = owner.Close()
		}
	}()
	if err = clearInterruptedDocuments(ctx, opts.DataDir); err != nil {
		return nil, err
	}
	if opts.ConfigPath == "" {
		opts.ConfigPath = filepath.Join(opts.DataDir, "settings.json")
	}
	settings, err := config.Open(opts.ConfigPath)
	if err != nil {
		return nil, err
	}
	db, err := catalog.Open(ctx, filepath.Join(opts.DataDir, "catalog.sqlite"))
	if err != nil {
		return nil, err
	}
	db.SetComicSeriesAliasRules(settings.ComicSeriesAliasRules)
	if err = relocatePortable(ctx, opts.DataDir, db, settings); err != nil {
		db.Close()
		return nil, err
	}
	c := settings.Snapshot()
	if err = recoverManagedImport(ctx, db, managedDirectory(opts.DataDir)); err != nil {
		db.Close()
		return nil, fmt.Errorf("восстановление импорта: %w", err)
	}
	if err = recoverMemberImports(ctx, db, opts.DataDir); err != nil {
		db.Close()
		return nil, fmt.Errorf("восстановление личного импорта: %w", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	app := &App{Catalog: db, Settings: settings, DataDir: opts.DataDir, ctx: ctx, cancel: cancel, owner: owner, activeScans: map[string]string{}, sourceHealth: map[string]string{}, inpxChecks: map[string]inpxCheck{}, managedImport: make(chan struct{}, 1)}
	db.SetProfileFacetListener(app.invalidateProfileFacets)
	app.Metadata = registry.New[metadata.Provider]()
	metadataClient := &http.Client{Timeout: time.Duration(c.Network.TimeoutSeconds) * time.Second}
	metadataInterval := time.Duration(c.Network.MetadataIntervalMS) * time.Millisecond
	metadataMaxBytes := int64(c.Storage.MaxResourceMB) << 20
	_ = app.Metadata.Register(openlibrary.New(openlibrary.Options{BaseURL: c.Network.MetadataEndpoint, CoverURL: c.Network.CoverEndpoint, Client: metadataClient, Interval: metadataInterval, MaxBytes: metadataMaxBytes}))
	if c.Network.MetadataEndpoint == "" || strings.TrimRight(c.Network.MetadataEndpoint, "/") == "https://openlibrary.org" {
		_ = app.Metadata.Register(fantlab.New(fantlab.Options{Client: metadataClient, Interval: metadataInterval, MaxBytes: metadataMaxBytes}))
	}
	app.candidates.items = map[metadataSearchKey]cachedCandidates{}
	app.Covers, err = cache.New(cache.Options{Dir: filepath.Join(opts.DataDir, "cache", "covers-v1"), MaxBytes: int64(c.Storage.CoverCacheMB) << 20})
	if err != nil {
		cancel()
		db.Close()
		return nil, err
	}
	app.coverPending = map[string]bool{}
	app.coverQueue = make(chan coverRequest, 64)
	app.Formats = formats.New(format.Options{MaxFileBytes: int64(c.Storage.MaxBookMB) << 20, MaxResourceBytes: int64(c.Storage.MaxResourceMB) << 20, MaxTotalResourceBytes: int64(c.Storage.MaxTotalResourceMB) << 20, MaxArchiveEntries: c.Storage.MaxArchiveEntries, MaxChapters: c.Storage.MaxChapters, MaxPages: c.Storage.MaxPDFPages, TextEncoding: c.Reader.TextEncoding, PDFTextCommand: c.PDF.TextCommand, PDFInfoCommand: c.PDF.InfoCommand, PDFRenderCommand: c.PDF.RenderCommand, PDFTimeout: time.Duration(c.PDF.TimeoutSeconds) * time.Second})
	app.Sources = sources.NewRegistry(sources.Options{Timeout: time.Duration(c.Network.TimeoutSeconds) * time.Second, MaxOPDSPages: 1000, MaxArchiveEntries: c.Storage.MaxArchiveEntries, MaxFeedBytes: int64(c.Storage.MaxResourceMB) << 20})
	app.Resolver = source.NewResolver(source.ResolveOptions{MaxBytes: int64(c.Storage.MaxBookMB) << 20, MaxDownloadBytes: int64(c.Network.MaxDownloadMB) << 20, MaxArchiveEntries: c.Storage.MaxArchiveEntries, MaxOpenArchives: c.Storage.MaxOpenArchives, Timeout: time.Duration(c.Network.TimeoutSeconds) * time.Second, HTTPClient: &http.Client{Timeout: time.Duration(c.Network.TimeoutSeconds) * time.Second}})
	app.Reader, err = reader.New(app.Formats, app.Resolver, reader.Options{CacheDir: filepath.Join(opts.DataDir, "cache", "documents"), PDFOCRDir: filepath.Join(opts.DataDir, "ocr"), MaxFileBytes: int64(c.Storage.MaxBookMB) << 20, MaxCacheBytes: int64(c.Storage.CacheMB) << 20, MaxDocuments: c.Storage.MaxOpenDocuments})
	if err != nil {
		cancel()
		app.Resolver.Close()
		app.Covers.Close()
		db.Close()
		return nil, err
	}
	app.Narration = narration.New(ctx, opts.DataDir)
	app.Jobs = jobs.New(ctx, c.Indexing.Workers, 64)
	app.wg.Add(2)
	go app.coverWorker()
	go app.maintainINPX()
	if c.Indexing.WatchIntervalSeconds > 0 {
		app.wg.Add(1)
		go app.watch(time.Duration(c.Indexing.WatchIntervalSeconds) * time.Second)
	}
	owned = true
	return app, nil
}

func clearInterruptedDocuments(ctx context.Context, dataDir string) error {
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	name := filepath.Join("cache", "documents")
	dir, err := root.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		entries, err := dir.ReadDir(128)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.Type().IsRegular() && (strings.HasPrefix(entry.Name(), ".prepare-") || strings.HasPrefix(entry.Name(), ".page-")) {
				if err := root.Remove(filepath.Join(name, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Config возвращает копию текущей конфигурации для любого клиента.
func (a *App) Config() config.Config { return a.Settings.Snapshot() }

// Close отменяет обработку перед закрытием базы и освобождает файловые дескрипторы.
func (a *App) Close() error {
	a.closeOnce.Do(func() {
		a.cancel()
		a.Narration.Close()
		a.Jobs.Close()
		a.wg.Wait()
		a.Reader.Close()
		err1 := a.Resolver.Close()
		err2 := a.Catalog.Close()
		err3 := a.Covers.Close()
		err4 := a.owner.Close()
		a.closeErr = errors.Join(err1, err2, err3, err4)
	})
	return a.closeErr
}

// SaveSettings применяет единую проверку GUI, TUI и файловой модели.
func (a *App) SaveSettings(c config.Config) error {
	return a.Settings.Update(func(current *config.Config) error {
		c.LANReaderSources = current.LANReaderSources
		c.PreserveSourceOptions(*current)
		*current = c
		return nil
	})
}

// SourceDefinitions дополняет настройки общедоступным каталогом без фоновой индексации.
func (a *App) SourceDefinitions() []source.Definition {
	c := a.Config()
	if !c.DefaultOPDSDisabled {
		def := source.DefaultOPDS()
		if !slices.ContainsFunc(c.Sources, func(s source.Definition) bool { return s.ID == def.ID || source.IsDefaultOPDS(s) }) {
			return append(c.Sources, def)
		}
	}
	return c.Sources
}

// FindSource возвращает независимую копию определения источника.
func (a *App) FindSource(id string) (source.Definition, error) {
	for _, s := range a.SourceDefinitions() {
		if s.ID == id {
			return s, nil
		}
	}
	return source.Definition{}, errors.New("источник не найден")
}

// SaveSource сохраняет источник через ту же модель конфигурации.
func (a *App) SaveSource(def source.Definition) (source.Definition, error) {
	if def.ID == "" {
		def.ID = catalog.NewID()
	}
	if def.Name == "" {
		def.Name = def.Path
		if def.Name == "" {
			def.Name = def.URL
		}
	}
	if _, err := a.Sources.Get(def.Kind); err != nil {
		return def, err
	}
	if def.MaintainINPX && def.Kind == "files" {
		if err := validateINPXSourceFolder(def.Path); err != nil {
			return def, err
		}
	}
	err := a.Settings.Update(func(c *config.Config) error {
		def.INPXFolders = nil
		for i := range c.Sources {
			if c.Sources[i].ID == def.ID {
				if def.Kind == "files" && def.ComicSeriesAliases == nil {
					def.ComicSeriesAliases = c.Sources[i].ComicSeriesAliases
				}
				if def.Kind == "files" && c.Sources[i].Kind == def.Kind && c.Sources[i].Path == def.Path {
					def.INPXFolders = c.Sources[i].INPXFolders
				}
				c.Sources[i] = def
				return nil
			}
		}
		c.Sources = append(c.Sources, def)
		return nil
	})
	return def, err
}

// DeleteSource удаляет определение, сохраняя каталог, оригиналы и прогресс.
func (a *App) DeleteSource(id string) error {
	return a.Settings.Update(func(c *config.Config) error {
		for i, s := range c.Sources {
			if s.ID == id {
				c.Sources = append(c.Sources[:i], c.Sources[i+1:]...)
				if s.ID == source.DefaultOPDS().ID || source.IsDefaultOPDS(s) {
					c.DefaultOPDSDisabled = true
				}
				return nil
			}
		}
		if id == source.DefaultOPDS().ID && !c.DefaultOPDSDisabled &&
			!slices.ContainsFunc(c.Sources, source.IsDefaultOPDS) {
			c.DefaultOPDSDisabled = true
			return nil
		}
		return errors.New("источник не найден")
	})
}

// SourceHealth возвращает результат последней проверки, отдельный от физического наличия книги.
func (a *App) SourceHealth(id string) string {
	a.healthMu.RLock()
	defer a.healthMu.RUnlock()
	v := a.sourceHealth[id]
	if v == "" {
		return "unknown"
	}
	return v
}
func (a *App) setHealth(id, value string) {
	a.healthMu.Lock()
	a.sourceHealth[id] = value
	a.healthMu.Unlock()
}

// Facets кеширует относительно дорогие агрегаты, не пересчитывая их на каждый ввод символа.
func (a *App) Facets(ctx context.Context) (catalog.Facets, error) {
	return a.cachedFacets(ctx, facetCacheKey{profile: catalog.ProfileID(ctx)}, 5*time.Second, a.profileFacets)
}

func (a *App) profileFacets(ctx context.Context) (catalog.Facets, error) {
	profile := catalog.ProfileID(ctx)
	value, err := a.Catalog.Facets(ctx)
	if err != nil {
		return value, err
	}
	c := a.Config()
	names := map[string]string{"ru": "Русский", "en": "English", "de": "Deutsch", "fr": "Français", "es": "Español", "it": "Italiano", "uk": "Українська", "kk": "Қазақша", "zh": "中文", "ja": "日本語", "und": "Не определён"}
	for i := range value.Languages {
		if label := names[value.Languages[i].Value]; label != "" {
			value.Languages[i].Label = label
		}
	}
	for i := range value.Genres {
		value.Genres[i].Label = c.Library.GenreLabel(value.Genres[i].Value)
	}
	for i := range value.Sources {
		if profile != "" && value.Sources[i].Value == managedSource(ctx) {
			value.Sources[i].Label = "Личные книги"
		}
		for _, s := range c.Sources {
			if s.ID == value.Sources[i].Value {
				value.Sources[i].Label = s.Name
				break
			}
		}
	}
	return value, nil
}

type facetCacheKey struct {
	profile string
	scope   string
}

type facetSnapshot struct {
	value   catalog.Facets
	expires time.Time
}

type facetLoad struct {
	done  chan struct{}
	value catalog.Facets
	err   error
}

// LANReaderFacets отдаёт общий гостевой снимок для действующего набора источников.
func (a *App) LANReaderFacets(ctx context.Context, scope string) (catalog.Facets, error) {
	ctx = catalog.WithProfile(ctx, "lan-reader-facets")
	return a.cachedFacets(ctx, facetCacheKey{scope: scope}, 30*time.Second, a.Catalog.Facets)
}

func (a *App) cachedFacets(ctx context.Context, key facetCacheKey, ttl time.Duration, load func(context.Context) (catalog.Facets, error)) (catalog.Facets, error) {
	var request *facetLoad
	for ctx.Err() == nil {
		a.facetMu.Lock()
		if snapshot := a.facetCache[key]; time.Now().Before(snapshot.expires) {
			a.facetMu.Unlock()
			return snapshot.value, nil
		}
		if active := a.facetLoads[key]; active != nil {
			a.facetMu.Unlock()
			select {
			case <-ctx.Done():
				return catalog.Facets{}, ctx.Err()
			case <-active.done:
				if errors.Is(active.err, context.Canceled) || errors.Is(active.err, context.DeadlineExceeded) {
					continue
				}
				return active.value, active.err
			}
		}
		request = &facetLoad{done: make(chan struct{})}
		if a.facetLoads == nil {
			a.facetLoads = make(map[facetCacheKey]*facetLoad)
		}
		a.facetLoads[key] = request
		a.facetMu.Unlock()
		break
	}
	if request == nil {
		return catalog.Facets{}, ctx.Err()
	}

	value, err := load(ctx)
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	a.facetMu.Lock()
	defer a.facetMu.Unlock()
	request.value, request.err = value, err
	close(request.done)
	if a.facetLoads[key] != request {
		return value, err
	}
	delete(a.facetLoads, key)
	if err != nil {
		return value, err
	}
	if a.facetCache == nil {
		a.facetCache = make(map[facetCacheKey]facetSnapshot)
	}
	if _, exists := a.facetCache[key]; !exists && len(a.facetCache) >= 16 {
		oldest := key
		var expiry time.Time
		for candidate, snapshot := range a.facetCache {
			if expiry.IsZero() || snapshot.expires.Before(expiry) {
				oldest, expiry = candidate, snapshot.expires
			}
		}
		delete(a.facetCache, oldest)
	}
	a.facetCache[key] = facetSnapshot{value: value, expires: time.Now().Add(ttl)}
	return value, nil
}

func (a *App) invalidateFacets() {
	a.facetMu.Lock()
	clear(a.facetCache)
	clear(a.facetLoads)
	a.facetMu.Unlock()
}

func (a *App) invalidateProfileFacets(profile string) {
	key := facetCacheKey{profile: profile}
	a.facetMu.Lock()
	delete(a.facetCache, key)
	delete(a.facetLoads, key)
	a.facetMu.Unlock()
}

func (a *App) watch(interval time.Duration) {
	defer a.wg.Done()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-ticker.C:
			for _, s := range a.Config().Sources {
				if s.Enabled && s.Kind != "opds" {
					_, _ = a.ScanSource(s.ID)
				}
			}
		}
	}
}
