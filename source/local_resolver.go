package source

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
)

type localFileRootKey struct{}

// WithLocalFileRoot ограничивает чтение ресурса относительным путём внутри открытой папки.
func WithLocalFileRoot(ctx context.Context, root *os.Root) context.Context {
	return context.WithValue(ctx, localFileRootKey{}, root)
}

func (r *DefaultResolver) openInLocalRoot(ctx context.Context, root *os.Root, loc Locator) (io.ReadCloser, error) {
	if loc.URL != "" {
		return nil, os.ErrPermission
	}
	path := loc.Path
	if loc.Archive != "" {
		path = loc.Archive
	}
	before, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, os.ErrPermission
	}
	file, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = file.Close()
		}
	}()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(before, info) {
		return nil, os.ErrPermission
	}
	if loc.Archive == "" {
		if info.Size() > r.opts.MaxBytes {
			return nil, ErrLimitExceeded
		}
		keep = true
		return LimitReadCloser(ctx, file, r.opts.MaxBytes), nil
	}
	member, err := SafeMember(loc.Member)
	if err != nil {
		return nil, err
	}
	archive, err := zip.NewReader(file, info.Size())
	if err != nil {
		return nil, err
	}
	entries, err := r.archiveEntries(ctx, archive.File)
	if err != nil {
		return nil, err
	}
	entry := entries[member]
	if entry == nil || !entry.Mode().IsRegular() {
		return nil, os.ErrNotExist
	}
	if entry.UncompressedSize64 > uint64(r.opts.MaxBytes) {
		return nil, ErrLimitExceeded
	}
	body, err := entry.Open()
	if err != nil {
		return nil, err
	}
	keep = true
	return LimitReadCloser(ctx, &releaseReader{ReadCloser: body, release: func() { _ = file.Close() }}, r.opts.MaxBytes), nil
}

func (r *DefaultResolver) archiveEntries(ctx context.Context, files []*zip.File) (map[string]*zip.File, error) {
	if len(files) > r.opts.MaxArchiveEntries {
		return nil, ErrLimitExceeded
	}
	entries := make(map[string]*zip.File, len(files))
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name, err := SafeMember(file.Name)
		if err != nil {
			return nil, err
		}
		if file.FileInfo().IsDir() {
			continue
		}
		if _, exists := entries[name]; exists {
			return nil, fmt.Errorf("неоднозначное имя записи ZIP %q", name)
		}
		entries[name] = file
	}
	return entries, nil
}
