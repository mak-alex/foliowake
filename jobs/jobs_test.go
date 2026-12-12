package jobs_test

import (
	"context"
	"errors"
	"libreshelf/jobs"
	"sync/atomic"
	"testing"
	"time"
)

// Проверка отмены ожидающей задачи важна при занятом исполнителе и заполненной очереди.
func TestQueuedCancellationDoesNotWaitForWorker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	s := jobs.New(ctx, 1, 1)
	defer s.Close()
	started := make(chan struct{})
	active, err := s.Submit("scan", "Занятый исполнитель", "", func(ctx context.Context, p *jobs.Progress) error { close(started); <-ctx.Done(); return ctx.Err() })
	if err != nil {
		t.Fatal(err)
	}
	<-started
	var called atomic.Bool
	queued, err := s.Submit("scan", "Отменяемая задача", "", func(context.Context, *jobs.Progress) error { called.Store(true); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Submit("scan", "Переполнение", "", func(context.Context, *jobs.Progress) error { return nil }); err == nil {
		t.Fatal("очередь должна быть ограничена")
	}
	if err = s.Control(queued.ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	wait, c := context.WithTimeout(ctx, 100*time.Millisecond)
	defer c()
	snapshot, err := s.Wait(wait, queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.State != "cancelled" {
		t.Fatalf("неожиданное состояние: %s", snapshot.State)
	}
	replacement, err := s.Submit("scan", "Замена отменённой работы", "", func(context.Context, *jobs.Progress) error { return nil })
	if err != nil {
		t.Fatalf("отмена не освободила место в очереди: %v", err)
	}
	_ = s.Control(active.ID, "cancel")
	if done, err := s.Wait(ctx, replacement.ID); err != nil || done.State != "completed" {
		t.Fatalf("новая работа не выполнена: %+v, %v", done, err)
	}
	s.Close()
	if called.Load() {
		t.Fatal("отменённая ожидающая работа была выполнена")
	}
	if _, err = s.Submit("scan", "После закрытия", "", func(context.Context, *jobs.Progress) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("закрытый планировщик принял задачу: %v", err)
	}
}

// Кооперативная пауза сохраняет ограниченность исполнителей и не теряет отмену.
func TestPauseResumeAndFailureIsolation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	s := jobs.New(ctx, 1, 4)
	defer s.Close()
	gate := make(chan struct{})
	started := make(chan struct{})
	passed := make(chan struct{})
	j, err := s.Submit("test", "Пауза", "", func(ctx context.Context, p *jobs.Progress) error {
		close(started)
		<-gate
		if err := p.Checkpoint(); err != nil {
			return err
		}
		close(passed)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if err = s.Control(j.ID, "pause"); err != nil {
		t.Fatal(err)
	}
	close(gate)
	select {
	case <-passed:
		t.Fatal("пауза не остановила контрольную точку")
	case <-time.After(20 * time.Millisecond):
	}
	if err = s.Control(j.ID, "resume"); err != nil {
		t.Fatal(err)
	}
	done, err := s.Wait(ctx, j.ID)
	if err != nil || done.State != "completed" {
		t.Fatalf("продолжение: %+v %v", done, err)
	}
	failed, err := s.Submit("test", "Паника", "", func(context.Context, *jobs.Progress) error { panic("тестовый сбой") })
	if err != nil {
		t.Fatal(err)
	}
	done, err = s.Wait(ctx, failed.ID)
	if err != nil || done.State != "failed" || done.Error == "" {
		t.Fatalf("изоляция сбоя: %+v %v", done, err)
	}
	next, err := s.Submit("test", "Следующая работа", "", func(context.Context, *jobs.Progress) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	done, err = s.Wait(ctx, next.ID)
	if err != nil || done.State != "completed" {
		t.Fatalf("исполнитель не восстановился: %+v %v", done, err)
	}
}
