// Package cache предоставляет ограниченный дисковый LRU для воспроизводимых данных.
package cache

import (
	"bytes"
	"container/list"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var (
	ErrClosed      = errors.New("cache: хранилище закрыто")
	ErrTooLarge    = errors.New("cache: объект превышает размер кэша")
	ErrInvalidKey  = errors.New("cache: недопустимый ключ")
	ErrInvalidMIME = errors.New("cache: недопустимый MIME-тип")
)

// Options задаёт отдельный каталог и полный размер файлов кэша, включая метаданные.
type Options struct {
	Dir      string
	MaxBytes int64
}

// Stats является согласованным снимком счётчиков без обхода файловой системы.
type Stats struct {
	Dir          string `json:"dir"`
	Entries      int    `json:"entries"`
	Bytes        int64  `json:"bytes"`
	PayloadBytes int64  `json:"payload_bytes"`
	MaxBytes     int64  `json:"max_bytes"`
	Closed       bool   `json:"closed"`
}

type record struct {
	Version int    `json:"version"`
	Key     string `json:"key"`
	File    string `json:"file"`
	Size    int64  `json:"size"`
	MIME    string `json:"mime"`
}

type entry struct {
	record
	metaPath string
	cost     int64
	touched  time.Time
	element  *list.Element
}

// Disk сериализует обращения внутри процесса. Каталог должен иметь одного владельца Disk.
// LRU хранится в памяти; время использования восстанавливается по mtime sidecar-файлов.
type Disk struct {
	dir                string
	max, used, payload int64
	gate               chan struct{}
	entries            map[string]*entry
	files              map[string]*entry
	order              list.List
	orphans            map[string]int64
	closed             bool
	closeErr           error
}

// New восстанавливает индекс один раз и приводит существующий кэш к заданному пределу.
// Неизвестные файлы каталога не считаются собственностью кэша и не удаляются.
func New(opts Options) (*Disk, error) {
	if strings.TrimSpace(opts.Dir) == "" || opts.MaxBytes <= 0 {
		return nil, errors.New("cache: необходимы каталог и положительный MaxBytes")
	}
	dir, err := filepath.Abs(opts.Dir)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	d := &Disk{dir: dir, max: opts.MaxBytes, gate: make(chan struct{}, 1), entries: map[string]*entry{}, files: map[string]*entry{}, orphans: map[string]int64{}}
	d.gate <- struct{}{}
	if err = d.restore(); err != nil {
		return nil, err
	}
	return d, nil
}

func validKey(key string) bool {
	if len(key) == 0 || len(key) > 192 || key[0] == '.' || strings.Contains(key, "..") {
		return false
	}
	for _, c := range key {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

func digest(key string) string { sum := sha256.Sum256([]byte(key)); return hex.EncodeToString(sum[:]) }
func isHex(s string, length int) bool {
	if len(s) != length {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && strings.ToLower(s) == s
}
func metaName(name string) bool {
	return strings.HasSuffix(name, ".json") && isHex(strings.TrimSuffix(name, ".json"), 64)
}
func blobName(name string) bool {
	base := strings.TrimSuffix(name, ".blob")
	return name != base && len(base) == 89 && base[64] == '-' && isHex(base[:64], 64) && isHex(base[65:], 24)
}
func normalizeMIME(value string) (string, error) {
	if value == "" {
		return "application/octet-stream", nil
	}
	if len(value) > 512 {
		return "", ErrInvalidMIME
	}
	t, params, err := mime.ParseMediaType(value)
	if err != nil || !strings.Contains(t, "/") {
		return "", ErrInvalidMIME
	}
	return mime.FormatMediaType(t, params), nil
}

func (d *Disk) lock(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-d.gate:
	}
	if err := ctx.Err(); err != nil {
		d.unlock()
		return err
	}
	if d.closed {
		d.unlock()
		return ErrClosed
	}
	return nil
}
func (d *Disk) unlock() { d.gate <- struct{}{} }

func (d *Disk) restore() error {
	files, err := os.ReadDir(d.dir)
	if err != nil {
		return err
	}
	var restored []*entry
	live := map[string]bool{}
	for _, file := range files {
		if !metaName(file.Name()) {
			continue
		}
		path := filepath.Join(d.dir, file.Name())
		info, e := file.Info()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() || info.Size() > 4096 {
			if e = removeFile(path); e != nil {
				return e
			}
			continue
		}
		raw, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		var r record
		e = json.Unmarshal(raw, &r)
		valid := e == nil && r.Version == 1 && validKey(r.Key) && file.Name() == digest(r.Key)+".json" && blobName(r.File) && strings.HasPrefix(r.File, digest(r.Key)+"-") && r.Size >= 0 && r.Size <= d.max
		if valid {
			r.MIME, e = normalizeMIME(r.MIME)
			valid = e == nil
		}
		var payloadInfo os.FileInfo
		if valid {
			payloadInfo, e = os.Lstat(filepath.Join(d.dir, r.File))
			valid = e == nil && payloadInfo.Mode().IsRegular() && payloadInfo.Size() == r.Size
		}
		if !valid {
			if e = removeFile(path); e != nil {
				return e
			}
			continue
		}
		cost := r.Size + info.Size()
		if cost < 0 || cost > d.max {
			if e = removeFile(path); e != nil {
				return e
			}
			continue
		}
		value := &entry{record: r, metaPath: path, cost: cost, touched: info.ModTime()}
		restored = append(restored, value)
		live[r.File] = true
	}
	// Публикация sidecar является точкой фиксации; остальные payload являются остатками сбоя.
	for _, file := range files {
		name := file.Name()
		if (blobName(name) && !live[name]) || (strings.HasPrefix(name, ".meta-") && strings.HasSuffix(name, ".tmp")) {
			if err = removeFile(filepath.Join(d.dir, name)); err != nil {
				return err
			}
		}
	}
	sort.Slice(restored, func(i, j int) bool {
		if restored[i].touched.Equal(restored[j].touched) {
			return restored[i].Key < restored[j].Key
		}
		return restored[i].touched.Before(restored[j].touched)
	})
	for _, e := range restored {
		d.add(e)
	}
	for d.used > d.max {
		if err = d.remove(d.order.Front().Value.(*entry)); err != nil {
			return err
		}
	}
	return nil
}

func (d *Disk) add(e *entry) {
	e.element = d.order.PushBack(e)
	d.entries[e.Key] = e
	d.files[e.File] = e
	d.used += e.cost
	d.payload += e.Size
}
func (d *Disk) forget(e *entry) {
	delete(d.entries, e.Key)
	delete(d.files, e.File)
	d.order.Remove(e.element)
	d.used -= e.cost
	d.payload -= e.Size
}
func removeFile(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
func (d *Disk) remove(e *entry) error {
	if err := removeFile(e.metaPath); err != nil {
		return err
	}
	if err := removeFile(filepath.Join(d.dir, e.File)); err != nil {
		return err
	}
	d.forget(e)
	return nil
}

func (d *Disk) cleanupOrphans() error {
	for path, size := range d.orphans {
		if err := removeFile(path); err != nil {
			return err
		}
		delete(d.orphans, path)
		d.used -= size
		d.payload -= size
	}
	return nil
}

func writeContext(ctx context.Context, file *os.File, data []byte) error {
	for len(data) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := file.Write(data[:min(len(data), 64<<10)])
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return file.Sync()
}

// Put публикует неизменяемый payload атомарной заменой JSON sidecar.
// Объект крупнее всего лимита не вытесняет существующие записи.
func (d *Disk) Put(ctx context.Context, key string, data []byte, mediaType string) (string, error) {
	if !validKey(key) {
		return "", ErrInvalidKey
	}
	mediaType, err := normalizeMIME(mediaType)
	if err != nil {
		return "", err
	}
	if err = d.lock(ctx); err != nil {
		return "", err
	}
	defer d.unlock()
	if int64(len(data)) > d.max {
		return "", ErrTooLarge
	}
	if err = d.cleanupOrphans(); err != nil {
		return "", err
	}
	var random [12]byte
	if _, err = rand.Read(random[:]); err != nil {
		return "", err
	}
	hash := digest(key)
	r := record{Version: 1, Key: key, File: hash + "-" + hex.EncodeToString(random[:]) + ".blob", Size: int64(len(data)), MIME: mediaType}
	raw, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	if r.Size > d.max-int64(len(raw)) {
		return "", ErrTooLarge
	}
	path := filepath.Join(d.dir, r.File)
	payload, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	committed := false
	defer func() {
		if !committed {
			_ = removeFile(path)
		}
	}()
	err = writeContext(ctx, payload, data)
	closeErr := payload.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return "", err
	}
	meta, err := os.CreateTemp(d.dir, ".meta-*.tmp")
	if err != nil {
		return "", err
	}
	temp := meta.Name()
	defer removeFile(temp)
	err = writeContext(ctx, meta, raw)
	closeErr = meta.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return "", err
	}
	cost := r.Size + int64(len(raw))
	old := d.entries[key]
	oldCost := int64(0)
	if old != nil {
		oldCost = old.cost
	}
	for d.used-oldCost+cost > d.max {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		victim := d.order.Front()
		if old != nil && victim == old.element {
			victim = victim.Next()
		}
		if victim == nil {
			return "", ErrTooLarge
		}
		if err = d.remove(victim.Value.(*entry)); err != nil {
			return "", err
		}
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	metaPath := filepath.Join(d.dir, hash+".json")
	if err = os.Rename(temp, metaPath); err != nil {
		return "", err
	}
	committed = true
	if old != nil {
		d.forget(old)
	}
	d.add(&entry{record: r, metaPath: metaPath, cost: cost, touched: time.Now()})
	if old != nil {
		oldPath := filepath.Join(d.dir, old.File)
		if err = removeFile(oldPath); err != nil {
			d.orphans[oldPath] = old.Size
			d.used += old.Size
			d.payload += old.Size
			return path, fmt.Errorf("cache: удаление заменённого payload: %w", err)
		}
	}
	return path, nil
}

// Get возвращает отдельный срез данных и обновляет порядок LRU.
// Отсутствующий либо повреждённый объект обозначается os.ErrNotExist.
func (d *Disk) Get(ctx context.Context, key string) ([]byte, string, error) {
	if !validKey(key) {
		return nil, "", ErrInvalidKey
	}
	if err := d.lock(ctx); err != nil {
		return nil, "", err
	}
	defer d.unlock()
	return d.read(ctx, d.entries[key])
}

// GetByPath читает конкретную опубликованную версию и обновляет её положение в очереди вытеснения.
func (d *Disk) GetByPath(ctx context.Context, path string) ([]byte, string, error) {
	if filepath.Dir(path) != d.dir {
		return nil, "", os.ErrNotExist
	}
	if err := d.lock(ctx); err != nil {
		return nil, "", err
	}
	defer d.unlock()
	return d.read(ctx, d.files[filepath.Base(path)])
}

func (d *Disk) read(ctx context.Context, e *entry) ([]byte, string, error) {
	if e == nil {
		return nil, "", os.ErrNotExist
	}
	path := filepath.Join(d.dir, e.File)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != e.Size {
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, "", err
		}
		_ = d.remove(e)
		return nil, "", os.ErrNotExist
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	var buffer bytes.Buffer
	chunk := make([]byte, 64<<10)
	reader := io.LimitReader(file, e.Size+1)
	for {
		if err = ctx.Err(); err != nil {
			return nil, "", err
		}
		n, readErr := reader.Read(chunk)
		if n > 0 {
			_, _ = buffer.Write(chunk[:n])
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, "", readErr
		}
	}
	if int64(buffer.Len()) != e.Size {
		_ = d.remove(e)
		return nil, "", os.ErrNotExist
	}
	e.touched = time.Now()
	d.order.MoveToBack(e.element)
	// Ошибка сохранения mtime не препятствует использованию уже проверенного содержимого.
	_ = os.Chtimes(e.metaPath, e.touched, e.touched)
	return buffer.Bytes(), e.MIME, nil
}

// Stats не выполняет обход каталога и допускается после закрытия хранилища.
func (d *Disk) Stats() Stats {
	<-d.gate
	defer d.unlock()
	return Stats{Dir: d.dir, Entries: len(d.entries), Bytes: d.used, PayloadBytes: d.payload, MaxBytes: d.max, Closed: d.closed}
}

// Close завершает обращения, сохраняя файлы для следующего запуска.
func (d *Disk) Close() error {
	<-d.gate
	defer d.unlock()
	if d.closed {
		return d.closeErr
	}
	d.closed = true
	d.closeErr = d.cleanupOrphans()
	return d.closeErr
}
