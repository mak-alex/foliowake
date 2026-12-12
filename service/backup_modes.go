package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/instance"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// RestoreMode выбирает способ применения копии к отдельному закрытому профилю.
type RestoreMode string

const (
	RestoreMerge   RestoreMode = "merge"
	RestoreReplace RestoreMode = "replace"
)

// RestoreConflicts содержит количества конкурирующих личных данных.
type RestoreConflicts struct {
	ReadingStates  int  `json:"reading_states"`
	Annotations    int  `json:"annotations"`
	Collections    int  `json:"collections"`
	ManualMetadata int  `json:"manual_metadata"`
	Covers         int  `json:"covers"`
	Settings       bool `json:"settings"`
}

// RestorePreview содержит состав копии, сведения о назначении и путь для отката.
type RestorePreview struct {
	Backup          BackupSummary    `json:"backup"`
	TargetExists    bool             `json:"target_exists"`
	Conflicts       RestoreConflicts `json:"conflicts"`
	PreviousProfile string           `json:"previous_profile,omitempty"`
}

// PreviewBackup проверяет копию и подсчитывает конфликты с отдельным закрытым профилем.
func PreviewBackup(ctx context.Context, r io.Reader, targetDir string) (RestorePreview, error) {
	data, err := decodeBackup(ctx, r)
	if err != nil {
		return RestorePreview{}, err
	}
	preview := RestorePreview{Backup: data.summary()}
	if strings.TrimSpace(targetDir) == "" {
		return preview, nil
	}
	target, err := openRestoreTarget(ctx, targetDir)
	if errors.Is(err, os.ErrNotExist) {
		return preview, nil
	}
	if err != nil {
		return preview, err
	}
	defer target.close()
	return target.preview(ctx, data)
}

// RestoreBackupToProfile изолирует изменения и обменивает каталоги после полной проверки.
func RestoreBackupToProfile(ctx context.Context, r io.Reader, targetDir string, mode RestoreMode) (RestorePreview, error) {
	if mode != RestoreMerge && mode != RestoreReplace {
		return RestorePreview{}, errors.New("укажите режим merge или replace")
	}
	data, err := decodeBackup(ctx, r)
	if err != nil {
		return RestorePreview{}, err
	}
	target, err := openRestoreTarget(ctx, targetDir)
	if err != nil {
		return RestorePreview{}, err
	}
	defer target.close()
	preview, err := target.preview(ctx, data)
	if err != nil {
		return preview, err
	}
	private, err := os.MkdirTemp(filepath.Dir(target.path), ".libreshelf-previous-*")
	if err != nil {
		return preview, err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(private)
		}
	}()
	stage := filepath.Join(private, "profile")
	if err := os.Mkdir(stage, 0700); err != nil {
		return preview, err
	}
	if err := copyProfileEntries(ctx, target.path, stage); err != nil {
		return preview, err
	}
	if mode == RestoreMerge {
		if err := target.db.CopySnapshot(ctx, filepath.Join(stage, "catalog.sqlite")); err != nil {
			return preview, err
		}
		settings := target.settings
		known := make(map[string]bool, len(settings.Sources))
		for _, def := range settings.Sources {
			known[def.ID] = true
		}
		for _, def := range data.Settings.Sources {
			if !known[def.ID] {
				def.Enabled = false
				settings.Sources = append(settings.Sources, def)
			}
		}
		data.Settings = settings
	}
	var retainedCovers map[string]bool
	if mode == RestoreMerge {
		retainedCovers = target.covers
	}
	if err := populateBackupProfile(ctx, data, stage, target.path, mode == RestoreMerge, retainedCovers); err != nil {
		return preview, err
	}
	if err := target.db.Close(); err != nil {
		return preview, err
	}
	if err := ctx.Err(); err != nil {
		return preview, err
	}
	if err := exchangeBackupProfile(stage, target.path); err != nil {
		return preview, err
	}
	published = true
	preview.PreviousProfile = stage
	return preview, nil
}

type restoreTarget struct {
	path     string
	db       *catalog.Store
	owner    *instance.Lock
	settings config.Config
	covers   map[string]bool
}

func openRestoreTarget(ctx context.Context, path string) (*restoreTarget, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("укажите каталог закрытого профиля")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("назначение должно быть каталогом профиля")
	}
	for _, name := range []string{"catalog.sqlite", "settings.json", "instance.lock", "overrides", filepath.Join("overrides", "covers")} {
		info, err := os.Lstat(filepath.Join(path, name))
		switch name {
		case "overrides", filepath.Join("overrides", "covers"):
			if err == nil && info.IsDir() || errors.Is(err, os.ErrNotExist) {
				continue
			}
		case "instance.lock":
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			fallthrough
		default:
			if err == nil && info.Mode().IsRegular() {
				continue
			}
		}
		return nil, fmt.Errorf("недопустимый файл профиля %q", name)
	}
	owner, err := instance.Acquire(path)
	if err != nil {
		return nil, err
	}
	settings, err := config.Open(filepath.Join(path, "settings.json"))
	if err != nil {
		_ = owner.Close()
		return nil, err
	}
	db, err := catalog.OpenSnapshotSource(ctx, filepath.Join(path, "catalog.sqlite"))
	if err != nil {
		_ = owner.Close()
		return nil, err
	}
	return &restoreTarget{path: path, db: db, owner: owner, settings: settings.Snapshot()}, nil
}

func (t *restoreTarget) close() {
	_ = t.db.Close()
	_ = t.owner.Close()
}

func (t *restoreTarget) preview(ctx context.Context, backup backupPayload) (RestorePreview, error) {
	result := RestorePreview{Backup: backup.summary(), TargetExists: true}
	coverPrefix := profileCoverPrefix(t.path)
	current, _, err := t.db.PersonalSnapshot(ctx, coverPrefix, MaxBackupBytes)
	if err != nil {
		return result, err
	}
	books := make(map[string]catalog.Record, len(current.Books))
	t.covers = make(map[string]bool)
	for _, record := range current.Books {
		books[record.ID] = record
		if strings.HasPrefix(filepath.Clean(record.CoverPath), coverPrefix) {
			t.covers[record.ID] = true
		}
	}
	for _, record := range backup.Catalog.Books {
		active, found := books[record.ID]
		if !found {
			continue
		}
		if record.State.UpdatedAt != 0 && active.State.UpdatedAt != 0 && record.State != active.State {
			result.Conflicts.ReadingStates++
		}
		if record.MetadataState == "manual" && active.MetadataState == "manual" && !reflect.DeepEqual(record.Metadata, active.Metadata) {
			result.Conflicts.ManualMetadata++
		}
	}
	for _, cover := range backup.Covers {
		if t.covers[cover.BookID] {
			result.Conflicts.Covers++
		}
	}
	annotations := make(map[string]catalog.Annotation, len(current.Annotations))
	for _, note := range current.Annotations {
		annotations[note.ID] = note
	}
	for _, note := range backup.Catalog.Annotations {
		active, found := annotations[note.ID]
		active.BookTitle, note.BookTitle = "", ""
		if len(note.Tags) == 0 {
			note.Tags = nil
		}
		if found && !reflect.DeepEqual(active, note) {
			result.Conflicts.Annotations++
		}
	}
	collections := make(map[string]catalog.Collection, len(current.Collections))
	for _, collection := range current.Collections {
		collections[collection.ID] = collection
	}
	for _, collection := range backup.Catalog.Collections {
		if active, found := collections[collection.ID]; found && active != collection {
			result.Conflicts.Collections++
		}
	}
	result.Conflicts.Settings = !reflect.DeepEqual(portableSettings(t.settings), backup.Settings)
	return result, ctx.Err()
}

func profileCoverPrefix(path string) string {
	return filepath.Join(path, "overrides", "covers") + string(filepath.Separator)
}

func copyProfileEntries(ctx context.Context, from, to string) error {
	remaining := 250000
	return filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		remaining--
		if remaining < 0 {
			return errors.New("профиль содержит слишком много файлов для атомарного восстановления")
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		switch rel {
		case ".", "catalog.sqlite", "catalog.sqlite-shm", "catalog.sqlite-wal", "catalog.sqlite-journal", "settings.json", "instance.lock":
			return nil
		}
		dest := filepath.Join(to, rel)
		switch {
		case entry.IsDir():
			return os.Mkdir(dest, 0700)
		case entry.Type().IsRegular():
			return os.Link(path, dest)
		case entry.Type()&os.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, dest)
		default:
			return fmt.Errorf("неподдерживаемый файл профиля %q", rel)
		}
	})
}
