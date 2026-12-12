package service

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

	"libreshelf/book"
	"libreshelf/source"
	"libreshelf/source/files"
	"libreshelf/source/inpx"
)

// INPXOverlayResult учитывает прочитанные, сопоставленные и изменившиеся записи.
type INPXOverlayResult struct {
	Scanned int  `json:"scanned"`
	Matched int  `json:"matched"`
	Changed int  `json:"changed"`
	DryRun  bool `json:"dry_run"`
}

// OverlayINPX применяет сведения INPX к существующим записям файлового источника.
func (a *App) OverlayINPX(ctx context.Context, sourceID, indexPath, archiveRoot string, dryRun bool) (INPXOverlayResult, error) {
	return a.overlayINPX(ctx, sourceID, indexPath, archiveRoot, dryRun, nil)
}

func (a *App) overlayINPX(ctx context.Context, sourceID, indexPath, archiveRoot string, dryRun bool, checkpoint func(int) error) (INPXOverlayResult, error) {
	result := INPXOverlayResult{DryRun: dryRun}
	def, err := a.FindSource(sourceID)
	if err != nil {
		return result, err
	}
	if def.Kind != "files" {
		return result, errors.New("для обновления INPX требуется файловый источник")
	}
	root, err := filepath.Abs(def.Path)
	if err != nil {
		return result, err
	}
	info, err := os.Stat(root)
	if err != nil {
		return result, err
	}
	if !info.IsDir() {
		root = filepath.Dir(root)
	}
	batch := make([]source.Entry, 0, 128)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		matched, changed, err := a.Catalog.ApplyINPXBatch(ctx, sourceID, batch, dryRun, mergeINPXMetadata)
		result.Matched += matched
		result.Changed += changed
		if !dryRun && changed != 0 {
			a.invalidateFacets()
		}
		batch = batch[:0]
		return err
	}
	index := source.Definition{Kind: "inpx", Path: indexPath, ArchiveRoot: archiveRoot}
	err = inpx.New().Scan(ctx, index, func(entry source.Entry) error {
		result.Scanned++
		if checkpoint != nil && result.Scanned%128 == 1 {
			if err := checkpoint(result.Scanned); err != nil {
				return err
			}
		}
		if !strings.EqualFold(filepath.Ext(entry.Location.Archive), ".zip") {
			return nil
		}
		rel, err := filepath.Rel(root, entry.Location.Archive)
		if err != nil || !filepath.IsLocal(rel) {
			return nil
		}
		entry.Key = files.ZIPMemberKey(filepath.ToSlash(rel), entry.Location.Member)
		batch = append(batch, entry)
		if len(batch) == cap(batch) {
			return flush()
		}
		return nil
	})
	if err == nil {
		err = flush()
	}
	return result, err
}

func mergeINPXMetadata(current book.Metadata, entry source.Entry) book.Metadata {
	indexed := entry.Metadata
	filename := strings.TrimSuffix(path.Base(entry.Location.Member), path.Ext(entry.Location.Member))
	if indexed.Title == filename {
		indexed.Title = ""
	}
	if undeterminedLanguage(indexed.Language) {
		indexed.Language = current.Language
	}
	if indexed.Series == current.Series && indexed.SeriesIndex == 0 && indexed.SeriesNumber == "" {
		indexed.SeriesIndex = current.SeriesIndex
		indexed.SeriesNumber = current.SeriesNumber
	}
	return mergeMetadata(indexed, current, false)
}
