package service

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/jobs"
	"libreshelf/source"
)

var ErrComicAliasScanActive = errors.New("дождитесь окончания текущего обновления источника")

// ComicAliasSource ограничивает варианты серий подключёнными файловыми источниками владельца.
func ComicAliasSource(def source.Definition) bool {
	return def.Kind == "files" && def.Path != "" && def.ID != managedSourceID &&
		!strings.HasPrefix(def.ID, managedSourceID+"-")
}

func (a *App) SetSourceComicAliases(ctx context.Context, id string, rules []book.ComicSeriesAlias) error {
	if catalog.ProfileID(ctx) != "" {
		return os.ErrPermission
	}
	return a.Settings.Update(func(c *config.Config) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		for i := range c.Sources {
			if c.Sources[i].ID == id && ComicAliasSource(c.Sources[i]) {
				c.Sources[i].ComicSeriesAliases = slices.Clone(rules)
				return nil
			}
		}
		return os.ErrNotExist
	})
}

func (a *App) ScanSourceComicAliases(ctx context.Context, id string) (jobs.Snapshot, error) {
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	if err := ctx.Err(); err != nil {
		return jobs.Snapshot{}, err
	}
	if catalog.ProfileID(ctx) != "" {
		return jobs.Snapshot{}, os.ErrPermission
	}
	def, err := a.FindSource(id)
	if err != nil || !ComicAliasSource(def) || !def.Enabled {
		return jobs.Snapshot{}, os.ErrNotExist
	}
	if _, active := a.activeSourceScan(id); active {
		return jobs.Snapshot{}, ErrComicAliasScanActive
	}
	return a.enqueueSourceScan(def)
}
