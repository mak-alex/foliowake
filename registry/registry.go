// Package registry предоставляет типизированный реестр явно подключаемых расширений.
package registry

import (
	"fmt"
	"sort"
	"sync"
)

// Identified является минимальным контрактом расширения со стабильным идентификатором.
type Identified interface{ ID() string }

// Registry синхронизирует регистрацию и выдаёт копии списка без раскрытия внутренней карты.
type Registry[T Identified] struct {
	mu    sync.RWMutex
	items map[string]T
}

// New создаёт пустой реестр; автоматическая регистрация посредством init не применяется.
func New[T Identified]() *Registry[T] { return &Registry[T]{items: map[string]T{}} }

// Register отвергает повторную регистрацию, чтобы порядок импортов не менял поведение.
func (r *Registry[T]) Register(item T) error {
	id := item.ID()
	if id == "" {
		return fmt.Errorf("расширение не указало идентификатор")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[id]; ok {
		return fmt.Errorf("расширение %q уже зарегистрировано", id)
	}
	r.items[id] = item
	return nil
}

// Get возвращает выбранное расширение или типизированное нулевое значение при ошибке.
func (r *Registry[T]) Get(id string) (T, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.items[id]
	if !ok {
		return value, fmt.Errorf("расширение %q не зарегистрировано", id)
	}
	return value, nil
}

// All перечисляет расширения в устойчивом порядке.
func (r *Registry[T]) All() []T {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]T, 0, len(r.items))
	for _, value := range r.items {
		out = append(out, value)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}
