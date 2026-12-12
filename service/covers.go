package service

import (
	"errors"
	"libreshelf/catalog"
	"libreshelf/reader"
	"path/filepath"
	"strings"
)

// queueCover ставит видимую локальную книгу в ограниченную очередь, не задерживая выдачу обложки.
func (a *App) queueCover(record catalog.Record) {
	if !a.Config().Indexing.ExtractVisibleCovers || record.Location.URL != "" || record.Availability == "missing" || record.Availability == "offline" || record.Availability == "error" {
		return
	}
	if record.MetadataState != "basic" && record.CoverSource != "embedded" {
		return
	}
	a.coverMu.Lock()
	if a.coverPending[record.ID] {
		a.coverMu.Unlock()
		return
	}
	a.coverPending[record.ID] = true
	a.coverMu.Unlock()
	select {
	case a.coverQueue <- record.ID:
	default:
		a.coverMu.Lock()
		delete(a.coverPending, record.ID)
		a.coverMu.Unlock()
	}
}

func (a *App) coverWorker() {
	defer a.wg.Done()
	for {
		select {
		case <-a.ctx.Done():
			return
		case id := <-a.coverQueue:
			err := a.enrichOne(a.ctx, id)
			if err != nil && a.ctx.Err() == nil && !errors.Is(err, reader.ErrCacheBusy) {
				_ = a.Catalog.MarkMetadataFailed(a.ctx, id)
			}
			a.coverMu.Lock()
			delete(a.coverPending, id)
			a.coverMu.Unlock()
		}
	}
}

func (a *App) pinnedCover(path string) bool {
	if path == "" {
		return false
	}
	root := filepath.Join(a.DataDir, "overrides", "covers") + string(filepath.Separator)
	return strings.HasPrefix(filepath.Clean(path), root)
}
