package jobs

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

type archiveGate struct {
	workers         int
	foregroundUntil func() time.Time
	mu              sync.Mutex
	active          int
	waiting         []*bool
	changed         chan struct{}
}

// SubmitArchives задаёт предел работы архивных полос и необязательный срок активности интерфейса.
func (s *Scheduler) SubmitArchives(kind, title, sourceID string, workers int, foregroundUntil func() time.Time, task Task) (Snapshot, error) {
	if workers < 1 || workers > 3 || (foregroundUntil != nil && workers != 3) {
		return Snapshot{}, errors.New("недопустимый предел архивной задачи")
	}
	gate := &archiveGate{workers: workers, foregroundUntil: foregroundUntil, changed: make(chan struct{})}
	return s.submit(kind, title, sourceID, task, gate)
}

// RunUnit ждёт разрешения на чтение одной книги, не останавливая уже начатое чтение при смене лимита.
func (p *Progress) RunUnit(ctx context.Context, run func() error) error {
	if err := p.CheckpointContext(ctx); err != nil {
		return err
	}
	p.e.mu.Lock()
	gate := p.e.archive
	p.e.mu.Unlock()
	if gate == nil {
		return run()
	}
	for {
		if err := gate.acquire(ctx); err != nil {
			return err
		}
		p.e.mu.Lock()
		paused := p.e.resume != nil
		p.e.mu.Unlock()
		if !paused {
			defer gate.release()
			if err := ctx.Err(); err != nil {
				return err
			}
			return run()
		}
		gate.release()
		if err := p.CheckpointContext(ctx); err != nil {
			return err
		}
	}
}

func (g *archiveGate) limit() (int, time.Time) {
	if g.foregroundUntil != nil {
		until := g.foregroundUntil()
		if time.Now().Before(until) {
			return 2, until
		}
	}
	return g.workers, time.Time{}
}

func (g *archiveGate) snapshot(out *Snapshot) {
	g.mu.Lock()
	defer g.mu.Unlock()
	out.ArchiveWorkers, _ = g.limit()
	out.ArchiveWorkersActive = g.active
	out.AdaptiveArchiveWorkers = g.foregroundUntil != nil
}

func (g *archiveGate) acquire(ctx context.Context) error {
	g.mu.Lock()
	if err := ctx.Err(); err != nil {
		g.mu.Unlock()
		return err
	}
	if limit, _ := g.limit(); len(g.waiting) == 0 && g.active < limit {
		g.active++
		g.mu.Unlock()
		return nil
	}
	// Очерёдность ожидания защищает остальные архивы от повторного захвата освобождённого слота.
	ticket := new(bool)
	g.waiting = append(g.waiting, ticket)
	for {
		if err := ctx.Err(); err != nil {
			index := slices.Index(g.waiting, ticket)
			g.waiting = slices.Delete(g.waiting, index, index+1)
			g.wake()
			g.mu.Unlock()
			return err
		}
		limit, until := g.limit()
		first := g.waiting[0] == ticket
		if first && g.active < limit {
			g.waiting = slices.Delete(g.waiting, 0, 1)
			g.active++
			g.wake()
			g.mu.Unlock()
			return nil
		}
		changed := g.changed
		if !first || g.active >= g.workers {
			until = time.Time{}
		}
		g.mu.Unlock()
		waitArchive(ctx, changed, until)
		g.mu.Lock()
	}
}

func waitArchive(ctx context.Context, changed <-chan struct{}, until time.Time) {
	var elapsed <-chan time.Time
	if !until.IsZero() {
		timer := time.NewTimer(time.Until(until))
		defer timer.Stop()
		elapsed = timer.C
	}
	select {
	case <-ctx.Done():
	case <-changed:
	case <-elapsed:
	}
}

func (g *archiveGate) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.active--
	g.wake()
}

func (g *archiveGate) wake() {
	if len(g.waiting) > 0 {
		close(g.changed)
		g.changed = make(chan struct{})
	}
}
