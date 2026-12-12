package bookimportandroid

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

type File struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

type Selection struct {
	Files      []File `json:"files"`
	Skipped    int    `json:"skipped"`
	Limited    bool   `json:"limited"`
	Selected   bool   `json:"selected"`
	Multiple   bool   `json:"multiple"`
	SharedRoot string `json:"sharedRoot"`
	stage      string
}

// Pick открывает системный выбор файлов или каталога и временно сохраняет книги в кеше приложения.
func Pick(ctx context.Context, folder bool) (Selection, error) {
	return pick(ctx, "pick", map[string]any{"folder": folder})
}

// Shared запрашивает доступ к загрузкам или к общей памяти устройства.
func Shared(ctx context.Context, downloadsOnly bool) (Selection, error) {
	return pick(ctx, "shared", map[string]any{"downloads": downloadsOnly})
}

func HasReceived(ctx context.Context) bool {
	var pending bool
	err := mygo.Native("libreshelfBookImport").Call(ctx, "hasReceived", nil, &pending)
	return err == nil && pending
}

func Receive(ctx context.Context) (Selection, error) {
	return pick(ctx, "receive", make(map[string]any))
}

func pick(ctx context.Context, method string, args map[string]any) (Selection, error) {
	var result struct {
		Selection
		Stage string `json:"stage"`
	}
	id := rand.Text()
	args["id"] = id
	plugin := mygo.Native("libreshelfBookImport")
	err := plugin.Call(ctx, method, args, &result)
	if err != nil && ctx.Err() != nil {
		cancelCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = plugin.Call(cancelCtx, "cancel", map[string]string{"id": id}, nil)
	}
	if result.Stage != "" && filepath.Base(result.Stage) == "libreshelf-book-import-"+id {
		result.Selection.stage = result.Stage
	}
	if root := result.SharedRoot; err == nil && root != "" && (!result.Selected || !filepath.IsAbs(root) || root == string(filepath.Separator) || root != filepath.Clean(root) || strings.ContainsRune(root, '\x00')) {
		result.SharedRoot = ""
		return result.Selection, errors.New("Android вернул неверный путь к общей памяти")
	}
	return result.Selection, err
}

// Cleanup освобождает временные копии после завершения импорта.
func (s Selection) Cleanup() {
	if s.stage == "" {
		return
	}
	for _, file := range s.Files {
		if filepath.Dir(file.Path) == s.stage {
			_ = os.Remove(file.Path)
		}
	}
	_ = os.Remove(s.stage)
}
