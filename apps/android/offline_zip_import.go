package main

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"libreshelf-android/internal/bookimportandroid"
	"libreshelf/source"
)

const (
	maxLocalZIPBytes     = offlineBookBytes + 1024
	maxLocalZIPEntries   = 10_000
	maxLocalZIPDirectory = 2 << 20
	maxLocalZIPExpanded  = 512 << 20
)

func eachLocalZIPBook(ctx context.Context, archivePath string, visit func(bookimportandroid.File) bool) (skipped int, limited bool, err error) {
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	input, err := os.Open(archivePath)
	if err != nil {
		return 0, false, err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return 0, false, err
	}
	if !info.Mode().IsRegular() {
		return 0, false, zip.ErrFormat
	}
	if info.Size() > maxLocalZIPBytes {
		return 0, true, nil
	}
	directory := localZIPReader{ReaderAt: input, ctx: ctx, remaining: maxLocalZIPDirectory, bounded: true}
	archive, err := zip.NewReader(&directory, info.Size())
	if errors.Is(err, source.ErrLimitExceeded) {
		return 0, true, nil
	}
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return 0, false, err
	}
	// После чтения каталога объём распаковки ограничивается отдельно.
	directory.bounded = false
	n := min(len(archive.File), maxLocalZIPEntries)
	limited = n < len(archive.File)
	remaining := uint64(maxLocalZIPExpanded)
	stage := ""
	defer func() {
		if stage != "" {
			_ = os.Remove(stage)
		}
	}()
	for _, member := range archive.File[:n] {
		if err := ctx.Err(); err != nil {
			return skipped, limited, err
		}
		if member.FileInfo().IsDir() {
			continue
		}
		name, err := source.SafeMember(member.Name)
		name = path.Base(name)
		extension := strings.ToLower(path.Ext(name))
		if err != nil || !member.Mode().IsRegular() || len(name) > 240 || member.UncompressedSize64 == 0 ||
			(extension != ".fb2" && extension != ".epub" && extension != ".mobi" && extension != ".azw" && extension != ".prc" && extension != ".azw3" && extension != ".kf8" && extension != ".cbr" && extension != ".cbz") {
			skipped++
			continue
		}
		size := member.UncompressedSize64
		if size > offlineBookBytes {
			skipped++
			limited = true
			continue
		}
		if size > remaining {
			return skipped, true, nil
		}
		remaining -= size
		if stage == "" {
			stage, err = os.MkdirTemp(filepath.Dir(archivePath), ".pending-zip-*")
			if err != nil {
				return skipped, limited, err
			}
		}
		proceed, err := stageLocalZIPBook(ctx, stage, name, member, visit)
		if err != nil {
			if ctx.Err() != nil {
				return skipped, limited, ctx.Err()
			}
			var fileError *os.PathError
			if errors.As(err, &fileError) {
				return skipped, limited, err
			}
			skipped++
			continue
		}
		if !proceed {
			return skipped, true, nil
		}
	}
	return skipped, limited, nil
}

type localZIPReader struct {
	io.ReaderAt
	ctx       context.Context
	remaining int
	bounded   bool
}

func (r *localZIPReader) ReadAt(buffer []byte, offset int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.bounded {
		if len(buffer) > r.remaining {
			return 0, source.ErrLimitExceeded
		}
		r.remaining -= len(buffer)
	}
	return r.ReaderAt.ReadAt(buffer, offset)
}

func stageLocalZIPBook(ctx context.Context, directory, name string, member *zip.File, visit func(bookimportandroid.File) bool) (bool, error) {
	input, err := member.Open()
	if err != nil {
		return false, err
	}
	defer input.Close()
	filename := filepath.Join(directory, name)
	output, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return false, err
	}
	defer os.Remove(filename)
	written, err := io.Copy(output, source.LimitReadCloser(ctx, input, int64(member.UncompressedSize64)))
	if err := errors.Join(err, output.Close()); err != nil {
		return false, err
	}
	if uint64(written) != member.UncompressedSize64 {
		return false, zip.ErrFormat
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	proceed := visit(bookimportandroid.File{Path: filename, Name: name})
	return proceed, ctx.Err()
}
