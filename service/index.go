package service

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/jobs"
	"libreshelf/source"
	"libreshelf/source/files"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const maxAdjacentINPXFolders = 128

// ScanSource ставит независимую задачу; повторный запрос возвращает уже выполняющийся скан.
func (a *App) ScanSource(id string) (jobs.Snapshot, error) {
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	def, err := a.FindSource(id)
	if err != nil {
		return jobs.Snapshot{}, err
	}
	return a.enqueueSourceScan(def)
}

func (a *App) activeSourceScan(id string) (jobs.Snapshot, bool) {
	if active := a.activeScans[id]; active != "" {
		if snapshot, err := a.Jobs.Get(active); err == nil && (snapshot.State == "queued" || snapshot.State == "running" || snapshot.State == "paused") {
			return snapshot, true
		}
	}
	return jobs.Snapshot{}, false
}

func (a *App) enqueueSourceScan(def source.Definition) (jobs.Snapshot, error) {
	if snapshot, active := a.activeSourceScan(def.ID); active {
		return snapshot, nil
	}
	job, err := a.Jobs.Submit("scan", "Индексация · "+def.Name, def.ID, func(ctx context.Context, p *jobs.Progress) error { return a.scan(ctx, def, p) })
	if err == nil {
		a.activeScans[def.ID] = job.ID
	}
	return job, err
}

func (a *App) scan(ctx context.Context, def source.Definition, p *jobs.Progress) error {
	if def.ID == managedSourceID {
		if err := a.lockManagedImport(ctx); err != nil {
			return err
		}
		defer a.unlockManagedImport()
		// Скан управляемого архива сохраняет аудиокниги, импортированные явно.
		def.Extensions = append(files.SelectedFormats(def), "mp3", "m4b", "audiobook")
	}
	previousHealth := a.SourceHealth(def.ID)
	a.setHealth(def.ID, "scanning")
	defer func() {
		if a.SourceHealth(def.ID) == "scanning" {
			if previousHealth == "scanning" {
				previousHealth = "unknown"
			}
			a.setHealth(def.ID, previousHealth)
		}
	}()
	var completeINPX map[string]string
	if def.Kind == "files" && def.ID != managedSourceID {
		folders, err := a.indexedINPXFolders(ctx, def)
		if err == nil && len(folders) != 0 {
			completeINPX = make(map[string]string)
			err = a.applyAdjacentINPX(ctx, def, folders, completeINPX, p)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			p.Report("inpx", 0, 0, err.Error())
		}
	}
	p.ReportLocalized("catalog", 0, 0, "Чтение каталога", "Reading the catalog", "Каталогты оқу")
	fingerprint := sourceFingerprint(ctx, def)
	previous, _ := a.loadFingerprint(def.ID)
	if def.Kind != "inpx" || fingerprint == "" || fingerprint != previous {
		provider, _ := a.Sources.Get(def.Kind)
		resumable, _ := provider.(source.ResumableProvider)
		canResume := resumable != nil && fingerprint != ""
		var generation int64
		var cursor source.ScanCursor
		var err error
		if canResume {
			generation, cursor, err = a.Catalog.BeginResumableScan(ctx, def.ID, fingerprint)
		} else {
			generation, err = a.Catalog.BeginScan(ctx, def.ID)
		}
		if err != nil {
			return err
		}
		batchSize := a.Config().Indexing.BatchSize
		batch := make([]source.Entry, 0, batchSize)
		count := int64(cursor.Entries)
		if count > 0 {
			p.ReportLocalized("catalog", count, 0, "Продолжение с сохранённой порции", "Resuming from the saved batch", "Сақталған топтамадан жалғастыру")
		}
		last := time.Now()
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			var err error
			if canResume {
				err = a.Catalog.UpsertResumableBatch(ctx, batch, generation, fingerprint, cursor)
			} else {
				err = a.Catalog.UpsertBatch(ctx, batch, generation)
			}
			if err != nil {
				return err
			}
			if def.Kind == "files" {
				for _, entry := range batch {
					if entry.Format == "pdf" && entry.Location.Path != "" {
						if err := a.inspectScannedPDF(ctx, entry); err != nil {
							return err
						}
					}
				}
			}
			batch = batch[:0]
			return nil
		}
		memberRoot := filepath.Join(a.DataDir, "imports", "members")
		inpxFolders := make(map[string]bool)
		accept := func(e source.Entry) error {
			if err := p.Checkpoint(); err != nil {
				return err
			}
			if filesInMemberArchive(memberRoot, e.Location) {
				return nil
			}
			// shortcut: автоматически проверяются до 128 папок с ZIP; для остальных доступен apply-inpx.
			if def.Kind == "files" && def.ID != managedSourceID && e.Location.Archive != "" && len(inpxFolders) < maxAdjacentINPXFolders {
				inpxFolders[filepath.Dir(e.Location.Archive)] = true
			}
			e.SourceID = def.ID
			batch = append(batch, e)
			count++
			if len(batch) >= batchSize {
				if err := flush(); err != nil {
					return err
				}
			}
			if time.Since(last) > 150*time.Millisecond {
				p.ReportLocalized("catalog", count, 0, "Каталог уже доступен для поиска", "The catalog is ready for search", "Каталог іздеуге қолжетімді")
				last = time.Now()
			}
			return nil
		}
		if canResume {
			err = resumable.ScanFrom(ctx, def, cursor, func(e source.Entry, at source.ScanCursor) error {
				cursor = at
				return accept(e)
			})
		} else {
			err = a.Sources.Scan(ctx, def, accept)
		}
		partial := errors.Is(err, source.ErrPartialScan)
		if err != nil && !partial {
			if errors.Is(err, context.Canceled) {
				return err
			}
			a.setHealth(def.ID, "offline")
			return fmt.Errorf("обход источника остановлен; прежние записи сохранены: %w", err)
		}
		if err = flush(); err != nil {
			return err
		}
		if canResume && sourceFingerprint(ctx, def) != fingerprint {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("INPX изменился во время обхода; повторите сканирование")
		}
		if def.Kind == "files" && !partial {
			err = a.Catalog.CompleteFilesScan(ctx, def, generation, files.SelectedFormats(def))
		} else {
			err = a.Catalog.CompleteScan(ctx, def.ID, generation, def.Kind != "opds" && !partial)
		}
		if err != nil {
			return err
		}
		p.ReportLocalized("catalog", count, count, "Каталог сохранён", "Catalog saved", "Каталог сақталды")
		a.invalidateFacets()
		if def.Kind == "inpx" && fingerprint != "" {
			_ = a.saveFingerprint(def.ID, fingerprint)
			_ = a.saveArchiveFingerprints(def.ID, map[string]string{})
		}
		if partial {
			p.ReportLocalized("catalog", count, count, "Загружена ограниченная часть OPDS; продолжение доступно в каталоге", "Part of the OPDS catalog was loaded; continue browsing to see more", "OPDS каталогының бір бөлігі жүктелді; қалғанын каталогтан көруге болады")
		}
		if len(inpxFolders) > 0 {
			a.setHealth(def.ID, "online")
			if err := a.applyAdjacentINPX(ctx, def, inpxFolders, completeINPX, p); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				p.Report("inpx", 0, 0, err.Error())
			}
		}
	} else {
		p.ReportLocalized("catalog", 0, 0, "INPX не изменился; проверяются только архивы", "INPX has not changed; only archives are being checked", "INPX өзгермеді; тек архивтер тексеріліп жатыр")
	}
	if def.Kind == "inpx" {
		if err := a.checkArchives(ctx, def, p); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			a.setHealth(def.ID, "offline")
			return err
		}
	}
	a.setHealth(def.ID, "online")
	a.invalidateFacets()
	if a.Config().Indexing.EnrichOnImport {
		_, _ = a.Enrich(def.ID, 10000)
	}
	return nil
}

func (a *App) indexedINPXFolders(ctx context.Context, def source.Definition) (map[string]bool, error) {
	archives, err := a.Catalog.IndexedArchivePaths(ctx, def.ID)
	if err != nil || len(archives) == 0 {
		return nil, err
	}
	root, err := filepath.Abs(def.Path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	var singleArchive string
	if !info.IsDir() {
		singleArchive = root
		root = filepath.Dir(root)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	folders := make(map[string]bool)
	for _, archive := range archives {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if (singleArchive != "" && archive != singleArchive) || !strings.EqualFold(filepath.Ext(archive), ".zip") {
			continue
		}
		folder := filepath.Dir(archive)
		rel, err := filepath.Rel(root, folder)
		if err != nil || !filepath.IsLocal(rel) || (!def.Recursive && rel != ".") || folders[folder] {
			continue
		}
		if realFolder, err := filepath.EvalSymlinks(folder); err == nil && realFolder == filepath.Join(realRoot, rel) {
			folders[folder] = true
			if len(folders) == maxAdjacentINPXFolders {
				break
			}
		}
	}
	return folders, nil
}

func (a *App) applyAdjacentINPX(ctx context.Context, def source.Definition, folders map[string]bool, complete map[string]string, p *jobs.Progress) error {
	list := make([]string, 0, len(folders))
	for folder := range folders {
		list = append(list, folder)
	}
	sort.Strings(list)
	var failures error
	for _, folder := range list {
		if err := p.Checkpoint(); err != nil {
			return err
		}
		indices, limited, err := findPreviewINPX(ctx, folder)
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		if limited || len(indices) != 1 {
			continue
		}
		index := source.Definition{Kind: "inpx", Path: indices[0]}
		var fingerprint string
		if complete != nil {
			fingerprint = sourceFingerprint(ctx, index)
			if fingerprint != "" && complete[index.Path] == fingerprint {
				continue
			}
		}
		p.ReportLocalized("inpx", 0, 0, "Проверка строк INPX", "Checking INPX rows", "INPX жолдарын тексеру")
		result, err := a.overlayINPX(ctx, def.ID, index.Path, folder, false, func(processed, total int) error {
			if total > 0 {
				p.ReportLocalized("inpx", int64(processed), int64(total), "Сопоставление с архивами", "Matching against archives", "Архивтермен сәйкестендіру")
			} else {
				p.ReportLocalized("inpx", int64(processed), int64(total), "Проверка строк INPX", "Checking INPX rows", "INPX жолдарын тексеру")
			}
			return p.Checkpoint()
		})
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		if fingerprint != "" && result.Skipped == 0 && result.Conflicts == 0 && sourceFingerprint(ctx, index) == fingerprint {
			complete[index.Path] = fingerprint
		}
		p.ReportLocalized("inpx", int64(result.Scanned), int64(result.Scanned),
			fmt.Sprintf("Совпадений %d · конфликтов %d · пропущено %d", result.Matched, result.Conflicts, result.Skipped),
			fmt.Sprintf("Matches %d · conflicts %d · skipped %d", result.Matched, result.Conflicts, result.Skipped),
			fmt.Sprintf("Сәйкестіктер %d · қайшылықтар %d · өткізіп жіберілді %d", result.Matched, result.Conflicts, result.Skipped))
	}
	if failures != nil {
		return fmt.Errorf("не удалось применить INPX: %w", failures)
	}
	return ctx.Err()
}

func filesInMemberArchive(root string, location source.Locator) bool {
	filename := location.Archive
	if filename == "" {
		filename = location.Path
	}
	if !filepath.IsAbs(filename) {
		return false
	}
	rel, err := filepath.Rel(root, filename)
	return err == nil && filepath.IsLocal(rel)
}

func (a *App) inspectScannedPDF(ctx context.Context, entry source.Entry) error {
	record, err := a.Catalog.Get(ctx, catalog.ID(entry.SourceID, entry.Key))
	if err != nil {
		return err
	}
	if record.MetadataState != "basic" && !pdfMetadataIncomplete(record) {
		return nil
	}
	handler, err := a.Formats.ForFormat(entry.Format)
	if err != nil {
		return err
	}
	metadata, err := handler.Inspect(ctx, entry.Location.Path)
	if err != nil {
		// Недоступность Poppler или повреждение PDF не отменяют наблюдение файла.
		return ctx.Err()
	}
	if metadata.Title == record.Metadata.Title && len(metadata.Authors) == 0 && metadata.Language == "" && metadata.Description == "" {
		return nil
	}
	indexing := a.Config().Indexing
	if indexing.EnrichOnImport && record.MetadataState == "basic" && metadata.Language == "" {
		return nil
	}
	doc := &book.Document{Metadata: metadata}
	if previewer, ok := handler.(interface {
		PreviewCover(context.Context, string) (book.Resource, error)
	}); ok && record.CoverPath == "" && (indexing.ExtractVisibleCovers || indexing.EnrichOnImport) && handler.Capabilities().PageRendering {
		if cover, err := previewer.PreviewCover(ctx, entry.Location.Path); err == nil {
			doc.Metadata.CoverID = cover.ID
			doc.Resources = map[string]book.Resource{cover.ID: cover}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return a.storeDocumentMetadata(ctx, record, doc)
}

func (a *App) checkArchives(ctx context.Context, def source.Definition, p *jobs.Progress) error {
	root := def.ArchiveRoot
	if root == "" {
		root = filepath.Dir(def.Path)
	}
	if _, err := os.Stat(root); err != nil {
		return fmt.Errorf("каталог архивов недоступен; последнее наличие файлов сохранено: %w", err)
	}
	archives, err := a.Catalog.Archives(ctx, def.ID)
	if err != nil {
		return err
	}
	cache := a.loadArchiveFingerprints(def.ID)
	changed := false
	for i, archive := range archives {
		if err := p.Checkpoint(); err != nil {
			return err
		}
		p.Report("presence", int64(i), int64(len(archives)), filepath.Base(archive.Path))
		st, statErr := os.Stat(archive.Path)
		signature := "missing"
		if statErr == nil {
			signature = fmt.Sprintf("%d:%d", st.Size(), st.ModTime().UnixNano())
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("архив недоступен без подтверждённого отсутствия: %w", statErr)
		}
		if statErr != nil && cache[archive.Path] == signature {
			continue
		}
		state := ""
		members := map[string]bool{}
		if statErr != nil {
			state = "missing"
		} else {
			z, err := zip.OpenReader(archive.Path)
			if err != nil {
				state = "error"
			} else if len(z.File) > a.Config().Storage.MaxArchiveEntries {
				_ = z.Close()
				state = "error"
			} else {
				digest := sha256.New()
				_, _ = digest.Write([]byte(signature))
				for i, f := range z.File {
					if i%256 == 0 {
						if err := p.Checkpoint(); err != nil {
							_ = z.Close()
							return err
						}
					}
					members[f.Name] = true
					_, _ = fmt.Fprintf(digest, "%s:%d:%d;", f.Name, f.CRC32, f.UncompressedSize64)
				}
				signature = hex.EncodeToString(digest.Sum(nil))
				_ = z.Close()
			}
		}
		if state != "error" && cache[archive.Path] == signature {
			continue
		}
		if err = a.Resolver.InvalidateArchive(archive.Path); err != nil {
			return err
		}
		if err = a.Catalog.CheckArchiveVersion(ctx, def.ID, archive.Path, state, members, state+":"+signature); err != nil {
			return err
		}
		if state == "error" {
			delete(cache, archive.Path)
		} else {
			cache[archive.Path] = signature
		}
		changed = true
	}
	if changed {
		_ = a.saveArchiveFingerprints(def.ID, cache)
	}
	p.ReportLocalized("presence", int64(len(archives)), int64(len(archives)), "Наличие файлов проверено без распаковки книг", "File availability checked without unpacking books", "Кітаптарды ашпай файлдардың бар-жоғы тексерілді")
	return nil
}

func sourceFingerprint(ctx context.Context, def source.Definition) string {
	if def.Path == "" {
		return ""
	}
	st, err := os.Stat(def.Path)
	if err != nil {
		return ""
	}
	data, _ := json.Marshal(def)
	hash := sha256.New()
	_, _ = hash.Write(data)
	_, _ = fmt.Fprintf(hash, "%d:%d", st.Size(), st.ModTime().UnixNano())
	if def.Kind == "inpx" {
		archive, err := zip.OpenReader(def.Path)
		if err != nil {
			return ""
		}
		defer archive.Close()
		for _, entry := range archive.File {
			if ctx.Err() != nil {
				return ""
			}
			_, _ = fmt.Fprintf(hash, "\x00%s:%d:%d:%d", entry.Name, entry.CRC32, entry.CompressedSize64, entry.UncompressedSize64)
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}
func (a *App) fingerprintPath(id, suffix string) string {
	return filepath.Join(a.DataDir, "checkpoints", id+suffix+".json")
}
func (a *App) loadFingerprint(id string) (string, error) {
	b, err := os.ReadFile(a.fingerprintPath(id, ""))
	return strings.TrimSpace(string(b)), err
}
func (a *App) saveFingerprint(id, value string) error {
	return atomicWrite(a.fingerprintPath(id, ""), []byte(value))
}
func (a *App) loadArchiveFingerprints(id string) map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(a.fingerprintPath(id, "-archives"))
	if err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}
func (a *App) saveArchiveFingerprints(id string, value map[string]string) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return atomicWrite(a.fingerprintPath(id, "-archives"), b)
}

func atomicWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".write-*")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	if _, err = file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
