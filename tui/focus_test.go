package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestBackwardTabKeepsKeyboardNavigationInThePreviousPane(t *testing.T) {
	app, _ := newApp(t)
	s, done, _ := runObserved(t, app, 150, 30)
	waitFrame(t, s, "Тестовая книга")
	s.key(tcell.KeyBacktab)
	s.key(tcell.KeyDown)
	s.key(tcell.KeyEnter)
	waitFrame(t, s, "Читаемая строка 0.")
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestNarrowReaderKeepsFocusOnVisibleText(t *testing.T) {
	app, _ := newApp(t)
	s := newObserved(150, 30)
	type layout struct {
		width int
		main  tcell.Color
		toc   tcell.Color
	}
	layouts := make(chan layout, 16)
	s.capture = func(cells []tcell.SimCell, w, _ int, frame string) {
		if !strings.Contains(frame, "Читаемая строка 0.") {
			return
		}
		x := 2
		if w >= 140 {
			x = 29
		}
		main, _, _ := cells[5*w+x].Style.Decompose()
		toc, _, _ := cells[5*w+1].Style.Decompose()
		select {
		case layouts <- layout{w, main, toc}:
		default:
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- RunScreen(ctx, app, s) }()
	waitFrame(t, s, "Тестовая книга")
	s.key(tcell.KeyEnter)
	next := func() layout {
		t.Helper()
		select {
		case layout := <-layouts:
			return layout
		case <-time.After(3 * time.Second):
			t.Fatal("экран ридера не обновился")
			return layout{}
		}
	}
	active := next().main
	s.key(tcell.KeyTab)
	for next().toc != active {
	}
	s.SetSize(100, 30)
	if err := s.PostEvent(tcell.NewEventResize(100, 30)); err != nil {
		t.Fatal(err)
	}
	for {
		frame := next()
		if frame.width >= 140 {
			continue
		}
		if frame.main != active {
			t.Fatal("фокус остался в скрытом оглавлении")
		}
		break
	}
	s.key(tcell.KeyCtrlQ)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
}
