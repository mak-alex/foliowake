// Package tui предоставляет терминальный клиент общего прикладного ядра LibreShelf.
package tui

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/gdamore/tcell/v2"

	"libreshelf/internal/releaseupdate"
	"libreshelf/service"
)

// Run создаёт терминальный экран и при отмене контекста сохраняет позицию перед выходом.
func Run(ctx context.Context, app *service.App) error {
	_, err := RunWithUpdate(ctx, app, nil, nil)
	return err
}

// RunWithUpdate возвращает подтверждённый выпуск после штатного закрытия экрана.
func RunWithUpdate(ctx context.Context, app *service.App, portableTarget func() (string, error), translate func(preference, ru, en, kk string) string) (*UpdateSelection, error) {
	screen, err := tcell.NewScreen()
	if err != nil {
		return nil, err
	}
	updates := &updateFlow{check: releaseupdate.Check, portableTarget: portableTarget, translate: translate}
	if err := runScreen(ctx, app, screen, true, updates); err != nil {
		return nil, err
	}
	return updates.selected, nil
}

// RunScreen инициализирует переданный экран и гарантированно завершает его при выходе.
func RunScreen(ctx context.Context, app *service.App, screen tcell.Screen) error {
	return runScreen(ctx, app, screen, false, &updateFlow{check: releaseupdate.Check})
}

func runScreen(ctx context.Context, app *service.App, screen tcell.Screen, saveOnCancel bool, updates *updateFlow) error {
	if app == nil || screen == nil {
		return errors.New("приложение и экран обязательны")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := screen.Init(); err != nil {
		return err
	}
	screen.EnablePaste()
	screen.EnableMouse(tcell.MouseButtonEvents)
	life, cancelLife := context.WithCancel(context.Background())
	workCtx, cancelWork := context.WithCancel(ctx)
	m := newModel(app, screen, workCtx, cancelWork)
	m.updates = updates
	m.cfg.Appearance.Language = app.Config().Appearance.Language
	events := make(chan tcell.Event, 64)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			event := screen.PollEvent()
			if event == nil {
				return
			}
			select {
			case events <- event:
			case <-life.Done():
				return
			}
		}
	}()
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				var task work
				select {
				case task = <-m.priority:
				default:
					select {
					case task = <-m.priority:
					case task = <-m.tasks:
					case <-life.Done():
						return
					}
				}
				var value any
				err := task.ctx.Err()
				if err == nil {
					value, err = task.run(task.ctx)
				}
				result := completion{task: task, value: value, err: err}
				select {
				case m.results <- result:
				case <-life.Done():
					task.cancel()
					return
				}
			}
		}()
	}
	defer func() {
		cancelWork()
		cancelLife()
		screen.Fini()
		wg.Wait()
		for _, cancel := range m.cancels {
			cancel()
		}
	}()
	m.bootstrap()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	m.render()
	done := ctx.Done()
	for {
		select {
		case <-done:
			if !saveOnCancel {
				return ctx.Err()
			}
			done = nil
			if !m.quitting {
				m.startQuit()
			}
		case event := <-events:
			switch e := event.(type) {
			case *tcell.EventKey:
				m.key(e)
			case *tcell.EventResize:
				screen.Sync()
				m.resize()
			case *tcell.EventPaste:
				if e.Start() {
					m.paste = []rune{}
				} else {
					m.applyPaste()
					m.paste = nil
				}
			case *tcell.EventMouse:
				m.mouse(e)
			}
		case result := <-m.results:
			result.task.cancel()
			if m.epochs[result.task.name] == result.task.epoch {
				delete(m.pending, result.task.name)
				delete(m.cancels, result.task.name)
				if result.task.done != nil {
					result.task.done(m, result.value, result.err)
				}
				m.dirty = true
			}
		case now := <-ticker.C:
			m.tick(now)
		}
		if m.finished {
			return m.exitError
		}
		if m.dirty {
			m.render()
			m.dirty = false
		}
	}
}

type work struct {
	name   string
	epoch  uint64
	ctx    context.Context
	cancel context.CancelFunc
	run    func(context.Context) (any, error)
	done   func(*model, any, error)
}
type completion struct {
	task  work
	value any
	err   error
}

// enqueue заменяет устаревшую читающую операцию; число исполнителей и очередь ограничены.
func (m *model) enqueue(name string, run func(context.Context) (any, error), done func(*model, any, error)) bool {
	if m.quitting {
		return false
	}
	if cancel := m.cancels[name]; cancel != nil {
		cancel()
	}
	ctx, cancel := context.WithCancel(m.workCtx)
	epoch := m.epochs[name] + 1
	task := work{name: name, epoch: epoch, ctx: ctx, cancel: cancel, run: run, done: done}
	select {
	case m.tasks <- task:
		m.epochs[name] = epoch
		m.pending[name] = true
		m.cancels[name] = cancel
		m.dirty = true
		return true
	default:
		cancel()
		m.toast(m.tr("Очередь занята; повторите действие", "The queue is busy; retry the action", "Кезек бос емес; әрекетті қайталаңыз"), true)
		return false
	}
}

func (m *model) mutate(run func(context.Context) (any, error), done func(*model, any, error)) {
	if m.pending["mutation"] {
		m.toast(m.tr("Предыдущее изменение ещё сохраняется", "The previous change is still being saved", "Алдыңғы өзгеріс әлі сақталып жатыр"), false)
		return
	}
	m.enqueue("mutation", run, done)
}

func (m *model) quit() {
	if m.quitting {
		return
	}
	if m.dialog != nil {
		m.confirm(m.tr("Завершить работу?", "Exit Foliowake?", "Foliowake қолданбасын жабу керек пе?"), m.tr("Несохранённое содержимое формы будет потеряно.", "Unsaved form contents will be lost.", "Нысанның сақталмаған мазмұны жоғалады."), func() { m.dialog = nil; m.startQuit() })
		return
	}
	if m.settingsDirty {
		m.confirm(m.tr("Завершить без сохранения настроек?", "Exit without saving settings?", "Баптауларды сақтамай шығу керек пе?"), m.tr("Ctrl+S сохраняет изменения настроек.", "Ctrl+S saves the settings changes.", "Ctrl+S баптаулардағы өзгерістерді сақтайды."), m.startQuit)
		return
	}
	m.startQuit()
}
func (m *model) startQuit() {
	m.quitting = true
	m.cancelWork()
	m.toast(m.tr("Сохранение позиции и завершение…", "Saving position and exiting…", "Оқу орны сақталып, қолданба жабылуда…"), false)
	if m.session.ID == "" || !m.cfg.Reader.RememberPosition || !m.positionDirty {
		m.finished = true
		return
	}
	position := m.restore
	bookID := m.session.BookID
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	epoch := m.epochs["final"] + 1
	m.epochs["final"] = epoch
	m.pending["final"] = true
	m.priority <- work{name: "final", epoch: epoch, ctx: ctx, cancel: cancel, run: func(ctx context.Context) (any, error) {
		return m.app.Catalog.PatchState(ctx, bookID, statePosition(position))
	}, done: func(m *model, _ any, err error) { m.exitError = err; m.finished = true }}
}
