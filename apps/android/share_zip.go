package main

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"libreshelf/source"
)

const (
	shareZIPDirectory = "libreshelf-book-share-zip"
	shareZIPLifetime  = 24 * time.Hour
	maxShareZIPs      = 4
)

var shareZIPSlot = make(chan struct{}, 1)

func zipShareFormat(format string) bool {
	switch format {
	case "fb2", "epub", "mobi", "azw3", "cbr", "cbz":
		return true
	default:
		return false
	}
}

func packageShareZIP(ctx context.Context, cache, filename, name string) (string, error) {
	select {
	case shareZIPSlot <- struct{}{}:
		defer func() { <-shareZIPSlot }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(filepath.Dir(filename))
	if err != nil {
		return "", err
	}
	defer root.Close()
	input, err := root.Open(filepath.Base(filename))
	if err != nil {
		return "", err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > offlineBookBytes {
		return "", source.ErrLimitExceeded
	}

	dir := filepath.Join(cache, shareZIPDirectory)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	if err := pruneShareZIPs(dir); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, "book-*.zip")
	if err != nil {
		return "", err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.Remove(file.Name())
		}
	}()
	// Исходный файл передаётся без перекодирования; упаковка не загружает его целиком в память.
	archive := zip.NewWriter(file)
	entry, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
	if err == nil {
		var written int64
		written, err = io.Copy(entry, source.LimitReadCloser(ctx, input, info.Size()))
		if err == nil && written != info.Size() {
			err = io.ErrUnexpectedEOF
		}
	}
	if err := errors.Join(err, archive.Close(), file.Close(), ctx.Err()); err != nil {
		return "", err
	}
	packed, err := os.Stat(file.Name())
	if err != nil {
		return "", err
	}
	if packed.Size() > maxLocalZIPBytes {
		return "", source.ErrLimitExceeded
	}
	complete = true
	return file.Name(), nil
}

func pruneShareZIPs(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var archives []os.FileInfo
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(), "book-") || filepath.Ext(entry.Name()) != ".zip" {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		archives = append(archives, info)
	}
	slices.SortFunc(archives, func(a, b os.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
	cutoff := time.Now().Add(-shareZIPLifetime)
	for index, archive := range archives {
		if index >= maxShareZIPs-1 || archive.ModTime().Before(cutoff) {
			if err := os.Remove(filepath.Join(dir, archive.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
