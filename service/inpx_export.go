package service

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"libreshelf/catalog"
	"libreshelf/source"
	"libreshelf/source/inpx"
)

// INPXExportResult сообщает, какой индекс был опубликован и сколько книг в нём сохранено.
type INPXExportResult struct {
	Format  string `json:"format"`
	Records int    `json:"records"`
	Output  string `json:"output"`
}

// ExportINPX публикует обновляемый индекс обычных книг или комиксов из видимых профилю записей.
func ExportINPX(ctx context.Context, library *catalog.Store, archiveRoot, kind, output, sourceID string) (INPXExportResult, error) {
	return exportINPX(ctx, library.EnumerateINPX, archiveRoot, kind, output, sourceID, nil)
}

type inpxExportControl struct {
	stamp      string
	checkpoint func() error
	publish    func(func() error) error
}

func exportINPX(ctx context.Context, enumerate func(context.Context, string, bool, func(source.Entry) error) error, archiveRoot, kind, output, sourceID string, control *inpxExportControl) (INPXExportResult, error) {
	var result INPXExportResult
	name := "Foliowake Books"
	switch kind {
	case "books":
	case "comics":
		name = "Foliowake Comics"
	default:
		return result, errors.New("укажите формат экспорта books или comics")
	}
	if strings.TrimSpace(archiveRoot) == "" || !strings.EqualFold(filepath.Ext(output), ".inpx") {
		return result, errors.New("укажите папку книг и выходной файл .inpx")
	}
	root, err := filepath.Abs(archiveRoot)
	if err != nil {
		return result, err
	}
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return result, err
	}
	info, err := os.Stat(canonicalRoot)
	if err != nil {
		return result, err
	}
	if !info.IsDir() {
		return result, errors.New("корень файлов книг должен быть папкой")
	}
	output, err = filepath.Abs(output)
	if err != nil {
		return result, err
	}
	previous, err := os.Lstat(output)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return result, err
	}
	if previous != nil {
		if !previous.Mode().IsRegular() {
			return result, errors.New("выходной файл INPX должен быть обычным файлом")
		}
		old, err := zip.OpenReader(output)
		if err != nil {
			return result, fmt.Errorf("открытие существующего INPX: %w", err)
		}
		generated := old.Comment == inpx.GeneratedComment
		if err := old.Close(); err != nil {
			return result, err
		}
		if !generated {
			return result, errors.New("для экспорта выберите новый файл, этот INPX создан вне Foliowake")
		}
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	file, err := os.CreateTemp(filepath.Dir(output), ".foliowake-inpx-*")
	if err != nil {
		return result, err
	}
	defer os.Remove(file.Name())
	count := 0
	var aliasDirectory, relativeDirectory, aliasFile string
	var aliasFileIsLink bool
	entries := func(yield func(source.Entry) error) error {
		return enumerate(ctx, sourceID, kind == "comics", func(entry source.Entry) error {
			if control != nil && count%128 == 0 {
				if err := control.checkpoint(); err != nil {
					return err
				}
			}
			filename := entry.Location.Archive
			if filename == "" {
				filename = entry.Location.Path
			}
			if !filepath.IsAbs(filename) {
				return nil
			}
			rel, err := filepath.Rel(root, filename)
			if err != nil || !filepath.IsLocal(rel) || rel == "." {
				dir := filepath.Dir(filename)
				if dir != aliasDirectory {
					aliasDirectory = dir
					relativeDirectory = inpxExportAliasDirectory(canonicalRoot, info, dir)
				}
				if relativeDirectory == "" {
					return nil
				}
				if filename != aliasFile {
					aliasFile = filename
					stat, err := os.Lstat(filename)
					aliasFileIsLink = err == nil && stat.Mode()&os.ModeSymlink != 0
				}
				if aliasFileIsLink {
					return nil
				}
				rel = filepath.Join(relativeDirectory, filepath.Base(filename))
			}
			if entry.Location.Archive != "" {
				entry.Location.Archive = rel
			} else {
				entry.Location.Path = rel
			}
			if err := yield(entry); err != nil {
				return err
			}
			count++
			return nil
		})
	}
	if control == nil {
		err = inpx.Write(ctx, file, root, name, entries)
	} else {
		err = inpx.WriteManaged(ctx, file, root, name, control.stamp, entries)
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if control != nil {
		if err := control.checkpoint(); err != nil {
			return result, err
		}
	}
	after, err := os.Stat(root)
	if err != nil {
		return result, err
	}
	if !os.SameFile(info, after) {
		return result, errors.New("папка книг изменилась во время экспорта INPX")
	}
	commit := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if previous == nil {
			return os.Link(file.Name(), output)
		}
		current, err := os.Lstat(output)
		if err != nil {
			return err
		}
		if !os.SameFile(previous, current) || previous.Size() != current.Size() || previous.ModTime() != current.ModTime() {
			return errors.New("выходной INPX изменился во время экспорта")
		}
		return os.Rename(file.Name(), output)
	}
	if control != nil {
		err = control.publish(commit)
	} else {
		err = commit()
	}
	if err != nil {
		return result, err
	}
	return INPXExportResult{Format: kind, Records: count, Output: output}, nil
}

// Относительный суффикс должен совпасть, чтобы разрешать псевдоним корня, а не ссылки внутри коллекции.
func inpxExportAliasDirectory(root string, rootInfo os.FileInfo, directory string) string {
	existing := directory
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) || existing == filepath.Dir(existing) {
			return ""
		}
		existing = filepath.Dir(existing)
	}
	actual, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(root, actual)
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	ancestor := existing
	for suffix := rel; suffix != "."; suffix = filepath.Dir(suffix) {
		if filepath.Base(ancestor) != filepath.Base(suffix) {
			return ""
		}
		ancestor = filepath.Dir(ancestor)
	}
	if ancestor != root {
		info, err := os.Stat(ancestor)
		if err != nil || !os.SameFile(rootInfo, info) {
			return ""
		}
	}
	remaining, err := filepath.Rel(existing, directory)
	if err != nil {
		return ""
	}
	return filepath.Join(rel, remaining)
}
