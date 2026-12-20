package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/jobs"
	"libreshelf/reader"
	"libreshelf/source"
)

var ErrFolderEnrichBusy = errors.New("дождитесь окончания текущего обхода или извлечения сведений")

// EnrichSourceFolder извлекает только встроенные сведения и обложки выбранной подпапки.
func (a *App) EnrichSourceFolder(ctx context.Context, id, folderID string) (jobs.Snapshot, error) {
	def, folder, err := a.sourceINPXFolder(ctx, id, folderID)
	if err != nil {
		return jobs.Snapshot{}, err
	}
	if !def.Enabled || !def.Recursive {
		return jobs.Snapshot{}, os.ErrNotExist
	}
	root, err := folderINPXRoot(ctx, def, folder, false)
	if err != nil {
		return jobs.Snapshot{}, err
	}
	initialRoot, err := os.Stat(root)
	if err != nil {
		return jobs.Snapshot{}, err
	}
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	if _, scanning := a.activeSourceScan(id); scanning {
		return jobs.Snapshot{}, ErrFolderEnrichBusy
	}
	key := folderINPXIndexKey(id, root)
	a.enrichMu.Lock()
	defer a.enrichMu.Unlock()
	if err := ctx.Err(); err != nil {
		return jobs.Snapshot{}, err
	}
	if current, err := a.Jobs.Get(a.activeEnrich); err == nil && folderEnrichActive(current) {
		if a.enrichFolder == key {
			return current, nil
		}
		return jobs.Snapshot{}, ErrFolderEnrichBusy
	}
	job, err := a.Jobs.Submit("enrich", "Встроенные сведения", id, func(ctx context.Context, p *jobs.Progress) error {
		return a.runFolderEnrich(ctx, p, def, folder, root, initialRoot)
	})
	if err == nil {
		a.activeEnrich, a.enrichFolder, a.enrichWorkers = job.ID, key, 0
		if a.folderEnrichJobs == nil {
			a.folderEnrichJobs = make(map[string]string)
		}
		for folder, jobID := range a.folderEnrichJobs {
			if _, err := a.Jobs.Get(jobID); err != nil {
				delete(a.folderEnrichJobs, folder)
			}
		}
		a.folderEnrichJobs[key] = job.ID
	}
	return job, err
}

func folderEnrichActive(job jobs.Snapshot) bool {
	return job.State == "queued" || job.State == "running" || job.State == "paused"
}

func (a *App) folderMetadataJob(key string) *jobs.Snapshot {
	a.enrichMu.Lock()
	defer a.enrichMu.Unlock()
	if job, err := a.Jobs.Get(a.folderEnrichJobs[key]); err == nil {
		return &job
	}
	return nil
}

// CancelSourceFolderEnrichment отменяет проверенную задачу той же подпапки.
func (a *App) CancelSourceFolderEnrichment(ctx context.Context, id, folderID, jobID string) (jobs.Snapshot, error) {
	def, folder, err := a.sourceINPXFolder(ctx, id, folderID)
	if err != nil {
		return jobs.Snapshot{}, err
	}
	root, err := filepath.Abs(filepath.Join(def.Path, filepath.FromSlash(folder)))
	if err != nil {
		return jobs.Snapshot{}, err
	}
	a.enrichMu.Lock()
	defer a.enrichMu.Unlock()
	if a.enrichFolder != folderINPXIndexKey(id, root) || jobID != a.activeEnrich {
		return jobs.Snapshot{}, os.ErrNotExist
	}
	if err := a.Jobs.Control(jobID, "cancel"); err != nil {
		return jobs.Snapshot{}, err
	}
	return a.Jobs.Get(jobID)
}

func (a *App) runFolderEnrich(ctx context.Context, p *jobs.Progress, def source.Definition, folder, root string, initialRoot os.FileInfo) error {
	defer a.invalidateFacets()
	validate := func(commit func() error) error {
		return a.Settings.WithSource(def.ID, func(current source.Definition) error {
			if current.Path != def.Path || current.Kind != "files" || !current.Enabled || !current.Recursive || !slices.Contains(current.INPXFolders, folder) {
				return errINPXSourceChanged
			}
			if _, err := folderINPXRoot(ctx, current, folder, false); err != nil {
				return errINPXSourceChanged
			}
			actual, err := os.Stat(root)
			if err != nil || !os.SameFile(initialRoot, actual) {
				return errINPXSourceChanged
			}
			if commit != nil {
				return commit()
			}
			return nil
		})
	}
	const message = "Чтение встроенных сведений"
	var processed, failures int64
	var after string
	for {
		if err := p.Checkpoint(); err != nil {
			return err
		}
		if err := validate(nil); err != nil {
			return err
		}
		ids, next, err := a.Catalog.UnenrichedFolderPage(ctx, def.ID, folder, root, after)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
		after = next
		for _, id := range ids {
			if err := p.Checkpoint(); err != nil {
				return err
			}
			if err := validate(nil); err != nil {
				return err
			}
			failed, err := a.enrichFolderBook(ctx, def.ID, root, id, validate)
			if err != nil {
				return err
			}
			if failed {
				failures++
			}
			processed++
			p.ReportLocalized("metadata", processed, 0, message, "Reading embedded metadata", "Кірістірілген метадеректерді оқу")
		}
	}
	p.ReportLocalized("metadata", processed, processed,
		fmt.Sprintf("Проверено %d; недоступно или повреждено: %d", processed, failures),
		fmt.Sprintf("Checked %d; unavailable or damaged: %d", processed, failures),
		fmt.Sprintf("Тексерілді %d; қолжетімсіз немесе зақымдалған: %d", processed, failures))
	return nil
}

func (a *App) enrichFolderBook(ctx context.Context, sourceID, root, id string, validate func(func() error) error) (bool, error) {
	record, err := a.Catalog.Get(ctx, id)
	if catalog.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if record.SourceID != sourceID || record.Location.URL != "" || !filesInMemberArchive(root, record.Location) {
		return false, nil
	}
	if record.MetadataState != "basic" && record.MetadataState != "failed" || record.IndexDeleted || !record.IndexPresent ||
		record.Availability == "missing" || record.Availability == "offline" || record.Availability == "error" || record.Availability == "remote" {
		return false, nil
	}
	var saveError error
	needLanguage := record.Metadata.Language == "" || record.Metadata.Language == "und"
	err = a.Reader.InspectMetadata(ctx, record.Location, record.Format, record.TextEncoding, needLanguage, func(doc *book.Document) error {
		change, err := a.prepareDocumentMetadata(ctx, record, doc)
		if err == nil && (change.Metadata != nil || change.Cover != nil) {
			err = validate(func() error { return a.Catalog.ApplyObservedDetails(ctx, record, change) })
			if errors.Is(err, errINPXSourceChanged) && change.Cover != nil {
				_ = os.Remove(change.Cover.Path)
			}
		}
		saveError = err
		return err
	})
	if saveError != nil {
		return false, saveError
	}
	if err == nil || ctx.Err() != nil || errors.Is(err, reader.ErrCacheBusy) {
		return false, err
	}
	return true, nil
}
