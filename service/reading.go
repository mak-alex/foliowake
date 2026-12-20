package service

import (
	"context"
	"errors"
	"fmt"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/format"
	"libreshelf/jobs"
	"libreshelf/reader"
	"libreshelf/source"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"
	"unicode"
)

// ReadingSession является транспортным описанием без полного содержимого книги.
type ReadingSession struct {
	ID               string            `json:"id"`
	BookID           string            `json:"book_id"`
	ContentID        string            `json:"content_id"`
	Metadata         book.Metadata     `json:"metadata"`
	Format           string            `json:"format"`
	Capabilities     book.Capabilities `json:"capabilities"`
	ChapterCount     int               `json:"chapter_count"`
	TOC              []book.TOCEntry   `json:"toc"`
	Pages            int               `json:"pages"`
	Warnings         []string          `json:"warnings"`
	ResolvedEncoding string            `json:"resolved_encoding,omitempty"`
	OCRReady         bool              `json:"ocr_ready,omitempty"`
	Position         book.Position     `json:"position"`
	Audio            *book.AudioBook   `json:"audio,omitempty"`

	PDFAnnotationExport bool `json:"pdf_annotation_export,omitempty"`
}

// OpenBook открывает только выбранный ресурс независимо от очереди индексации.
func (a *App) OpenBook(ctx context.Context, id string) (ReadingSession, error) {
	return a.openBook(ctx, id, false, false)
}

// OpenLocalBook открывает доступную публикацию без сетевой загрузки.
func (a *App) OpenLocalBook(ctx context.Context, id string) (ReadingSession, error) {
	return a.openBook(ctx, id, true, false)
}

// OpenLocalBookReadOnly открывает локальную книгу без изменений каталога и прогресса.
func (a *App) OpenLocalBookReadOnly(ctx context.Context, id string) (ReadingSession, error) {
	return a.openBook(ctx, id, true, true)
}

func (a *App) openBook(ctx context.Context, id string, localOnly, readOnly bool) (ReadingSession, error) {
	record, err := a.Catalog.Get(ctx, id)
	if err != nil {
		return ReadingSession{}, err
	}
	if localOnly && record.Location.URL != "" {
		return ReadingSession{}, errors.New("загрузите сетевую книгу на компьютере")
	}
	session, err := a.Reader.OpenForBook(ctx, record.Location, record.Format, record.TextEncoding, catalog.ProfileID(ctx), id)
	if err != nil {
		return ReadingSession{}, fmt.Errorf("не удалось открыть «%s»: %w", record.Metadata.Title, err)
	}
	doc := session.Document
	position, changed := reader.Restore(doc, record.State.Position)
	warnings := append([]string{}, doc.Warnings...)
	if changed {
		if doc.Audio != nil {
			warnings = append(warnings, "Аудиофайл изменился. Воспроизведение начнётся с начала.")
		} else {
			warnings = append(warnings, "Версия текста изменилась. Позиция восстановлена по доступному контексту.")
		}
	}
	if !readOnly {
		if err = a.storeDocumentMetadata(ctx, record, doc); err != nil {
			warnings = append(warnings, "Метаданные не сохранены: "+err.Error())
		}
		if record.Location.URL == "" {
			_ = a.Catalog.SetAvailability(ctx, id, "present")
		}
		_, _ = a.Catalog.PatchState(ctx, id, catalog.StatePatch{StartReading: true})
	}
	toc := doc.TOC
	if toc == nil {
		toc = []book.TOCEntry{}
	}
	var ocrReady bool
	if doc.Format == "pdf" {
		if revision, err := a.Catalog.PDFOCRRevision(ctx, id, doc.ContentID); err == nil {
			ocrReady, _ = a.Reader.PDFOCRReady(ctx, doc.ContentID, revision)
		}
	}
	count := len(doc.Chapters)
	if doc.Audio != nil {
		count = len(doc.Audio.Chapters)
	}
	return ReadingSession{ID: session.ID, BookID: id, ContentID: doc.ContentID, Metadata: a.documentMetadata(record, doc.Metadata),
		Format: doc.Format, Capabilities: doc.Capabilities, ChapterCount: count, TOC: toc, Pages: doc.Pages,
		Warnings: warnings, Position: position, ResolvedEncoding: doc.ResolvedEncoding, OCRReady: ocrReady, Audio: doc.Audio,
		PDFAnnotationExport: doc.Format == "pdf" && !readOnly}, nil
}

// EnrichBook извлекает сведения по явному действию, сохраняя ручные исправления.
func (a *App) EnrichBook(id string) (jobs.Snapshot, error) {
	record, err := a.Catalog.Get(a.ctx, id)
	if err != nil {
		return jobs.Snapshot{}, err
	}
	return a.Jobs.Submit("enrich", "Обложка и описание · "+record.Metadata.Title, record.SourceID, func(ctx context.Context, p *jobs.Progress) error {
		p.Report("metadata", 0, 1, record.Metadata.Title)
		if err := p.Checkpoint(); err != nil {
			return err
		}
		err := a.enrichOne(ctx, id)
		if err == nil {
			p.ReportLocalized("metadata", 1, 1, "Встроенные сведения проверены", "Embedded metadata checked", "Кірістірілген метадеректер тексерілді")
		}
		return err
	})
}

// Enrich запускает ограниченную фоновую очередь; уже открытые сессии остаются в памяти.
func (a *App) Enrich(sourceID string, limit int) (jobs.Snapshot, error) {
	return a.enqueueEnrich(sourceID, limit, 0, false)
}

// EnrichArchives обрабатывает записи локальных ZIP без обращения к поставщикам метаданных.
func (a *App) EnrichArchives(sourceID string, limit, workers int) (jobs.Snapshot, error) {
	if workers < 1 || workers > 3 {
		return jobs.Snapshot{}, errors.New("число параллельных архивов должно быть от 1 до 3")
	}
	return a.enqueueEnrich(sourceID, limit, workers, false)
}

// EnrichAdaptiveArchives ограничивает допуск новых книг во время активности пользователя.
func (a *App) EnrichAdaptiveArchives(sourceID string, limit, workers int) (jobs.Snapshot, error) {
	if workers != 3 {
		return jobs.Snapshot{}, errors.New("адаптивное извлечение требует трёх параллельных архивов")
	}
	return a.enqueueEnrich(sourceID, limit, workers, true)
}

func (a *App) enqueueEnrich(sourceID string, limit, workers int, adaptive bool) (jobs.Snapshot, error) {
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 10000)
	a.enrichMu.Lock()
	defer a.enrichMu.Unlock()
	if current, err := a.Jobs.Get(a.activeEnrich); err == nil && (current.State == "queued" || current.State == "running" || current.State == "paused") {
		if current.SourceID == sourceID && a.enrichFolder == "" && a.enrichWorkers == workers && current.AdaptiveArchiveWorkers == adaptive {
			return current, nil
		}
		return jobs.Snapshot{}, errors.New("пакетное извлечение метаданных уже выполняется с другими параметрами")
	}
	task := func(ctx context.Context, p *jobs.Progress) error {
		if workers > 0 {
			lanes, err := a.Catalog.UnenrichedArchives(ctx, sourceID, limit, workers)
			if err != nil {
				return err
			}
			return a.runEnrich(ctx, p, lanes, true)
		}
		books, err := a.Catalog.Unenriched(ctx, sourceID, limit)
		if err != nil {
			return err
		}
		return a.runEnrich(ctx, p, [][]string{books}, false)
	}
	const title = "Извлечение обложек и описаний"
	var job jobs.Snapshot
	var err error
	if workers > 0 {
		var foregroundUntil func() time.Time
		if adaptive {
			foregroundUntil = a.archiveForegroundUntil
		}
		job, err = a.Jobs.SubmitArchives("enrich", title, sourceID, workers, foregroundUntil, task)
	} else {
		job, err = a.Jobs.Submit("enrich", title, sourceID, task)
	}
	if err == nil {
		a.activeEnrich, a.enrichFolder, a.enrichWorkers = job.ID, "", workers
	}
	return job, err
}

func (a *App) runEnrich(ctx context.Context, p *jobs.Progress, lanes [][]string, localArchives bool) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	defer a.invalidateFacets()
	var total, processed, failures, skipped int64
	for _, lane := range lanes {
		total += int64(len(lane))
	}
	p.ReportLocalized("metadata", 0, total, "Чтение встроенных сведений", "Reading embedded metadata", "Кірістірілген метадеректерді оқу")
	var group sync.WaitGroup
	var progressMu sync.Mutex
	for _, lane := range lanes {
		group.Go(func() {
			defer func() {
				if reason := recover(); reason != nil {
					cancel(fmt.Errorf("ошибка извлечения метаданных: %v", reason))
				}
			}()
			for _, id := range lane {
				err := p.RunUnit(ctx, func() error { return a.enrichBookMetadata(ctx, id, localArchives) })
				if err != nil && ctx.Err() != nil {
					return
				}
				switch {
				case errors.Is(err, reader.ErrCacheBusy):
					cancel(err)
					return
				case err != nil && !errors.Is(err, errEnrichSkipped):
					if err := a.Catalog.MarkMetadataFailed(ctx, id); err != nil {
						cancel(err)
						return
					}
				}
				progressMu.Lock()
				processed++
				if errors.Is(err, errEnrichSkipped) {
					skipped++
				} else if err != nil {
					failures++
				}
				p.ReportLocalized("metadata", processed, total, "Чтение встроенных сведений", "Reading embedded metadata", "Кірістірілген метадеректерді оқу")
				progressMu.Unlock()
			}
		})
	}
	group.Wait()
	if err := context.Cause(ctx); err != nil {
		return err
	}
	message := fmt.Sprintf("Обработано %d; недоступно или повреждено: %d", processed, failures)
	english := fmt.Sprintf("Processed %d; unavailable or damaged: %d", processed, failures)
	kazakh := fmt.Sprintf("Өңделді %d; қолжетімсіз немесе зақымдалған: %d", processed, failures)
	if skipped > 0 {
		message += fmt.Sprintf("; пропущено: %d", skipped)
		english += fmt.Sprintf("; skipped: %d", skipped)
		kazakh += fmt.Sprintf("; өткізіп жіберілді: %d", skipped)
	}
	p.ReportLocalized("metadata", processed, total, message, english, kazakh)
	return nil
}

var errEnrichSkipped = errors.New("книга больше не доступна для обработки локального архива")

func (a *App) enrichOne(ctx context.Context, id string) error {
	return a.enrichBookMetadata(ctx, id, false)
}

func (a *App) enrichBookMetadata(ctx context.Context, id string, localArchives bool) error {
	record, err := a.Catalog.Get(ctx, id)
	if err != nil {
		if localArchives && catalog.IsNotFound(err) {
			return errEnrichSkipped
		}
		return err
	}
	needLanguage := record.Metadata.Language == "" || record.Metadata.Language == "und"
	save := func(doc *book.Document) error {
		return a.storeDocumentMetadata(ctx, record, doc)
	}
	if localArchives {
		if record.IndexDeleted || record.Location.Archive == "" || record.Location.Member == "" || record.Location.URL != "" ||
			(record.MetadataState != "basic" && record.MetadataState != "failed") ||
			record.Availability == "missing" || record.Availability == "offline" || record.Availability == "error" || record.Availability == "remote" {
			return errEnrichSkipped
		}
		return a.Reader.InspectArchiveMetadata(ctx, record.Location, record.Format, record.TextEncoding, needLanguage, save)
	}
	if err = a.Reader.InspectMetadata(ctx, record.Location, record.Format, record.TextEncoding, needLanguage, save); err != nil {
		return err
	}
	return a.autoMetadata(ctx, id)
}

func (a *App) storeDocumentMetadata(ctx context.Context, r catalog.Record, doc *book.Document) error {
	change, err := a.prepareDocumentMetadata(ctx, r, doc)
	if err != nil || change.Metadata == nil && change.Cover == nil {
		return err
	}
	return a.Catalog.ApplyObservedDetails(ctx, r, change)
}

func (a *App) prepareDocumentMetadata(ctx context.Context, r catalog.Record, doc *book.Document) (catalog.DetailsChange, error) {
	metadata := a.documentMetadata(r, doc.Metadata)
	if metadata.Language == "" || metadata.Language == "und" {
		metadata.Language = detectLanguage(doc)
	}
	change := catalog.DetailsChange{}
	if r.MetadataState != "manual" && (r.MetadataState == "basic" || r.MetadataState == "failed" || !reflect.DeepEqual(r.Metadata, metadata)) {
		change.Metadata = &metadata
		change.MetadataSource = r.MetadataSource
		if change.MetadataSource == "catalog" || change.MetadataSource == "" {
			change.MetadataSource = "embedded"
		}
	}
	if cover, ok := doc.Resources[doc.Metadata.CoverID]; ok && len(cover.Data) > 0 && (r.CoverSource == "" || r.CoverSource == "embedded") && (cover.MIME == "image/jpeg" || cover.MIME == "image/png" || cover.MIME == "image/webp" || cover.MIME == "image/gif") {
		previous, err := os.Stat(r.CoverPath)
		if r.Metadata.CoverID != doc.Metadata.CoverID || err != nil || previous.Size() != int64(len(cover.Data)) {
			change.Cover, err = a.stageCachedCover(ctx, r.ID, cover.Data, cover.MIME, "embedded")
			if err != nil {
				return catalog.DetailsChange{}, err
			}
		}
	}
	return change, nil
}

func (a *App) documentMetadata(r catalog.Record, found book.Metadata) book.Metadata {
	base := r.Metadata
	comic := format.IsComic(r.Format)
	if comic && r.MetadataState == "manual" {
		return base
	}
	if r.MetadataSource == catalog.MetadataOriginINPX && found.Title != "" {
		member := filepath.Base(r.Location.Member)
		if base.Title == strings.TrimSuffix(member, filepath.Ext(member)) {
			base.Title = ""
		}
	}
	metadata := mergeMetadata(base, found, a.preferFileMetadata(r))
	if comic && r.Location.URL == "" && (r.MetadataSource == "" || r.MetadataSource == "catalog" || r.MetadataSource == "embedded") {
		if found.Series != "" {
			metadata.Series = found.Series
		}
		if found.SeriesVolume != "" {
			metadata.SeriesVolume = found.SeriesVolume
		}
		if found.SeriesNumber != "" {
			metadata.SeriesNumber, metadata.SeriesIndex = found.SeriesNumber, found.SeriesIndex
		}
	}
	return metadata
}

func mergeMetadata(base, found book.Metadata, preferFound bool) book.Metadata {
	if (base.Title == "" || preferFound) && found.Title != "" {
		base.Title = found.Title
	}
	if len(base.Authors) == 0 || preferFound && len(found.Authors) > 0 {
		base.Authors = found.Authors
	}
	if base.Language == "" || base.Language == "und" ||
		(strings.HasPrefix(base.Language, "und-") && !undeterminedLanguage(found.Language)) {
		base.Language = found.Language
	}
	if len(base.Genres) == 0 {
		base.Genres = found.Genres
	}
	if base.Description == "" {
		base.Description = found.Description
	}
	if base.Series == "" {
		base.Series = found.Series
		base.SeriesVolume = found.SeriesVolume
		base.SeriesIndex = found.SeriesIndex
		base.SeriesNumber = found.SeriesNumber
	} else if strings.EqualFold(base.Series, found.Series) && base.SeriesVolume == "" {
		base.SeriesVolume = found.SeriesVolume
	}
	if base.Publisher == "" {
		base.Publisher = found.Publisher
	}
	if base.Year == "" {
		base.Year = found.Year
	}
	if base.ISBN == "" {
		base.ISBN = found.ISBN
	}
	if found.CoverID != "" {
		base.CoverID = found.CoverID
	}
	if found.Narrator != "" && (base.Narrator == "" || preferFound) {
		base.Narrator = found.Narrator
	}
	if found.DurationMS > 0 {
		base.DurationMS = found.DurationMS
	}
	if base.Authors == nil {
		base.Authors = []string{}
	}
	if base.Genres == nil {
		base.Genres = []string{}
	}
	return base
}

func detectLanguage(doc *book.Document) string {
	var cyr, latin, total int
	for _, chapter := range doc.Chapters {
		for _, block := range chapter.Blocks {
			for _, r := range block.Text {
				if unicode.IsLetter(r) {
					total++
					if unicode.In(r, unicode.Cyrillic) {
						cyr++
					}
					if unicode.In(r, unicode.Latin) {
						latin++
					}
				}
				if total >= 2000 {
					break
				}
			}
			if total >= 2000 {
				break
			}
		}
		if total >= 2000 {
			break
		}
	}
	if total < 100 {
		return "und"
	}
	if cyr*100/total >= 80 {
		return "und-Cyrl"
	}
	if latin*100/total >= 80 {
		return "und-Latn"
	}
	return "und"
}

// Cover возвращает подтверждённое изображение либо детерминированную типографическую обложку.
func (a *App) Cover(ctx context.Context, id string) ([]byte, string, error) {
	return a.cover(ctx, id, true)
}

// CoverReadOnly возвращает сохранённое изображение без постановки задачи на изменение каталога.
func (a *App) CoverReadOnly(ctx context.Context, id string) ([]byte, string, error) {
	return a.cover(ctx, id, false)
}

func (a *App) cover(ctx context.Context, id string, enqueue bool) ([]byte, string, error) {
	r, err := a.Catalog.Get(ctx, id)
	if err != nil {
		return nil, "", err
	}
	if data, mime, err := a.readCover(ctx, r); err == nil {
		return data, mime, nil
	}
	if a.pinnedCover(r.CoverPath) {
		if current, err := a.Catalog.Get(ctx, id); err == nil && current.CoverPath != r.CoverPath {
			r = current
			if data, mime, err := a.readCover(ctx, r); err == nil {
				return data, mime, nil
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if enqueue && (catalog.ProfileID(ctx) == "" || r.SourceID != managedSource(ctx)) {
		a.queueCover(r)
	}
	return book.PlaceholderCover(r.ID, r.Format, r.Metadata), "image/svg+xml", nil
}

func (a *App) readCover(ctx context.Context, r catalog.Record) ([]byte, string, error) {
	if r.CoverPath == "" {
		return nil, "", os.ErrNotExist
	}
	if !a.pinnedCover(r.CoverPath) {
		if data, mime, err := a.Covers.GetByPath(ctx, r.CoverPath); err == nil {
			return data, mime, nil
		}
	}
	data, err := os.ReadFile(r.CoverPath)
	return data, r.CoverMIME, err
}

// BrowseSource загружает одну страницу внешнего каталога по явному действию.
func (a *App) BrowseSource(ctx context.Context, id, url string) (source.Feed, error) {
	def, err := a.FindSource(id)
	if err != nil {
		return source.Feed{}, err
	}
	provider, err := a.Sources.Get(def.Kind)
	if err != nil {
		return source.Feed{}, err
	}
	browser, ok := provider.(source.Browser)
	if !ok {
		return source.Feed{}, errors.New("источник не поддерживает сетевую навигацию")
	}
	return browser.Browse(ctx, def, url)
}

// SearchSource запускает объявленный каталогом поиск без обхода разделов.
func (a *App) SearchSource(ctx context.Context, id, query, mode string) (source.Feed, error) {
	def, err := a.FindSource(id)
	if err != nil {
		return source.Feed{}, err
	}
	provider, err := a.Sources.Get(def.Kind)
	if err != nil {
		return source.Feed{}, err
	}
	searcher, ok := provider.(interface {
		Search(context.Context, source.Definition, string, string) (source.Feed, error)
	})
	if !ok {
		return source.Feed{}, errors.New("источник не поддерживает поиск")
	}
	return searcher.Search(ctx, def, query, mode)
}

func (a *App) preferFileMetadata(r catalog.Record) bool {
	if r.MetadataSource == catalog.MetadataOriginINPX {
		return false
	}
	if r.MetadataState != "basic" && r.MetadataState != "failed" {
		filename := filepath.Base(r.Location.Path)
		if !pdfMetadataIncomplete(r) || r.Location.Path == "" || r.Metadata.Title != strings.TrimSuffix(filename, filepath.Ext(filename)) {
			return false
		}
	}
	definition, err := a.FindSource(r.SourceID)
	return err == nil && definition.Kind == "files"
}

func pdfMetadataIncomplete(r catalog.Record) bool {
	return r.Format == "pdf" && r.MetadataState == "enriched" && r.MetadataSource == "embedded" &&
		(len(r.Metadata.Authors) == 0 || undeterminedLanguage(r.Metadata.Language))
}

func undeterminedLanguage(language string) bool {
	return language == "" || language == "und" || strings.HasPrefix(language, "und-")
}
