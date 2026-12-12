package service

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/jobs"
	"libreshelf/source"
	"libreshelf/source/files"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	sourcePreviewBooks    = 100
	sourcePreviewArchives = 8
	sourcePreviewPaths    = 2048
	sourcePreviewComics   = 12
)

// SourcePreview содержит ограниченную выборку библиографических и файловых наблюдений.
type SourcePreview struct {
	Definition      source.Definition `json:"definition"`
	Type            string            `json:"type"`
	INPXCandidates  []string          `json:"inpx_candidates"`
	Sampled         int               `json:"sampled"`
	Limited         bool              `json:"limited"`
	ArchivesPresent int               `json:"archives_present"`
	ArchivesMissing int               `json:"archives_missing"`
	Checked         int               `json:"checked"`
	Matched         int               `json:"matched"`
	Conflicts       int               `json:"conflicts"`
	CanSave         bool              `json:"can_save"`
	Warnings        []string          `json:"warnings"`

	ComicAmbiguityCount int                    `json:"comic_ambiguity_count,omitempty"`
	ComicAmbiguities    []SourceComicAmbiguity `json:"comic_ambiguities,omitempty"`
}

type SourceComicAmbiguity struct {
	book.ComicFilenameAmbiguity
	File    string `json:"file"`
	Archive string `json:"archive,omitempty"`
	BookID  string `json:"book_id,omitempty"`
}

// PreviewSource проверяет локальные признаки источника без изменения каталога и без сетевых запросов.
func (a *App) PreviewSource(ctx context.Context, requested source.Definition) (SourcePreview, error) {
	def := requested
	if requested.ID != "" {
		current, err := a.FindSource(requested.ID)
		if err != nil {
			return SourcePreview{}, err
		}
		def, err = proposedSourceLocation(current, requested.Path, requested.ArchiveRoot)
		if err != nil {
			return SourcePreview{}, err
		}
		if requested.ComicSeriesAliases != nil {
			def.ComicSeriesAliases = requested.ComicSeriesAliases
		}
	}
	return a.previewSource(ctx, def)
}

func proposedSourceLocation(current source.Definition, path, archiveRoot string) (source.Definition, error) {
	if current.Kind != "files" && current.Kind != "inpx" {
		return current, errors.New("перепривязка доступна только для локальных источников")
	}
	if path == "" && (archiveRoot == "" || current.Kind == "files") {
		return current, errors.New("укажите новый путь источника или архивов")
	}
	if path != "" && path != current.Path {
		if current.Kind == "inpx" && archiveRoot == "" && filepath.Clean(current.ArchiveRoot) == filepath.Dir(current.Path) {
			current.ArchiveRoot = ""
		}
		current.Path = path
	}
	if archiveRoot != "" && current.Kind == "inpx" {
		current.ArchiveRoot = archiveRoot
	}
	return current, nil
}

func (a *App) previewSource(ctx context.Context, def source.Definition) (SourcePreview, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out := SourcePreview{Definition: def, INPXCandidates: []string{}, Warnings: []string{}, CanSave: true}
	auto := def.Kind == "" || def.Kind == "auto"
	if def.Kind == "opds" || (auto && def.URL != "" && def.Path == "") {
		if _, err := source.ValidateHTTPURL(def.URL); err != nil {
			return out, err
		}
		out.Type, out.Definition.Kind = "opds", "opds"
		out.Warnings = append(out.Warnings, "Адрес проверен. Сетевое подключение проверяется при открытии каталога.")
		return out, nil
	}
	if strings.TrimSpace(def.Path) == "" {
		return out, errors.New("укажите путь локального источника")
	}
	var err error
	def.Path, err = filepath.Abs(def.Path)
	if err != nil {
		return out, err
	}
	info, err := os.Stat(def.Path)
	if err != nil {
		return out, fmt.Errorf("путь источника недоступен: %w", err)
	}
	root := filepath.Dir(def.Path)
	if info.IsDir() {
		out.Type = "directory"
		root = def.Path
		if def.ID == "" {
			out.INPXCandidates, out.Limited, err = findPreviewINPX(ctx, def.Path)
			if err != nil {
				return out, err
			}
		}
	} else if info.Mode().IsRegular() {
		out.Type = "file"
		if strings.EqualFold(filepath.Ext(def.Path), ".zip") {
			out.Type = "zip"
		}
	} else {
		return out, errors.New("источник должен быть обычным файлом или папкой")
	}
	if auto {
		def.Kind = "files"
		if info.IsDir() && (len(out.INPXCandidates) > 1 || out.Limited) {
			out.Definition = def
			out.CanSave = false
			out.Warnings = append(out.Warnings, "Укажите один INPX или явно выберите подключение папки.")
			return out, nil
		}
		if len(out.INPXCandidates) == 1 {
			def.Kind, def.Path = "inpx", out.INPXCandidates[0]
		} else if !info.IsDir() && strings.EqualFold(filepath.Ext(def.Path), ".inpx") {
			def.Kind = "inpx"
		}
	}
	var provider source.Provider
	archiveLimit := a.Config().Storage.MaxArchiveEntries
	switch def.Kind {
	case "inpx":
		if len(def.ComicSeriesAliases) > 0 {
			return out, errors.New("варианты названий комиксов доступны для файловых источников")
		}
		out.Type = "inpx"
		if def.ArchiveRoot == "" {
			def.ArchiveRoot = root
		}
		def.ArchiveRoot, err = filepath.Abs(def.ArchiveRoot)
		if err != nil {
			return out, err
		}
		root = def.ArchiveRoot
		provider, err = a.Sources.Get("inpx")
		if err != nil {
			return out, err
		}
	case "files":
		if err := book.ValidateComicSeriesAliases(def.ComicSeriesAliases); err != nil {
			return out, err
		}
		if !info.IsDir() && strings.EqualFold(filepath.Ext(def.Path), ".inpx") {
			return out, errors.New("для файла INPX выберите соответствующий тип источника")
		}
		provider = files.New(files.Options{MaxEntries: sourcePreviewBooks, MaxVisited: sourcePreviewPaths, MaxDepth: 16, MaxArchiveEntries: archiveLimit})
	default:
		return out, fmt.Errorf("неизвестный тип источника %q", def.Kind)
	}
	out.Definition = def
	archiveRoot, archiveErr := filepath.EvalSymlinks(root)
	if def.Kind == "inpx" {
		if archiveErr != nil {
			out.Warnings = append(out.Warnings, "Папка архивов недоступна. Доступность книг не подтверждена.")
		} else if info, err := os.Stat(archiveRoot); err == nil && !info.IsDir() {
			return out, errors.New("корень архивов должен быть папкой")
		}
	}
	observations := make([]source.Entry, 0, sourcePreviewBooks)
	err = provider.Scan(ctx, def, func(entry source.Entry) error {
		if len(observations) == sourcePreviewBooks {
			return source.ErrLimitExceeded
		}
		observations = append(observations, source.Entry{
			Key: entry.Key, Format: entry.Format, Size: entry.Size, LibraryID: entry.LibraryID,
			Location: entry.Location, ComicAmbiguity: entry.ComicAmbiguity,
		})
		if def.ID == "" {
			out.addComicAmbiguity(root, entry, nil)
		}
		return nil
	})
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	out.Sampled = len(observations)
	if errors.Is(err, source.ErrLimitExceeded) && (def.Kind == "files" || out.Sampled == sourcePreviewBooks) {
		out.Limited = true
	} else if err != nil {
		return out, err
	}
	if out.Sampled == 0 {
		out.Warnings = append(out.Warnings, "В проверенной части источника книги не найдены.")
	}
	verifyMembers := def.Kind == "inpx" && def.ID != ""
	wanted := make(map[string]map[string]bool)
	for _, entry := range observations {
		archive := entry.Location.Archive
		if archive == "" {
			continue
		}
		if _, exists := wanted[archive]; !exists {
			if len(wanted) == sourcePreviewArchives {
				out.Limited = true
				continue
			}
			wanted[archive] = map[string]bool{}
		}
		wanted[archive][entry.Location.Member] = true
	}
	archives := make(map[string]previewArchive, len(wanted))
	for path, members := range wanted {
		if !verifyMembers {
			members = nil
		}
		observed := inspectPreviewArchive(ctx, path, archiveRoot, members, archiveLimit)
		archives[path] = observed
		if observed.present {
			out.ArchivesPresent++
		} else {
			out.ArchivesMissing++
		}
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if out.ArchivesMissing > 0 {
		out.Warnings = append(out.Warnings, "Часть архивов отсутствует или находится за пределами выбранной папки.")
	}
	if def.ID != "" {
		for _, entry := range observations {
			if archive := entry.Location.Archive; archive != "" {
				observed, checked := archives[archive]
				if !checked {
					continue
				}
				if !observed.present || (verifyMembers && !observed.members[entry.Location.Member]) {
					out.Checked++
					continue
				}
			}
			out.Checked++
			previous, err := a.Catalog.Get(ctx, catalog.ID(def.ID, entry.Key))
			if catalog.IsNotFound(err) {
				out.addComicAmbiguity(root, entry, nil)
				continue
			}
			if err != nil {
				return out, err
			}
			if previous.Format != entry.Format || previous.Size != entry.Size || previous.LibraryID != entry.LibraryID {
				out.Conflicts++
				out.addComicAmbiguity(root, entry, nil)
			} else {
				out.Matched++
				out.addComicAmbiguity(root, entry, &previous)
			}
		}
		previous, err := a.Catalog.Search(ctx, catalog.Query{SourceID: def.ID, IncludeDeleted: true, Limit: 1})
		if err != nil {
			return out, err
		}
		out.CanSave = previous.Total == 0 || (out.Matched > 0 && out.Matched*2 >= out.Checked && out.Conflicts == 0)
		if !out.CanSave {
			out.Warnings = append(out.Warnings, "Совпадение с прежней коллекцией не подтверждено. Проверьте папку и состав архивов.")
		} else if previous.Total > 0 {
			out.Warnings = append(out.Warnings, "Сопоставлены записи в выборке. Содержимое книг не перечитывалось.")
		}
	}
	return out, nil
}

func (out *SourcePreview) addComicAmbiguity(root string, entry source.Entry, previous *catalog.Record) {
	ambiguity := entry.ComicAmbiguity
	if ambiguity == nil {
		return
	}
	row := SourceComicAmbiguity{ComicFilenameAmbiguity: *ambiguity}
	if previous != nil {
		if previous.MetadataState == "manual" {
			return
		}
		if previous.Location == entry.Location {
			row.BookID = previous.ID
		}
	}
	out.ComicAmbiguityCount++
	if len(out.ComicAmbiguities) == sourcePreviewComics {
		return
	}
	if entry.Location.Archive != "" {
		relative, _ := filepath.Rel(root, entry.Location.Archive)
		row.Archive, row.File = filepath.ToSlash(relative), entry.Location.Member
	} else {
		relative, _ := filepath.Rel(root, entry.Location.Path)
		row.File = filepath.ToSlash(relative)
	}
	out.ComicAmbiguities = append(out.ComicAmbiguities, row)
}

func findPreviewINPX(ctx context.Context, folder string) ([]string, bool, error) {
	dir, err := os.Open(folder)
	if err != nil {
		return nil, false, err
	}
	defer dir.Close()
	names := []string{}
	for scanned := 0; scanned < sourcePreviewPaths; {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		entries, readErr := dir.ReadDir(64)
		scanned += len(entries)
		for _, entry := range entries {
			if entry.Type().IsRegular() && !source.IsAppleDouble(entry.Name()) && strings.EqualFold(filepath.Ext(entry.Name()), ".inpx") {
				names = append(names, filepath.Join(folder, entry.Name()))
				if len(names) == 16 {
					sort.Strings(names)
					return names, true, nil
				}
			}
		}
		if readErr == io.EOF {
			sort.Strings(names)
			return names, false, nil
		}
		if readErr != nil {
			return nil, false, readErr
		}
	}
	sort.Strings(names)
	return names, true, nil
}

type previewArchive struct {
	present bool
	members map[string]bool
}

func inspectPreviewArchive(ctx context.Context, path, root string, wanted map[string]bool, limit int) previewArchive {
	if root == "" {
		return previewArchive{}
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return previewArchive{}
	}
	relative, err := filepath.Rel(root, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return previewArchive{}
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return previewArchive{}
	}
	out := previewArchive{present: true}
	if len(wanted) == 0 {
		return out
	}
	archive, err := zip.OpenReader(resolved)
	if err != nil {
		return out
	}
	defer archive.Close()
	if len(archive.File) > limit {
		return out
	}
	out.members = make(map[string]bool, len(wanted))
	for _, entry := range archive.File {
		if ctx.Err() != nil {
			return previewArchive{}
		}
		if wanted[entry.Name] && entry.Mode().IsRegular() {
			out.members[entry.Name] = true
			if len(out.members) == len(wanted) {
				break
			}
		}
	}
	return out
}

// SourceRebindResult различает сохранённое расположение и постановку обхода в очередь.
type SourceRebindResult struct {
	Source    source.Definition `json:"source"`
	Job       *jobs.Snapshot    `json:"job"`
	ScanError string            `json:"scan_error,omitempty"`
	RetryURL  string            `json:"retry_url,omitempty"`
}

// RebindSource изменяет только расположение локальной коллекции после повторной сверки.
func (a *App) RebindSource(ctx context.Context, id, path, archiveRoot string) (SourceRebindResult, error) {
	before, err := a.FindSource(id)
	if err != nil {
		return SourceRebindResult{}, err
	}
	proposed, err := proposedSourceLocation(before, path, archiveRoot)
	if err != nil {
		return SourceRebindResult{}, err
	}
	preview, err := a.previewSource(ctx, proposed)
	if err != nil {
		return SourceRebindResult{}, err
	}
	if !preview.CanSave {
		return SourceRebindResult{}, errors.New("совпадение с прежней коллекцией не подтверждено")
	}
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	if _, active := a.activeSourceScan(id); active {
		return SourceRebindResult{}, errors.New("дождитесь завершения сканирования перед изменением пути")
	}
	var result SourceRebindResult
	err = a.Settings.Update(func(c *config.Config) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		for i, current := range c.Sources {
			if current.ID != id {
				continue
			}
			if current.Kind != before.Kind || current.Path != before.Path || current.ArchiveRoot != before.ArchiveRoot ||
				current.Recursive != before.Recursive || !slices.Equal(current.Extensions, before.Extensions) {
				return errors.New("расположение источника уже изменено. Повторите проверку")
			}
			current.Path, current.ArchiveRoot = preview.Definition.Path, preview.Definition.ArchiveRoot
			c.Sources[i], result.Source = current, current
			return nil
		}
		return errors.New("источник не найден")
	})
	if err != nil {
		return result, err
	}
	job, err := a.enqueueSourceScan(result.Source)
	if err != nil {
		result.ScanError = err.Error()
		result.RetryURL = "/api/v1/sources/" + id + "/scan"
	} else {
		result.Job = &job
	}
	return result, nil
}
