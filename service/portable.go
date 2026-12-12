package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"libreshelf/catalog"
	"libreshelf/config"
)

const portableMarker = ".libreshelf-portable.json"

type portableOrigin struct {
	DataDir    string `json:"data_dir"`
	VolumeRoot string `json:"volume_root"`
}

func nearbyPortableDir() string {
	executable, err := os.Executable()
	if err != nil {
		return ""
	}
	for dir := filepath.Dir(executable); ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(filepath.Join(dir, portableMarker)); err == nil && info.Mode().IsRegular() {
			return dir
		}
		if filepath.Dir(dir) == dir {
			return ""
		}
	}
}

func relocatePortable(ctx context.Context, dataDir string, db *catalog.Store, settings *config.Store) error {
	marker := filepath.Join(dataDir, portableMarker)
	data, err := os.ReadFile(marker)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var before portableOrigin
	if json.Unmarshal(data, &before) != nil || before.DataDir == "" || before.VolumeRoot == "" {
		return errors.New("неверные исходные пути переносимого профиля")
	}
	after := portableOrigin{DataDir: dataDir, VolumeRoot: filepath.Dir(dataDir)}
	if before == after {
		return nil
	}
	paths := []catalog.PathMove{catalog.NewPathMove(before.DataDir, after.DataDir), catalog.NewPathMove(before.VolumeRoot, after.VolumeRoot)}
	rebase := func(path string) string {
		for _, move := range paths {
			if next := move.Path(path); next != path {
				return next
			}
		}
		return path
	}
	if err = db.RelocatePaths(ctx, paths); err != nil {
		return fmt.Errorf("перенос каталога: %w", err)
	}
	if err = settings.Update(func(c *config.Config) error {
		for i := range c.Sources {
			item := &c.Sources[i]
			item.Path, item.ArchiveRoot = rebase(item.Path), rebase(item.ArchiveRoot)
		}
		return nil
	}); err != nil {
		return err
	}
	app := App{DataDir: dataDir}
	for _, def := range settings.Snapshot().Sources {
		if err = ctx.Err(); err != nil {
			return err
		}
		current := app.loadArchiveFingerprints(def.ID)
		if len(current) == 0 {
			continue
		}
		updated := make(map[string]string, len(current))
		for path, hash := range current {
			updated[rebase(path)] = hash
		}
		if err = app.saveArchiveFingerprints(def.ID, updated); err != nil {
			return err
		}
	}
	data, err = json.Marshal(after)
	if err != nil {
		return err
	}
	return atomicWrite(marker, data)
}
