package service

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/source"
	"libreshelf/source/files"
	"libreshelf/source/inpx"
)

// INPXOverlayResult учитывает прочитанные, сопоставленные и изменившиеся записи.
type INPXOverlayResult struct {
	Scanned    int  `json:"scanned"`
	Matched    int  `json:"matched"`
	Changed    int  `json:"changed"`
	Conflicts  int  `json:"conflicts"`
	Skipped    int  `json:"skipped"`
	Duplicates int  `json:"duplicates"`
	DryRun     bool `json:"dry_run"`
}

// OverlayINPX применяет сведения INPX к существующим записям файлового источника.
func (a *App) OverlayINPX(ctx context.Context, sourceID, indexPath, archiveRoot string, dryRun bool) (INPXOverlayResult, error) {
	return a.overlayINPX(ctx, sourceID, indexPath, archiveRoot, dryRun, nil)
}

func (a *App) overlayINPX(ctx context.Context, sourceID, indexPath, archiveRoot string, dryRun bool, checkpoint func(processed, total int) error) (INPXOverlayResult, error) {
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
	processed, total := 0, 0
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		matched, changed, conflicts, err := a.Catalog.ApplyINPXBatch(ctx, sourceID, batch, dryRun, mergeINPXMetadata)
		if err != nil {
			return err
		}
		result.Matched += matched
		result.Changed += changed
		result.Conflicts += conflicts
		result.Skipped += len(batch) - matched - conflicts
		processed += len(batch)
		if !dryRun && changed != 0 {
			a.invalidateFacets()
		}
		batch = batch[:0]
		if checkpoint != nil {
			return checkpoint(processed, total)
		}
		return nil
	}
	index := source.Definition{Kind: "inpx", Path: indexPath, ArchiveRoot: archiveRoot}
	scan := func(collect func(source.Entry) error) error {
		return inpx.New().Scan(ctx, index, func(entry source.Entry) error {
			result.Scanned++
			if checkpoint != nil && result.Scanned%128 == 1 {
				if err := checkpoint(result.Scanned, 0); err != nil {
					return err
				}
			}
			rel, err := filepath.Rel(root, entry.Location.Archive)
			if !strings.EqualFold(filepath.Ext(entry.Location.Archive), ".zip") || err != nil || !filepath.IsLocal(rel) {
				result.Skipped++
				return nil
			}
			entry.Key = files.ZIPMemberKey(filepath.ToSlash(rel), entry.Location.Member)
			return collect(entry)
		})
	}
	conflicts, duplicates, err := catalog.StageINPX(ctx, scan, func(count int) error {
		total = count
		if checkpoint != nil {
			return checkpoint(0, total)
		}
		return nil
	}, func(entry source.Entry) error {
		batch = append(batch, entry)
		if len(batch) == cap(batch) {
			return flush()
		}
		return nil
	})
	result.Conflicts += conflicts
	result.Duplicates = duplicates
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
