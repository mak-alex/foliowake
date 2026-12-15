package format

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

var (
	ErrUnsupported = errors.New("формат не поддерживается")
	ErrLimit       = errors.New("превышено ограничение документа")
	ErrMalformed   = errors.New("повреждённый документ")
)

// Registry выполняет явное сопоставление форматов и расширений; чтение потокобезопасно.
type Registry struct {
	mu         sync.RWMutex
	formats    map[string]Handler
	extensions map[string]Handler
}

// NewRegistry создаёт пустой реестр без скрытой регистрации обработчиков.
func NewRegistry() *Registry {
	return &Registry{formats: make(map[string]Handler), extensions: make(map[string]Handler)}
}

// Register атомарно добавляет обработчик и отклоняет неоднозначные расширения.
func (r *Registry) Register(h Handler) error {
	if h == nil {
		return errors.New("не задан обработчик формата")
	}
	id := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(h.ID())), ".")
	if id == "" {
		return errors.New("не задан идентификатор формата")
	}
	exts := h.Extensions()
	if len(exts) == 0 {
		return errors.New("не заданы расширения формата")
	}
	normalized := make(map[string]struct{}, len(exts))
	for _, ext := range exts {
		ext = strings.ToLower(strings.TrimSpace(ext))
		if !strings.HasPrefix(ext, ".") || len(ext) < 2 || strings.ContainsAny(ext, "/\\ \t\n\r") {
			return fmt.Errorf("некорректное расширение %q", ext)
		}
		normalized[ext] = struct{}{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.formats == nil {
		r.formats = make(map[string]Handler)
		r.extensions = make(map[string]Handler)
	}
	if _, ok := r.formats[id]; ok {
		return fmt.Errorf("формат %q уже зарегистрирован", id)
	}
	for ext := range normalized {
		if _, ok := r.extensions[ext]; ok {
			return fmt.Errorf("расширение %q уже зарегистрировано", ext)
		}
	}
	r.formats[id] = h
	for ext := range normalized {
		r.extensions[ext] = h
	}
	return nil
}

// ForFormat находит обработчик по идентификатору либо зарегистрированному расширению.
func (r *Registry) ForFormat(id string) (Handler, error) {
	id = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(id)), ".")
	r.mu.RLock()
	h, ok := r.formats[id]
	if !ok {
		h, ok = r.extensions["."+id]
	}
	r.mu.RUnlock()
	if !ok {
		return nil, unsupportedHandler(id)
	}
	return h, nil
}

// ForPath выбирает наиболее длинное зарегистрированное расширение имени файла.
func (r *Registry) ForPath(name string) (Handler, error) {
	name = strings.ToLower(filepath.Base(name))
	r.mu.RLock()
	defer r.mu.RUnlock()
	var best Handler
	length := 0
	for ext, h := range r.extensions {
		if len(ext) > length && strings.HasSuffix(name, ext) {
			best, length = h, len(ext)
		}
	}
	if best == nil {
		return nil, unsupportedHandler(name)
	}
	return best, nil
}

func unsupportedHandler(name string) error {
	suffix := strings.TrimPrefix(filepath.Ext(name), ".")
	if name == "djvu" || name == "djv" || suffix == "djvu" || suffix == "djv" {
		return fmt.Errorf("%w: DjVu требует установленный DjVuLibre и FOLIOWAKE_DJVULIBRE_DIR на сервере или настольном приложении", ErrUnsupported)
	}
	return fmt.Errorf("%w: %s", ErrUnsupported, name)
}

// Handlers возвращает независимый, упорядоченный по идентификатору список.
func (r *Registry) Handlers() []Handler {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]Handler, 0, len(r.formats))
	for _, h := range r.formats {
		result = append(result, h)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID() < result[j].ID() })
	return result
}
