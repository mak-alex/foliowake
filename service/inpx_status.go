package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/source"
)

type SourceINPXView struct {
	MaintainINPX bool         `json:"maintain_inpx"`
	Items        []INPXStatus `json:"items"`
}

type INPXStatus struct {
	Kind        string `json:"kind"`
	State       string `json:"state"`
	PublishedAt int64  `json:"published_at,omitempty"`
}

// SourceINPXStatus сообщает о последней исправной публикации и её соответствии каталогу.
func (a *App) SourceINPXStatus(ctx context.Context, id string) (SourceINPXView, error) {
	def, err := a.sharedINPXSource(ctx, id)
	if err != nil {
		return SourceINPXView{}, err
	}
	revisions, err := a.Catalog.INPXRevisions(ctx, id)
	if err != nil {
		return SourceINPXView{}, err
	}
	root, err := filepath.Abs(def.Path)
	if err != nil {
		return SourceINPXView{}, err
	}
	a.healthMu.RLock()
	check, health := a.inpxChecks[id], a.sourceHealth[id]
	a.healthMu.RUnlock()
	if check.path != def.Path {
		check = inpxCheck{}
	}
	rootKey := inpxPublicationRootKey(root)
	items := []INPXStatus{{Kind: "books"}, {Kind: "comics"}}
	for i, revision := range []int64{revisions.Books, revisions.Comics} {
		item := &items[i]
		item.State = "pending"
		index, err := a.openMaintainedINPX(ctx, id, item.Kind)
		var current bool
		if err == nil {
			if published, ok := readINPXPublication(index); ok {
				item.PublishedAt = published.timestamp
				current = published.rootKey == rootKey && published.revision == revision
			}
			_ = index.Close()
		}
		switch {
		case !def.Enabled || !def.MaintainINPX:
			item.State = "disabled"
		case health == "offline" || check.result == "offline":
			item.State = "offline"
		case health == "scanning":
		case current && check.path != "":
			item.State = "ready"
		case check.result == "error":
			item.State = "error"
		}
	}
	return SourceINPXView{MaintainINPX: def.MaintainINPX, Items: items}, nil
}

var ErrINPXSourceFolder = errors.New("для обновляемого INPX нужна локальная папка")

func validateINPXSourceFolder(path string) error {
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return ErrINPXSourceFolder
	}
	return nil
}

// SetSourceINPX меняет единственный параметр существующего источника владельца.
func (a *App) SetSourceINPX(ctx context.Context, id string, maintain bool) error {
	def, err := a.sharedINPXSource(ctx, id)
	if err != nil {
		return err
	}
	if maintain {
		if err := validateINPXSourceFolder(def.Path); err != nil {
			return err
		}
	}
	return a.Settings.Update(func(c *config.Config) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		for i := range c.Sources {
			current := &c.Sources[i]
			if current.ID != id || current.Kind != "files" || current.Path != def.Path {
				continue
			}
			current.MaintainINPX = maintain
			return nil
		}
		return os.ErrNotExist
	})
}

// OpenSourceINPX возвращает индекс подключённого файлового источника из области владельца.
func (a *App) OpenSourceINPX(ctx context.Context, id, kind string) (*os.File, error) {
	if _, err := a.sharedINPXSource(ctx, id); err != nil {
		return nil, err
	}
	file, err := a.openMaintainedINPX(ctx, id, kind)
	if err != nil {
		return nil, err
	}
	if _, ok := readINPXPublication(file); ok {
		return file, nil
	}
	_ = file.Close()
	return nil, os.ErrNotExist
}

func (a *App) sharedINPXSource(ctx context.Context, id string) (source.Definition, error) {
	if catalog.ProfileID(ctx) != "" {
		return source.Definition{}, os.ErrPermission
	}
	def, err := a.FindSource(id)
	if err != nil || def.Kind != "files" {
		return source.Definition{}, os.ErrNotExist
	}
	return def, nil
}
