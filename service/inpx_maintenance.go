package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"libreshelf/catalog"
	"libreshelf/source"
)

const inpxCheckInterval = 3 * time.Second

var (
	errINPXForeground     = errors.New("чтение в приоритете")
	errINPXSourceChanged  = errors.New("настройки источника изменились во время обновления INPX")
	errINPXFolderSpelling = fmt.Errorf("%w: скопируйте точное имя папки с диска, сохранив регистр и написание", source.ErrINPXFolders)
)

type inpxCheck struct {
	path    string
	result  string
	folders map[string]string
}

func (a *App) maintainINPX() {
	defer a.wg.Done()
	ctx := catalog.WithProfile(a.ctx, "")
	ticker := time.NewTicker(inpxCheckInterval)
	defer ticker.Stop()
	lastFailure, profileCursor := "", ""
	for ctx.Err() == nil {
		if err := errors.Join(a.refreshINPX(ctx), a.refreshProfileINPX(ctx, &profileCursor)); err != nil && ctx.Err() == nil {
			if err.Error() != lastFailure {
				lastFailure = err.Error()
				log.Print(err)
			}
		} else {
			lastFailure = ""
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *App) refreshINPX(ctx context.Context) error {
	if ctx.Err() != nil || a.archiveForegroundUntil().After(time.Now()) {
		return ctx.Err()
	}
	sources := a.Config().Sources
	if err := a.Catalog.SyncINPXFolderRevisions(ctx, sources); err != nil {
		return err
	}
	var failures error
	for _, def := range sources {
		if ctx.Err() != nil || a.archiveForegroundUntil().After(time.Now()) {
			break
		}
		hasFolders := def.Recursive && len(def.INPXFolders) != 0
		if !def.Enabled || (!def.MaintainINPX && !hasFolders) || def.Kind != "files" {
			continue
		}
		a.scanMu.Lock()
		_, scanning := a.activeSourceScan(def.ID)
		a.scanMu.Unlock()
		if scanning {
			continue
		}
		check := inpxCheck{path: def.Path}
		if info, err := os.Stat(def.Path); a.SourceHealth(def.ID) == "offline" || err != nil || !info.IsDir() {
			check.result = "offline"
		} else {
			if def.MaintainINPX {
				if err := a.refreshSourceINPX(ctx, def); err != nil && !errors.Is(err, errINPXForeground) {
					check.result = "error"
					failures = errors.Join(failures, fmt.Errorf("обновление INPX источника %s: %w", def.ID, err))
				}
			}
			if hasFolders {
				check.folders = make(map[string]string, len(def.INPXFolders))
				for _, folder := range def.INPXFolders {
					if ctx.Err() != nil || a.archiveForegroundUntil().After(time.Now()) {
						break
					}
					root, err := folderINPXRoot(ctx, def, folder, false)
					if err != nil {
						check.folders[folder] = "offline"
						continue
					}
					err = a.refreshINPXScope(ctx, def, root, folder)
					if errors.Is(err, errINPXForeground) {
						break
					}
					if err != nil {
						check.folders[folder] = "error"
						failures = errors.Join(failures, fmt.Errorf("обновление INPX папки %s/%s: %w", def.ID, folder, err))
					} else {
						check.folders[folder] = ""
					}
				}
			}
		}
		a.healthMu.Lock()
		a.inpxChecks[def.ID] = check
		a.healthMu.Unlock()
	}
	return failures
}

func (a *App) refreshProfileINPX(ctx context.Context, cursor *string) error {
	if ctx.Err() != nil || a.archiveForegroundUntil().After(time.Now()) {
		return nil
	}
	const batchSize = 8
	ids, err := a.Catalog.INPXProfilePage(ctx, managedSourceID+"-", *cursor, batchSize)
	if err != nil {
		return err
	}
	var failures error
	for _, id := range ids {
		if ctx.Err() != nil || a.archiveForegroundUntil().After(time.Now()) {
			return failures
		}
		*cursor = id
		if !catalog.ValidProfileID(id) {
			continue
		}
		profile := catalog.WithProfile(ctx, id)
		def := source.Definition{ID: managedSource(profile), Path: memberManagedDirectory(a.DataDir, id)}
		if err := a.refreshSourceINPX(profile, def); err != nil && !errors.Is(err, errINPXForeground) {
			failures = errors.Join(failures, err)
		}
	}
	if len(ids) < batchSize {
		*cursor = ""
	}
	return failures
}

func inpxIndexKey(ctx context.Context, sourceID string) string {
	if profile := catalog.ProfileID(ctx); profile != "" {
		return source.StableKey("profile", profile)
	}
	return source.StableKey(sourceID)
}

// OpenProfileINPX открывает последний опубликованный индекс текущего личного профиля.
func (a *App) OpenProfileINPX(ctx context.Context, kind string) (*os.File, error) {
	if !catalog.ValidProfileID(catalog.ProfileID(ctx)) {
		return nil, os.ErrPermission
	}
	return a.openMaintainedINPX(ctx, managedSource(ctx), kind)
}

func (a *App) openMaintainedINPX(ctx context.Context, id, kind string) (*os.File, error) {
	return a.openINPXIn(inpxIndexKey(ctx, id), kind)
}

func folderINPXRoot(ctx context.Context, def source.Definition, folder string, exact bool) (string, error) {
	if err := source.ValidateINPXFolders([]string{folder}); err != nil {
		return "", err
	}
	base, err := filepath.Abs(def.Path)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return "", err
	}
	defer root.Close()
	relative := "."
	for _, segment := range strings.Split(folder, "/") {
		child := filepath.Join(relative, segment)
		info, err := root.Lstat(child)
		if err != nil || !info.IsDir() {
			return "", os.ErrNotExist
		}
		if exact {
			if err := checkINPXFolderName(ctx, root, relative, segment); err != nil {
				return "", err
			}
		}
		relative = child
	}
	return filepath.Join(base, relative), nil
}

func checkINPXFolderName(ctx context.Context, root *os.Root, parent, name string) error {
	dir, err := root.Open(parent)
	if err != nil {
		return err
	}
	defer dir.Close()
	for ctx.Err() == nil {
		entries, err := dir.ReadDir(128)
		for _, entry := range entries {
			if entry.IsDir() && entry.Name() == name {
				return nil
			}
		}
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%w: %q", errINPXFolderSpelling, name)
		}
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

func folderINPXIndexKey(id, root string) string {
	return source.StableKey("inpx-folder", id, root)
}

func (a *App) openFolderINPX(ctx context.Context, def source.Definition, folder, kind string) (*os.File, error) {
	if catalog.ProfileID(ctx) != "" {
		return nil, os.ErrPermission
	}
	base, err := filepath.Abs(def.Path)
	if err != nil {
		return nil, err
	}
	root := filepath.Join(base, filepath.FromSlash(folder))
	return a.openINPXIn(folderINPXIndexKey(def.ID, root), kind)
}

func (a *App) openINPXIn(key, kind string) (*os.File, error) {
	if kind != "books" && kind != "comics" {
		return nil, os.ErrNotExist
	}
	root, err := os.OpenRoot(a.DataDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir := filepath.Join("indices", key)
	for _, name := range []string{"indices", dir} {
		info, err := root.Lstat(name)
		if err != nil || !info.IsDir() {
			return nil, os.ErrNotExist
		}
	}
	name := filepath.Join(dir, kind+".inpx")
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, os.ErrNotExist
	}
	return root.Open(name)
}

func (a *App) publishSourceINPX(ctx context.Context, def source.Definition, commit func() error) error {
	if catalog.ProfileID(ctx) != "" {
		return commit()
	}
	return a.Settings.WithSource(def.ID, func(current source.Definition) error {
		if current.Kind != "files" || current.Path != def.Path || !current.Enabled || !current.MaintainINPX {
			return errINPXSourceChanged
		}
		return commit()
	})
}

func (a *App) refreshSourceINPX(ctx context.Context, def source.Definition) error {
	root, err := filepath.Abs(def.Path)
	if err != nil {
		return err
	}
	return a.refreshINPXScope(ctx, def, root, "")
}

func (a *App) refreshINPXScope(ctx context.Context, def source.Definition, root, folder string) error {
	var revisions catalog.INPXRevisions
	var err error
	if folder == "" {
		revisions, err = a.Catalog.INPXRevisions(ctx, def.ID)
	} else {
		revisions, err = a.Catalog.INPXFolderRevisions(ctx, def.ID, folder)
		if catalog.IsNotFound(err) {
			if _, rootErr := folderINPXRoot(ctx, def, folder, true); rootErr != nil {
				return rootErr
			}
		}
	}
	if err != nil {
		return err
	}
	key := inpxIndexKey(ctx, def.ID)
	enumerate := a.Catalog.EnumerateINPX
	publish := func(commit func() error) error { return a.publishSourceINPX(ctx, def, commit) }
	if folder != "" {
		key = folderINPXIndexKey(def.ID, root)
		original, err := os.Stat(root)
		if err != nil {
			return err
		}
		enumerate = func(ctx context.Context, id string, comics bool, yield func(source.Entry) error) error {
			return a.Catalog.EnumerateFolderINPX(ctx, id, folder, comics, yield)
		}
		publish = func(commit func() error) error {
			return a.Settings.WithSource(def.ID, func(current source.Definition) error {
				if current.Kind != "files" || current.Path != def.Path || !current.Enabled ||
					!current.Recursive || !slices.Contains(current.INPXFolders, folder) {
					return errINPXSourceChanged
				}
				currentRoot, err := folderINPXRoot(ctx, current, folder, false)
				if err != nil {
					return err
				}
				info, err := os.Stat(currentRoot)
				if err != nil || !os.SameFile(original, info) {
					return errINPXSourceChanged
				}
				return commit()
			})
		}
	} else if catalog.ProfileID(ctx) != "" {
		enumerate = a.Catalog.EnumeratePrivateINPX
	}
	indexRoot := filepath.Join(a.DataDir, "indices")
	dir := filepath.Join(indexRoot, key)
	for _, folder := range []string{indexRoot, dir} {
		if err := os.Mkdir(folder, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err := os.Lstat(folder)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("путь для обновляемых индексов должен быть обычной папкой")
		}
	}
	checkpoint := func() error {
		if a.archiveForegroundUntil().After(time.Now()) {
			return errINPXForeground
		}
		return ctx.Err()
	}
	rootKey := inpxPublicationRootKey(root)
	var failures error
	folderSpellingChecked := false
	for _, item := range []struct {
		kind     string
		revision int64
	}{{"books", revisions.Books}, {"comics", revisions.Comics}} {
		output := filepath.Join(dir, item.kind+".inpx")
		if inpxPublishedCurrent(output, rootKey, item.revision) {
			continue
		}
		if err := checkpoint(); err != nil {
			return err
		}
		// Проверяем исходные имена только перед сборкой, когда понадобились точные ключи каталога.
		if folder != "" && !folderSpellingChecked {
			if _, err := folderINPXRoot(ctx, def, folder, true); err != nil {
				return errors.Join(failures, err)
			}
			folderSpellingChecked = true
		}
		control := inpxExportControl{
			stamp:      rootKey + ":" + strconv.FormatInt(item.revision, 10),
			checkpoint: checkpoint,
			publish:    publish,
		}
		if _, err := exportINPX(ctx, enumerate, root, item.kind, output, def.ID, &control); err != nil {
			if _, statErr := os.Stat(root); statErr != nil || errors.Is(err, errINPXForeground) || errors.Is(err, errINPXSourceChanged) {
				return failures
			}
			failures = errors.Join(failures, err)
		}
	}
	return failures
}
