package jobs_test

import (
	"context"
	"errors"
	"libreshelf/jobs"
	"sync/atomic"
	"testing"
	"time"
)

func TestLocalizedProgressPreservesRawMessages(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	s := jobs.New(ctx, 1, 2)
	defer s.Close()
	ready, proceed := make(chan struct{}), make(chan struct{})
	job, err := s.Submit("scan", "Индексация · Қазақша · folder", "", func(ctx context.Context, progress *jobs.Progress) error {
		progress.ReportLocalized("catalog", 1, 2, "Чтение каталога", "Reading the catalog", "Каталогты оқу")
		close(ready)
		select {
		case <-proceed:
		case <-ctx.Done():
			return ctx.Err()
		}
		progress.Report("presence", 2, 2, "Каталог сақталды.zip")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	current, err := s.Get(job.ID)
	if err != nil || current.Title != "Индексация · Қазақша · folder" || current.TitleEN != "Indexing · Қазақша · folder" || current.TitleKK != "Индекстеу · Қазақша · folder" || current.Phase != "catalog" || current.PhaseEN != "Catalog" || current.Message != "Чтение каталога" || current.MessageKK != "Каталогты оқу" {
		t.Fatalf("localized snapshot: %+v, %v", current, err)
	}
	close(proceed)
	final, err := s.Wait(ctx, job.ID)
	if err != nil || final.State != "completed" || final.Message != "Каталог сақталды.zip" || final.MessageEN != "" || final.MessageKK != "" || final.Phase != "presence" || final.PhaseEN != "Checking file availability" {
		t.Fatalf("raw progress must clear previous translations: %+v, %v", final, err)
	}
	custom := jobs.Snapshot{Kind: "custom", Title: "Индексация · custom"}
	if ru, en, kk := jobs.TitleLabels(custom); ru != custom.Title || en != custom.Title || kk != custom.Title {
		t.Fatalf("custom title changed: %q %q %q", ru, en, kk)
	}
	localStarted := make(chan struct{})
	active, err := s.Submit("scan", "Индексация", "", func(ctx context.Context, progress *jobs.Progress) error {
		progress.ReportLocalized("catalog", 0, 1, "Чтение каталога", "Reading the catalog", "Каталогты оқу")
		close(localStarted)
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-localStarted:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := s.Control(active.ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	cancelled, err := s.Wait(ctx, active.ID)
	if err != nil || cancelled.State != "cancelled" || cancelled.Message != "Остановка после текущей операции" || cancelled.MessageEN != "Stopping after the current operation" || cancelled.MessageKK != "Ағымдағы әрекеттен кейін тоқтатылады" {
		t.Fatalf("cancelled localized progress: %+v, %v", cancelled, err)
	}
}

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
	if snapshot.Message != "Задание отменено до запуска" || snapshot.MessageEN != "Task cancelled before starting" || snapshot.MessageKK != "Тапсырма басталмай тұрып тоқтатылды" {
		t.Fatalf("queued cancellation messages: %+v", snapshot)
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
