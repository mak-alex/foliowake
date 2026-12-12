package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"libreshelf/catalog"
	"libreshelf/source"
)

const inpxCheckInterval = 3 * time.Second

var errINPXForeground = errors.New("чтение в приоритете")

type inpxPublished struct {
	Root     string `json:"root"`
	Revision int64  `json:"revision"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

func (a *App) maintainINPX() {
	defer a.wg.Done()
	ctx := catalog.WithProfile(a.ctx, "")
	ticker := time.NewTicker(inpxCheckInterval)
	defer ticker.Stop()
	lastFailure := ""
	for ctx.Err() == nil {
		if err := a.refreshINPX(ctx); err != nil && ctx.Err() == nil {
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
		if !def.Enabled || !def.MaintainINPX || def.Kind != "files" || a.SourceHealth(def.ID) == "offline" {
			continue
		}
		a.scanMu.Lock()
		_, scanning := a.activeSourceScan(def.ID)
		a.scanMu.Unlock()
		if scanning {
			continue
		}
		if err := a.refreshSourceINPX(ctx, def); err != nil && !errors.Is(err, errINPXForeground) {
			failures = errors.Join(failures, fmt.Errorf("обновление INPX источника %s: %w", def.ID, err))
		}
	}
	return failures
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
	dir := filepath.Join(indexRoot, source.StableKey(def.ID))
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
	var failures error
	for _, item := range []struct {
		kind     string
		revision int64
	}{{"books", revisions.Books}, {"comics", revisions.Comics}} {
		output := filepath.Join(dir, item.kind+".inpx")
		statePath := output + ".json"
		if inpxPublishedCurrent(output, statePath, root, item.revision) {
			continue
		}
		if err := checkpoint(); err != nil {
			return err
		}
		if _, err := exportINPX(ctx, a.Catalog, root, item.kind, output, def.ID, checkpoint); err != nil {
			if _, statErr := os.Stat(root); statErr != nil || errors.Is(err, errINPXForeground) {
				return failures
			}
			failures = errors.Join(failures, err)
			continue
		}
		info, err := os.Lstat(output)
		if err != nil {
			return errors.Join(failures, err)
		}
		published := inpxPublished{root, item.revision, info.Size(), info.ModTime().UnixNano()}
		data, err := json.Marshal(published)
		if err != nil {
			return errors.Join(failures, err)
		}
		failures = errors.Join(failures, atomicWrite(statePath, data))
	}
	return failures
}

func inpxPublishedCurrent(output, statePath, root string, revision int64) bool {
	info, err := os.Lstat(output)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	state, err := os.Lstat(statePath)
	if err != nil || !state.Mode().IsRegular() || state.Size() > 16384 {
		return false
	}
	last, err := os.ReadFile(statePath)
	var published inpxPublished
	return err == nil && json.Unmarshal(last, &published) == nil &&
		published == (inpxPublished{root, revision, info.Size(), info.ModTime().UnixNano()})
}
