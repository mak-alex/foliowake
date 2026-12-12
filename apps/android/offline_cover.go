package main

import (
	"bytes"
	"context"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"libreshelf/book"
)

type coverInspector interface {
	InspectWithCover(context.Context, string, int64) (book.Metadata, book.Resource, error)
}

func checkedOfflineCover(cover book.Resource) book.Resource {
	// Ограничение числа пикселей защищает объём памяти при проверке целого изображения.
	const maxCoverPixels = 12_000_000
	if len(cover.Data) != 0 {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(cover.Data))
		if err == nil && cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= maxCoverPixels/cfg.Height {
			if _, kind, err := image.Decode(bytes.NewReader(cover.Data)); err == nil && cover.MIME == "image/"+kind {
				return cover
			}
		}
	}
	return book.Resource{}
}

func (l *localLibrary) storeOfflineCover(item *localBook, cover book.Resource) {
	if cover.ID == "" {
		item.CoverChecked = true
		return
	}
	if _, err := atomicOfflineFile(l.deviceDir, localBookName(item.Record.ID, "cover"), bytes.NewReader(cover.Data), offlineCoverBytes); err == nil {
		item.CoverChecked = true
		item.CoverMIME = cover.MIME
		item.Record.CoverSource = "embedded"
		item.Record.Metadata.CoverID = cover.ID
	}
}

func (s *readerSession) recoverOfflineCover(ctx context.Context, item localBook, inspector coverInspector) localBook {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	l := s.local
	select {
	case l.downloadSlot <- struct{}{}:
		defer func() { <-l.downloadSlot }()
	case <-ctx.Done():
		return item
	}
	id := item.Record.ID
	current, ok := l.get(id)
	if !ok || current.CoverChecked || current.CoverMIME != "" {
		return current
	}
	path := l.localPath(current)
	if path == "" {
		return current
	}
	_, cover, err := inspector.InspectWithCover(ctx, path, offlineCoverBytes)
	if err != nil {
		return current
	}
	cover = checkedOfflineCover(cover)
	if ctx.Err() != nil {
		return current
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	latest, ok := l.books[id]
	if !ok {
		return current
	}
	l.storeOfflineCover(&latest, cover)
	if latest.CoverChecked {
		_ = l.setLocked(id, latest)
	}
	return latest
}

func (s *readerSession) serveLocalCover(w http.ResponseWriter, r *http.Request, item localBook) {
	if item.Record.DeviceBook && !item.CoverChecked && item.CoverMIME == "" {
		handler, _ := s.local.formats.ForFormat(item.Record.Format)
		if inspector, ok := handler.(coverInspector); ok {
			item = s.recoverOfflineCover(r.Context(), item, inspector)
		}
	}
	switch item.CoverMIME {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		filename := filepath.Join(s.local.bookDir(item.Record), localBookName(item.Record.ID, "cover"))
		if f, err := os.Open(filename); err == nil {
			defer f.Close()
			if info, err := f.Stat(); err == nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= offlineCoverBytes {
				w.Header().Set("Content-Type", item.CoverMIME)
				w.Header().Set("X-LibreShelf-Cover-State", "ready")
				http.ServeContent(w, r, "cover", info.ModTime(), f)
				return
			}
		}
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("X-LibreShelf-Cover-State", "fallback")
	cover := book.PlaceholderCover(item.Record.ID, item.Record.Format, item.Record.Metadata)
	http.ServeContent(w, r, "cover.svg", time.Time{}, bytes.NewReader(cover))
}
