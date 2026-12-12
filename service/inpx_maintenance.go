package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"libreshelf/catalog"
	"libreshelf/source"
)

const inpxCheckInterval = 3 * time.Second

var (
	errINPXForeground    = errors.New("чтение в приоритете")
	errINPXSourceChanged = errors.New("настройки источника изменились во время обновления INPX")
)

type inpxCheck struct {
	path   string
	result string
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
	var failures error
	for _, def := range a.Config().Sources {
		if ctx.Err() != nil || a.archiveForegroundUntil().After(time.Now()) {
			break
		}
		if !def.Enabled || !def.MaintainINPX || def.Kind != "files" {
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
		} else if err := a.refreshSourceINPX(ctx, def); err != nil && !errors.Is(err, errINPXForeground) {
			check.result = "error"
			failures = errors.Join(failures, fmt.Errorf("обновление INPX источника %s: %w", def.ID, err))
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
	if kind != "books" && kind != "comics" {
		return nil, os.ErrNotExist
	}
	root, err := os.OpenRoot(a.DataDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir := filepath.Join("indices", inpxIndexKey(ctx, id))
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
	revisions, err := a.Catalog.INPXRevisions(ctx, def.ID)
	if err != nil {
		return err
	}
	root, err := filepath.Abs(def.Path)
	if err != nil {
		return err
	}
	indexRoot := filepath.Join(a.DataDir, "indices")
	dir := filepath.Join(indexRoot, inpxIndexKey(ctx, def.ID))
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
	enumerate := a.Catalog.EnumerateINPX
	if catalog.ProfileID(ctx) != "" {
		enumerate = a.Catalog.EnumeratePrivateINPX
	}
	rootKey := inpxPublicationRootKey(root)
	var failures error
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
		control := inpxExportControl{
			stamp:      rootKey + ":" + strconv.FormatInt(item.revision, 10),
			checkpoint: checkpoint,
			publish:    func(commit func() error) error { return a.publishSourceINPX(ctx, def, commit) },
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
