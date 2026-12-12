package service

import (
	"context"
	"errors"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/reader"
	"path/filepath"
	"strings"
	"time"
)

type coverRequest struct {
	id      string
	allowed func(catalog.Record) bool
}

// QueueSharedBookDetails читает встроенные сведения после проверки опубликованного источника.
func (a *App) QueueSharedBookDetails(record catalog.Record, allowed func(catalog.Record) bool) {
	// В TXT нет встроенной обложки или библиографических полей.
	if allowed == nil || record.IndexDeleted || record.Format == "txt" {
		return
	}
	a.enqueueCover(record, allowed)
}

// queueCover ставит видимую локальную книгу в ограниченную очередь, не задерживая выдачу обложки.
func (a *App) queueCover(record catalog.Record) {
	a.enqueueCover(record, nil)
}

func (a *App) enqueueCover(record catalog.Record, allowed func(catalog.Record) bool) {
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
	case a.coverQueue <- coverRequest{record.ID, allowed}:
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
		case request := <-a.coverQueue:
			if request.allowed == nil {
				err := a.enrichOne(a.ctx, request.id)
				if err != nil && a.ctx.Err() == nil && !errors.Is(err, reader.ErrCacheBusy) {
					_ = a.Catalog.MarkMetadataFailed(a.ctx, request.id)
				}
			} else {
				a.enrichSharedBookDetails(request)
			}
			a.coverMu.Lock()
			delete(a.coverPending, request.id)
			a.coverMu.Unlock()
		}
	}
}

func (a *App) enrichSharedBookDetails(request coverRequest) {
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	record, err := a.Catalog.Get(ctx, request.id)
	if err != nil || record.Location.URL != "" || record.IndexDeleted || !request.allowed(record) {
		return
	}
	needLanguage := record.Metadata.Language == "" || record.Metadata.Language == "und"
	_ = a.Reader.InspectMetadata(ctx, record.Location, record.Format, record.TextEncoding, needLanguage, func(doc *book.Document) error {
		if !request.allowed(record) {
			return nil
		}
		return a.storeDocumentMetadata(ctx, record, doc)
	})
}

func (a *App) pinnedCover(path string) bool {
	if path == "" {
		return false
	}
	root := filepath.Join(a.DataDir, "overrides", "covers") + string(filepath.Separator)
	return strings.HasPrefix(filepath.Clean(path), root)
}
