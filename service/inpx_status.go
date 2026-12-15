package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/jobs"
	"libreshelf/source"
)

type SourceINPXView struct {
	MaintainINPX bool               `json:"maintain_inpx"`
	Items        []INPXStatus       `json:"items"`
	Folders      []FolderINPXStatus `json:"folders"`
	ScanJob      *jobs.Snapshot     `json:"scan_job,omitempty"`
}

type FolderINPXStatus struct {
	ID          string             `json:"id"`
	Path        string             `json:"path"`
	Label       string             `json:"label"`
	Items       []INPXStatus       `json:"items"`
	MetadataJob *jobs.Snapshot     `json:"metadata_job,omitempty"`
	Catalog     *FolderINPXCatalog `json:"catalog,omitempty"`
}

type FolderINPXCatalog struct {
	Available     bool  `json:"available"`
	Indexed       int64 `json:"indexed"`
	NeedsMetadata int64 `json:"needs_metadata"`
}

type INPXStatus struct {
	Kind        string `json:"kind"`
	State       string `json:"state"`
	PublishedAt int64  `json:"published_at,omitempty"`
}

// SourceINPXStatus сообщает о последней исправной публикации и её соответствии каталогу.
func (a *App) SourceINPXStatus(ctx context.Context, id string) (SourceINPXView, error) {
	return a.SourceINPXStatusWithCounts(ctx, id, "")
}

// SourceINPXStatusWithCounts дополняет статус всех папок или одной выбранной папки.
func (a *App) SourceINPXStatusWithCounts(ctx context.Context, id, counts string) (SourceINPXView, error) {
	def, err := a.sharedINPXSource(ctx, id)
	if err != nil {
		return SourceINPXView{}, err
	}
	revisions, err := a.Catalog.INPXRevisions(ctx, id)
	if err != nil {
		return SourceINPXView{}, err
	}
	root, err := filepath.Abs(def.Path)
	if err != nil {
		return SourceINPXView{}, err
	}
	a.healthMu.RLock()
	check, health := a.inpxChecks[id], a.sourceHealth[id]
	a.healthMu.RUnlock()
	if check.path != def.Path {
		check = inpxCheck{}
	}
	status := func(root string, revisions catalog.INPXRevisions, enabled, checked, scoped bool, result string, open func(string) (*os.File, error)) []INPXStatus {
		rootKey := inpxPublicationRootKey(root)
		items := []INPXStatus{{Kind: "books"}, {Kind: "comics"}}
		for i, revision := range []int64{revisions.Books, revisions.Comics} {
			item := &items[i]
			item.State = "pending"
			index, err := open(item.Kind)
			var current bool
			if err == nil {
				if published, ok := readINPXPublication(index); ok && (!scoped || published.rootKey == rootKey) {
					item.PublishedAt = published.timestamp
					current = published.rootKey == rootKey && published.revision == revision
				}
				_ = index.Close()
			}
			switch {
			case !enabled:
				item.State = "disabled"
			case health == "offline" || result == "offline":
				item.State = "offline"
			case health == "scanning":
			case current && checked:
				item.State = "ready"
			case result == "error":
				item.State = "error"
			}
		}
		return items
	}
	items := status(root, revisions, def.Enabled && def.MaintainINPX, check.path != "", false, check.result, func(kind string) (*os.File, error) {
		return a.openMaintainedINPX(ctx, id, kind)
	})
	folders := make([]FolderINPXStatus, 0, len(def.INPXFolders))
	labels := source.INPXFolderLabels(def.INPXFolders)
	countsFound := counts == "" || counts == "all"
	for i, folder := range def.INPXFolders {
		folderResult, checked := check.folders[folder]
		if check.result == "offline" {
			folderResult = "offline"
		}
		folderRoot := filepath.Join(root, filepath.FromSlash(folder))
		folderRevisions, err := a.Catalog.INPXFolderRevisions(ctx, id, folder)
		if err != nil && !catalog.IsNotFound(err) {
			return SourceINPXView{}, err
		}
		items := status(folderRoot, folderRevisions, def.Enabled && def.Recursive, checked && err == nil, true, folderResult, func(kind string) (*os.File, error) {
			return a.openFolderINPX(ctx, def, folder, kind)
		})
		folderID := source.StableKey(folder)
		entry := FolderINPXStatus{ID: folderID, Path: folder, Label: labels[i], Items: items,
			MetadataJob: a.folderMetadataJob(folderINPXIndexKey(def.ID, folderRoot))}
		if counts == "all" || counts == folderID {
			countsFound = true
			indexed, needsMetadata, err := a.Catalog.FolderEnrichmentCounts(ctx, def.ID, folder, folderRoot)
			if err != nil {
				return SourceINPXView{}, err
			}
			_, folderErr := folderINPXRoot(ctx, def, folder, false)
			entry.Catalog = &FolderINPXCatalog{Available: folderErr == nil, Indexed: indexed, NeedsMetadata: needsMetadata}
		}
		folders = append(folders, entry)
	}
	if !countsFound {
		return SourceINPXView{}, os.ErrNotExist
	}
	view := SourceINPXView{MaintainINPX: def.MaintainINPX, Items: items, Folders: folders}
	a.scanMu.Lock()
	if job, active := a.activeSourceScan(id); active {
		view.ScanJob = &job
	}
	a.scanMu.Unlock()
	return view, nil
}

var ErrINPXSourceFolder = errors.New("для обновляемого INPX нужна локальная папка")

func validateINPXSourceFolder(path string) error {
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return ErrINPXSourceFolder
	}
	return nil
}

// SetSourceINPX меняет автообновление индексов всего источника.
func (a *App) SetSourceINPX(ctx context.Context, id string, maintain bool) error {
	return a.SetSourceINPXWithFolders(ctx, id, maintain, nil)
}

// SetSourceINPXWithFolders сохраняет выбранные вложенные папки одной операцией.
func (a *App) SetSourceINPXWithFolders(ctx context.Context, id string, maintain bool, folders []string) error {
	def, err := a.sharedINPXSource(ctx, id)
	if err != nil {
		return err
	}
	if maintain {
		if err := validateINPXSourceFolder(def.Path); err != nil {
			return err
		}
	}
	if err := source.ValidateINPXFolders(folders); err != nil {
		return err
	}
	for _, folder := range folders {
		if slices.Contains(def.INPXFolders, folder) {
			continue
		}
		if !def.Recursive {
			return fmt.Errorf("%w: включите обход вложенных папок", source.ErrINPXFolders)
		}
		if _, err := folderINPXRoot(ctx, def, folder, true); err != nil {
			if errors.Is(err, errINPXFolderSpelling) {
				return err
			}
			return fmt.Errorf("%w: папка %q недоступна", source.ErrINPXFolders, folder)
		}
	}
	return a.Settings.Update(func(c *config.Config) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		for i := range c.Sources {
			current := &c.Sources[i]
			if current.ID != id || current.Kind != "files" || current.Path != def.Path {
				continue
			}
			if folders != nil {
				if current.Recursive != def.Recursive {
					return fmt.Errorf("%w: настройки обхода изменились, повторите попытку", source.ErrINPXFolders)
				}
				current.INPXFolders = folders
			}
			current.MaintainINPX = maintain
			return nil
		}
		return os.ErrNotExist
	})
}

// OpenSourceINPX возвращает индекс подключённого файлового источника из области владельца.
func (a *App) OpenSourceINPX(ctx context.Context, id, kind string) (*os.File, error) {
	if _, err := a.sharedINPXSource(ctx, id); err != nil {
		return nil, err
	}
	file, err := a.openMaintainedINPX(ctx, id, kind)
	if err != nil {
		return nil, err
	}
	if _, ok := readINPXPublication(file); ok {
		return file, nil
	}
	_ = file.Close()
	return nil, os.ErrNotExist
}

// OpenSourceFolderINPX скачивает последнюю публикацию настроенной вложенной папки.
func (a *App) OpenSourceFolderINPX(ctx context.Context, id, folderID, kind string) (*os.File, error) {
	def, folder, err := a.sourceINPXFolder(ctx, id, folderID)
	if err != nil {
		return nil, err
	}
	root, err := filepath.Abs(def.Path)
	if err != nil {
		return nil, err
	}
	file, err := a.openFolderINPX(ctx, def, folder, kind)
	if err != nil {
		return nil, err
	}
	folderRoot := filepath.Join(root, filepath.FromSlash(folder))
	if published, ok := readINPXPublication(file); ok && published.rootKey == inpxPublicationRootKey(folderRoot) {
		return file, nil
	}
	_ = file.Close()
	return nil, os.ErrNotExist
}

func (a *App) sourceINPXFolder(ctx context.Context, id, folderID string) (source.Definition, string, error) {
	def, err := a.sharedINPXSource(ctx, id)
	if err != nil {
		return def, "", err
	}
	for _, folder := range def.INPXFolders {
		if source.StableKey(folder) == folderID {
			return def, folder, nil
		}
	}
	return def, "", os.ErrNotExist
}

func (a *App) sharedINPXSource(ctx context.Context, id string) (source.Definition, error) {
	if catalog.ProfileID(ctx) != "" {
		return source.Definition{}, os.ErrPermission
	}
	def, err := a.FindSource(id)
	if err != nil || def.Kind != "files" {
		return source.Definition{}, os.ErrNotExist
	}
	return def, nil
}
