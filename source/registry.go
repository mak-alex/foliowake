package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Registry связывает типы источников с явно зарегистрированными обработчиками.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]Provider
}

// NewRegistry создаёт реестр; повторная регистрация в аргументах является ошибкой композиции.
func NewRegistry(providers ...Provider) *Registry {
	r := &Registry{providers: make(map[string]Provider)}
	for _, p := range providers {
		if err := r.Register(p); err != nil {
			panic(err)
		}
	}
	return r
}

// Register добавляет обработчик без замены уже зарегистрированного типа.
func (r *Registry) Register(p Provider) error {
	if p == nil {
		return fmt.Errorf("источник: отсутствует обработчик")
	}
	kind := strings.ToLower(strings.TrimSpace(p.Kind()))
	if kind == "" {
		return fmt.Errorf("источник: пустой тип обработчика")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.providers == nil {
		r.providers = make(map[string]Provider)
	}
	if _, exists := r.providers[kind]; exists {
		return fmt.Errorf("источник %q уже зарегистрирован", kind)
	}
	r.providers[kind] = p
	return nil
}

// Get возвращает обработчик указанного типа.
func (r *Registry) Get(kind string) (Provider, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[strings.ToLower(strings.TrimSpace(kind))]
	if !ok {
		return nil, fmt.Errorf("неизвестный тип источника %q", kind)
	}
	return p, nil
}

// Kinds возвращает упорядоченный список поддерживаемых типов.
func (r *Registry) Kinds() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	kinds := make([]string, 0, len(r.providers))
	for k := range r.providers {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	return kinds
}

// Scan передаёт перечисление обработчику; политика включения источника принадлежит приложению.
func (r *Registry) Scan(ctx context.Context, def Definition, yield func(Entry) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if yield == nil {
		return fmt.Errorf("источник: отсутствует приёмник записей")
	}
	p, err := r.Get(def.Kind)
	if err != nil {
		return err
	}
	return p.Scan(ctx, def, yield)
}

// SourceID сохраняет заданную идентичность; для новой конфигурации вычисляется устойчивый идентификатор.
func SourceID(def Definition, kind string) string {
	if id := strings.TrimSpace(def.ID); id != "" {
		return id
	}
	location := def.URL
	if def.Path != "" {
		location = filepath.Clean(def.Path)
		if abs, err := filepath.Abs(location); err == nil {
			location = abs
		}
	} else if u, err := url.Parse(location); err == nil {
		u.Fragment = ""
		u.User = nil
		u.Scheme = strings.ToLower(u.Scheme)
		u.Host = strings.ToLower(u.Host)
		location = u.String()
	}
	h := sha256.Sum256([]byte(strings.ToLower(kind) + "\x00" + location))
	return strings.ToLower(kind) + "-" + hex.EncodeToString(h[:12])
}

// StableKey получает компактный ключ из однозначно разделённых составляющих.
func StableKey(parts ...string) string {
	size := 0
	for _, p := range parts {
		size += len(p) + 21
	}
	data := make([]byte, 0, size)
	for _, p := range parts {
		data = strconv.AppendInt(data, int64(len(p)), 10)
		data = append(data, ':')
		data = append(data, p...)
	}
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:16])
}

// SafeMember запрещает пути ZIP, способные покинуть логический корень архива.
func SafeMember(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "\\\x00") || strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("недопустимое имя записи ZIP %q", name)
	}
	if len(name) >= 2 && name[1] == ':' {
		return "", fmt.Errorf("недопустимый путь записи ZIP %q", name)
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", fmt.Errorf("выход за корень ZIP запрещён: %q", name)
		}
	}
	clean := path.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("недопустимое имя записи ZIP %q", name)
	}
	return clean, nil
}

// JoinUnder формирует локальный путь из доверенного корня и относительного имени каталога.
func JoinUnder(root, name string) (string, error) {
	clean, err := SafeMember(name)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, filepath.FromSlash(clean)), nil
}

// IsAppleDouble распознаёт служебное имя macOS при перечислении файлов каталога.
func IsAppleDouble(name string) bool { return strings.HasPrefix(name, "._") }

// NormalizeFormat приводит расширение или MIME-подобный суффикс к единому регистру.
func NormalizeFormat(ext string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
}

// ValidateHTTPURL проверяет сетевой адрес без передачи учётных данных в URL.
func ValidateHTTPURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("некорректный адрес источника")
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("требуется HTTP(S)-адрес без учётных данных")
	}
	return u, nil
}

type requestOriginKey struct{}

type requestOrigin struct {
	catalog     *url.URL
	flibustaCDN bool
}

// WithHTTPOrigin ограничивает сетевые запросы текущей операции адресом подключённого источника.
func WithHTTPOrigin(ctx context.Context, raw string) (context.Context, error) {
	catalog, err := ValidateHTTPURL(raw)
	if err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, requestOriginKey{}, requestOrigin{catalog: catalog}), nil
}

// WithOPDSAcquisition разрешает получение файлов только из подключённого каталога и его известного хранилища.
func WithOPDSAcquisition(ctx context.Context, def Definition) (context.Context, error) {
	if def.Kind != "opds" {
		return ctx, fmt.Errorf("получение публикации допускается только для источника OPDS")
	}
	catalog, err := ValidateHTTPURL(def.URL)
	if err != nil {
		return ctx, err
	}
	// Флибуста перенаправляет загрузки с /b/ на отдельное файловое хранилище.
	flibustaCDN := strings.EqualFold(catalog.Hostname(), "flibusta.is") && standardHTTPPort(catalog) &&
		(catalog.Path == "/opds" || strings.HasPrefix(catalog.Path, "/opds/"))
	return context.WithValue(ctx, requestOriginKey{}, requestOrigin{catalog: catalog, flibustaCDN: flibustaCDN}), nil
}

// RequestHTTPURL дополнительно проверяет границу источника, если она задана вызывающей стороной.
func RequestHTTPURL(ctx context.Context, raw string) (*url.URL, error) {
	target, err := ValidateHTTPURL(raw)
	if err != nil {
		return nil, err
	}
	policy, _ := ctx.Value(requestOriginKey{}).(requestOrigin)
	origin := policy.catalog
	if origin == nil || sameHTTPOrigin(origin, target) || policy.flibustaCDN &&
		target.Scheme == "https" && standardHTTPPort(target) && strings.EqualFold(target.Hostname(), "static.flibusta.is") {
		return target, nil
	}
	return nil, fmt.Errorf("ссылка ведёт за пределы подключённого каталога")
}

func standardHTTPPort(address *url.URL) bool {
	return address.Port() == "" || address.Scheme == "https" && address.Port() == "443" ||
		address.Scheme == "http" && address.Port() == "80"
}

func sameHTTPOrigin(origin, target *url.URL) bool {
	if !strings.EqualFold(origin.Hostname(), target.Hostname()) {
		return false
	}
	if standardHTTPPort(origin) && standardHTTPPort(target) {
		return origin.Scheme == target.Scheme || origin.Scheme == "http" && target.Scheme == "https"
	}
	return origin.Scheme == target.Scheme && origin.Port() == target.Port()
}
