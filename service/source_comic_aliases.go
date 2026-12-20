package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/jobs"
	"libreshelf/source"
	"libreshelf/source/files"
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
	job, err := a.Jobs.Submit("scan", "Обновление серий · "+def.Name, id, func(ctx context.Context, p *jobs.Progress) error {
		return a.backfillComicFilenames(ctx, def, p)
	})
	if err == nil {
		a.activeScans[id] = job.ID
	}
	return job, err
}

func (a *App) backfillComicFilenames(ctx context.Context, def source.Definition, p *jobs.Progress) error {
	root, err := filepath.Abs(def.Path)
	if err != nil {
		return err
	}
	info, err := os.Stat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return errors.New("источник должен быть файлом или каталогом")
	}
	aliases, formats := book.CompileComicSeriesAliases(def.ComicSeriesAliases), files.SelectedFormats(def)
	infer := func(loc source.Locator, applyAliases bool) book.Metadata {
		name := loc.Path
		if loc.Archive != "" {
			name = loc.Member
		}
		if !slices.Contains(formats, source.NormalizeFormat(filepath.Ext(name))) {
			return book.Metadata{}
		}
		rules := aliases
		if !applyAliases {
			rules = nil
		}
		return files.IndexedComicMetadata(root, info.IsDir(), def.Recursive, loc, rules)
	}
	var after string
	var examined, changed int
	for {
		if err := p.Checkpoint(); err != nil {
			return err
		}
		var page, updated int
		err = a.Settings.WithSource(def.ID, func(current source.Definition) error {
			if !current.Enabled || current.Path != def.Path || current.Kind != def.Kind || current.Recursive != def.Recursive ||
				!slices.Equal(current.Extensions, def.Extensions) || !slices.Equal(current.ComicSeriesAliases, def.ComicSeriesAliases) {
				return errors.New("настройки источника изменились, запустите обновление серий повторно")
			}
			var err error
			after, page, updated, err = a.Catalog.BackfillComicFilenameBatch(ctx, def.ID, after, infer)
			return err
		})
		if err != nil {
			return err
		}
		examined, changed = examined+page, changed+updated
		message := fmt.Sprintf("Обновлено выпусков: %d", changed)
		english := fmt.Sprintf("Issues updated: %d", changed)
		kazakh := fmt.Sprintf("Жаңартылған шығарылымдар: %d", changed)
		if after == "" {
			p.ReportLocalized("comics", int64(examined), int64(examined), message, english, kazakh)
			return nil
		}
		p.ReportLocalized("comics", int64(examined), 0, message, english, kazakh)
	}
}
