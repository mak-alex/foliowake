// Package jobs выполняет ограниченные фоновые задания с отменой и кооперативной паузой.
package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"
)

// ErrQueueFull обозначает отсутствие места для нового ожидающего задания.
var ErrQueueFull = errors.New("очередь фоновых заданий заполнена")

// Snapshot является неизменяемым представлением состояния задания.
type Snapshot struct {
	ID                     string `json:"id"`
	Kind                   string `json:"kind"`
	Title                  string `json:"title"`
	TitleEN                string `json:"title_en,omitempty"`
	TitleKK                string `json:"title_kk,omitempty"`
	SourceID               string `json:"source_id,omitempty"`
	State                  string `json:"state"`
	Phase                  string `json:"phase"`
	PhaseRU                string `json:"phase_ru,omitempty"`
	PhaseEN                string `json:"phase_en,omitempty"`
	PhaseKK                string `json:"phase_kk,omitempty"`
	Processed              int64  `json:"processed"`
	Total                  int64  `json:"total"`
	Message                string `json:"message"`
	MessageEN              string `json:"message_en,omitempty"`
	MessageKK              string `json:"message_kk,omitempty"`
	Error                  string `json:"error,omitempty"`
	CreatedAt              int64  `json:"created_at"`
	UpdatedAt              int64  `json:"updated_at"`
	ArchiveWorkers         int    `json:"archive_workers,omitempty"`
	ArchiveWorkersActive   int    `json:"archive_workers_active,omitempty"`
	AdaptiveArchiveWorkers bool   `json:"adaptive_archive_workers,omitempty"`
}

// Task получает контекст и средство публикации прогресса.
type Task func(context.Context, *Progress) error

type entry struct {
	mu       sync.Mutex
	snapshot Snapshot
	ctx      context.Context
	cancel   context.CancelFunc
	resume   chan struct{}
	done     chan struct{}
	doneOnce sync.Once
	started  bool
	task     Task
	archive  *archiveGate
}

// Progress позволяет задаче отдавать управление при паузе и отмене.
type Progress struct{ e *entry }

// Checkpoint является точкой кооперативной приостановки между конечными единицами работы.
func (p *Progress) Checkpoint() error {
	return p.CheckpointContext(p.e.ctx)
}

// CheckpointContext учитывает отмену группы исполнителей в производном контексте задачи.
func (p *Progress) CheckpointContext(ctx context.Context) error {
	p.e.mu.Lock()
	resume := p.e.resume
	p.e.mu.Unlock()
	if resume != nil {
		select {
		case <-resume:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
}

// Report атомарно заменяет текущую фазу и счётчики без очереди событий на каждую книгу.
func (p *Progress) Report(phase string, processed, total int64, message string) {
	p.ReportLocalized(phase, processed, total, message, "", "")
}

// ReportLocalized keeps the original message and translates only generated progress text.
func (p *Progress) ReportLocalized(phase string, processed, total int64, message, english, kazakh string) {
	p.e.mu.Lock()
	defer p.e.mu.Unlock()
	p.e.snapshot.Phase = phase
	p.e.snapshot.Processed = processed
	p.e.snapshot.Total = total
	p.e.snapshot.Message = message
	p.e.snapshot.MessageEN = english
	p.e.snapshot.MessageKK = kazakh
	p.e.snapshot.UpdatedAt = time.Now().UnixMilli()
}

// Scheduler содержит ограниченную очередь и фиксированное число исполнителей.
type Scheduler struct {
	mu     sync.RWMutex
	ctx    context.Context
	cancel context.CancelFunc
	queue  []*entry
	wake   chan struct{}
	items  map[string]*entry
	wg     sync.WaitGroup
	closed bool
}

// New запускает исполнителей; capacity ограничивает число ожидающих заданий.
func New(ctx context.Context, workers, capacity int) *Scheduler {
	if workers < 1 {
		workers = 1
	}
	if capacity < 1 {
		capacity = 1
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &Scheduler{ctx: ctx, cancel: cancel, queue: make([]*entry, 0, capacity), wake: make(chan struct{}, 1), items: map[string]*entry{}}
	for range workers {
		s.wg.Add(1)
		go s.work()
	}
	return s
}

// Submit немедленно возвращает ошибку переполнения вместо блокирования интерфейса.
func (s *Scheduler) Submit(kind, title, sourceID string, task Task) (Snapshot, error) {
	return s.submit(kind, title, sourceID, task, nil)
}

func (s *Scheduler) submit(kind, title, sourceID string, task Task, archive *archiveGate) (Snapshot, error) {
	if task == nil {
		return Snapshot{}, errors.New("задача не задана")
	}
	if err := s.ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return Snapshot{}, err
	}
	id := hex.EncodeToString(b[:])
	now := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Snapshot{}, context.Canceled
	}
	if err := s.ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if len(s.queue) == cap(s.queue) {
		return Snapshot{}, ErrQueueFull
	}
	ctx, cancel := context.WithCancel(s.ctx)
	e := &entry{snapshot: Snapshot{ID: id, Kind: kind, Title: title, SourceID: sourceID, State: "queued", CreatedAt: now, UpdatedAt: now}, ctx: ctx, cancel: cancel, done: make(chan struct{}), task: task, archive: archive}
	s.pruneLocked()
	s.items[id] = e
	s.queue = append(s.queue, e)
	s.notify()
	return e.copy(), nil
}

func (s *Scheduler) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (e *entry) copy() Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	result := e.snapshot
	if e.archive != nil {
		e.archive.snapshot(&result)
	}
	_, result.TitleEN, result.TitleKK = TitleLabels(result)
	result.PhaseRU, result.PhaseEN, result.PhaseKK = PhaseLabels(result.Phase)
	return result
}

func (e *entry) finishArchive() {
	if e.archive != nil {
		e.archive.snapshot(&e.snapshot)
		e.archive = nil
	}
}

func (s *Scheduler) work() {
	defer s.wg.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.wake:
		}
		s.mu.Lock()
		if len(s.queue) == 0 || s.ctx.Err() != nil {
			s.mu.Unlock()
			continue
		}
		e := s.queue[0]
		s.queue = slices.Delete(s.queue, 0, 1)
		if len(s.queue) > 0 {
			s.notify()
		}
		s.mu.Unlock()
		s.run(e)
	}
}

func (s *Scheduler) run(e *entry) {
	defer e.doneOnce.Do(func() { close(e.done) })
	defer e.cancel()
	e.mu.Lock()
	if e.snapshot.State == "cancelled" {
		e.mu.Unlock()
		return
	}
	e.started = true
	if e.snapshot.State != "paused" {
		e.snapshot.State = "running"
	}
	e.snapshot.UpdatedAt = time.Now().UnixMilli()
	e.mu.Unlock()
	p := &Progress{e: e}
	err := p.Checkpoint()
	if err == nil {
		func() {
			defer func() {
				if v := recover(); v != nil {
					err = fmt.Errorf("ошибка фоновой задачи: %v", v)
				}
			}()
			err = e.task(e.ctx, p)
		}()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.snapshot.UpdatedAt = time.Now().UnixMilli()
	e.finishArchive()
	switch {
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		e.snapshot.State = "cancelled"
	case err != nil:
		e.snapshot.State = "failed"
		e.snapshot.Error = err.Error()
	default:
		e.snapshot.State = "completed"
	}
}

// List возвращает ограниченную историю, начиная с наиболее поздней задачи.
func (s *Scheduler) List() []Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Snapshot, 0, len(s.items))
	for _, e := range s.items {
		out = append(out, e.copy())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

// Get получает текущее состояние по идентификатору.
func (s *Scheduler) Get(id string) (Snapshot, error) {
	s.mu.RLock()
	e := s.items[id]
	s.mu.RUnlock()
	if e == nil {
		return Snapshot{}, errors.New("задача не найдена")
	}
	return e.copy(), nil
}

// Control изменяет состояние задачи без ожидания завершения текущего ввода-вывода.
func (s *Scheduler) Control(id, action string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.items[id]
	if e == nil {
		return errors.New("задача не найдена")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	switch e.snapshot.State {
	case "completed", "cancelled", "failed":
		return nil
	}
	switch action {
	case "cancel":
		e.cancel()
		if !e.started {
			if i := slices.Index(s.queue, e); i >= 0 {
				s.queue = slices.Delete(s.queue, i, i+1)
			}
			e.snapshot.State = "cancelled"
			e.finishArchive()
			e.doneOnce.Do(func() { close(e.done) })
			e.snapshot.Message, e.snapshot.MessageEN, e.snapshot.MessageKK = "Задание отменено до запуска", "Task cancelled before starting", "Тапсырма басталмай тұрып тоқтатылды"
		} else {
			e.snapshot.Message, e.snapshot.MessageEN, e.snapshot.MessageKK = "Остановка после текущей операции", "Stopping after the current operation", "Ағымдағы әрекеттен кейін тоқтатылады"
		}
	case "pause":
		if e.resume == nil {
			e.resume = make(chan struct{})
			e.snapshot.State = "paused"
		}
	case "resume":
		if e.resume != nil {
			close(e.resume)
			e.resume = nil
			e.snapshot.State = "queued"
			if e.started {
				e.snapshot.State = "running"
			}
		}
	default:
		return errors.New("неизвестная операция")
	}
	e.snapshot.UpdatedAt = time.Now().UnixMilli()
	return nil
}

// Wait ожидает конечного состояния, сохраняя отмену вызывающей стороны.
func (s *Scheduler) Wait(ctx context.Context, id string) (Snapshot, error) {
	s.mu.RLock()
	e := s.items[id]
	s.mu.RUnlock()
	if e == nil {
		return Snapshot{}, errors.New("задача не найдена")
	}
	select {
	case <-ctx.Done():
		return e.copy(), ctx.Err()
	case <-e.done:
		return e.copy(), nil
	}
}

// Close отменяет работы и ждёт освобождения ресурсов исполнителей.
func (s *Scheduler) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.cancel()
	s.wg.Wait()
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, e := range s.items {
		e.mu.Lock()
		if e.snapshot.State == "queued" || e.snapshot.State == "paused" || e.snapshot.State == "running" {
			e.snapshot.State = "cancelled"
			e.finishArchive()
			e.doneOnce.Do(func() { close(e.done) })
		}
		e.mu.Unlock()
	}
}

func (s *Scheduler) pruneLocked() {
	if len(s.items) < 512 {
		return
	}
	var oldest string
	var stamp int64
	for id, e := range s.items {
		x := e.copy()
		if x.State == "completed" || x.State == "cancelled" || x.State == "failed" {
			if oldest == "" || x.CreatedAt < stamp {
				oldest = id
				stamp = x.CreatedAt
			}
		}
	}
	if oldest != "" {
		delete(s.items, oldest)
	}
}
