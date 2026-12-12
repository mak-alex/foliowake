package jobs_test

import (
	"context"
	"libreshelf/jobs"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdaptiveArchiveAdmissionLowersAndRestoresLimitBetweenBooks(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	scheduler := jobs.New(ctx, 1, 2)
	defer scheduler.Close()
	var foreground atomic.Pointer[time.Time]
	until := func() time.Time {
		if value := foreground.Load(); value != nil {
			return *value
		}
		return time.Time{}
	}
	type work struct{ lane, book int }
	started := make(chan work, 12)
	permits := []chan struct{}{make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{}, 1)}
	job, err := scheduler.SubmitArchives("enrich", "archives", "", 3, until, func(ctx context.Context, p *jobs.Progress) error {
		var lanes sync.WaitGroup
		for lane, permit := range permits {
			lanes.Go(func() {
				for book := range 2 {
					if err := p.RunUnit(ctx, func() error {
						started <- work{lane, book}
						select {
						case <-permit:
							return nil
						case <-ctx.Done():
							return ctx.Err()
						}
					}); err != nil {
						return
					}
				}
			})
		}
		lanes.Wait()
		return ctx.Err()
	})
	if err != nil || !job.AdaptiveArchiveWorkers || job.ArchiveWorkers != 3 {
		t.Fatalf("начальный снимок: %+v, %v", job, err)
	}
	next := func() work {
		t.Helper()
		select {
		case item := <-started:
			return item
		case <-ctx.Done():
			t.Fatal("книга не допущена к обработке")
			return work{}
		}
	}
	snapshot := func(limit, active int) {
		t.Helper()
		state, err := scheduler.Get(job.ID)
		if err != nil || state.ArchiveWorkers != limit || state.ArchiveWorkersActive != active {
			t.Fatalf("лимит %d и активные %d: %+v, %v", limit, active, state, err)
		}
	}
	seen := map[int]bool{}
	for range 3 {
		item := next()
		if item.book != 0 || seen[item.lane] {
			t.Fatalf("полоса начала следующую книгу раньше первой: %+v", item)
		}
		seen[item.lane] = true
	}
	snapshot(3, 3)
	expires := time.Now().Add(time.Second)
	foreground.Store(&expires)
	snapshot(2, 3)
	permits[0] <- struct{}{}
	select {
	case item := <-started:
		t.Fatalf("при двух активных допущена книга: %+v", item)
	case <-time.After(80 * time.Millisecond):
	}
	snapshot(2, 2)
	permits[1] <- struct{}{}
	if item := next(); item != (work{0, 1}) {
		t.Fatalf("первый ожидающий архив не получил слот: %+v", item)
	}
	snapshot(2, 2)
	if item := next(); item != (work{1, 1}) {
		t.Fatalf("по истечении активности другой архив не получил слот: %+v", item)
	}
	snapshot(3, 3)
	if err := scheduler.Control(job.ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	done, err := scheduler.Wait(ctx, job.ID)
	if err != nil || done.State != "cancelled" || done.ArchiveWorkersActive != 0 {
		t.Fatalf("после отмены: %+v, %v", done, err)
	}
}
