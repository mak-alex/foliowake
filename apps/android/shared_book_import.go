package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"libreshelf-android/internal/bookimportandroid"
	"libreshelf/source"
)

const (
	maxSharedEntries = 100_000
	maxSharedDepth   = 32
)

func eachSharedBook(ctx context.Context, directory, staging string, visit func(bookimportandroid.File) bool) (skipped int, limited bool, err error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return 0, false, fmt.Errorf("не удалось открыть выбранный раздел памяти: %w", err)
	}
	defer root.Close()
	staging, err = os.MkdirTemp(staging, ".pending-device-import-*")
	if err != nil {
		return 0, false, err
	}
	defer os.RemoveAll(staging)
	var seen int
	var walk func(string, int) error
	walk = func(dir string, depth int) error {
		folder, err := root.Open(dir)
		if err != nil {
			return err
		}
		defer folder.Close()
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			batch, readErr := folder.ReadDir(128)
			for _, entry := range batch {
				if err := ctx.Err(); err != nil {
					return err
				}
				if seen == maxSharedEntries {
					limited = true
					return io.EOF
				}
				seen++
				name := entry.Name()
				if strings.HasPrefix(name, ".") || entry.Type()&fs.ModeSymlink != 0 {
					continue
				}
				path := filepath.Join(dir, name)
				if entry.IsDir() {
					if depth == 0 && strings.EqualFold(name, "Android") {
						continue
					}
					if depth >= maxSharedDepth {
						limited = true
						continue
					}
					if err := walk(path, depth+1); err != nil {
						if errors.Is(err, io.EOF) || ctx.Err() != nil {
							return err
						}
						skipped++
					}
					continue
				}
				switch strings.ToLower(filepath.Ext(name)) {
				case ".fb2", ".epub", ".mobi", ".azw", ".prc", ".azw3", ".kf8", ".cbr", ".cbz", ".djvu", ".djv", ".zip":
				default:
					continue
				}
				if !entry.Type().IsRegular() {
					continue
				}
				keepGoing, err := importSharedFile(ctx, root, path, staging, visit)
				if err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					skipped++
					if errors.Is(err, source.ErrLimitExceeded) {
						limited = true
					}
				} else if !keepGoing {
					return io.EOF
				}
			}
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			if readErr != nil {
				return readErr
			}
		}
	}
	err = walk(".", 0)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return skipped, limited, err
}

func importSharedFile(ctx context.Context, root *os.Root, path, staging string, visit func(bookimportandroid.File) bool) (bool, error) {
	input, err := root.Open(path)
	if err != nil {
		return false, err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return false, errors.New("файл пуст или недоступен")
	}
	limit := int64(offlineBookBytes)
	if strings.EqualFold(filepath.Ext(path), ".zip") {
		limit = maxLocalZIPBytes
	}
	if info.Size() > limit {
		return false, source.ErrLimitExceeded
	}
	name := filepath.Base(path)
	file, err := os.CreateTemp(staging, ".pending-shared-*"+strings.ToLower(filepath.Ext(name)))
	if err != nil {
		return false, err
	}
	defer os.Remove(file.Name())
	n, err := io.Copy(file, source.LimitReadCloser(ctx, input, info.Size()))
	if err = errors.Join(err, file.Close()); err != nil {
		return false, err
	}
	current, err := input.Stat()
	if err != nil {
		return false, err
	}
	if n != info.Size() || current.Size() != n || !current.ModTime().Equal(info.ModTime()) {
		return false, errors.New("файл изменился во время импорта")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return visit(bookimportandroid.File{Path: file.Name(), Name: name}), nil
}
