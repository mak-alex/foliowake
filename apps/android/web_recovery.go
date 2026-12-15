package main

import (
	"context"
	"log"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"libreshelf-android/internal/platformandroid"
)

func (a *mobileApp) newLibraryWindow() *mygo.Window {
	window := mygo.NewWindow(mygo.WindowOptions{URL: "about:blank", Frameless: true, Page: mygo.PageOptions{Untrusted: true, Autoplay: mygo.AutoplayAllow}})
	page := window.Page()
	window.OnClosed(func() { a.gateway.detach(page) })
	page.OnPageTitleUpdated(func(event *mygo.TitleEvent) { event.PreventDefault() })
	page.OnWillNavigate(a.navigate)
	page.OnRenderProcessGone(func(reason string) {
		window.Update(func() { a.recoverLibrary(window, reason) })
	})
	return window
}

func (a *mobileApp) recoverLibrary(window *mygo.Window, reason string) {
	if a.library != window || window.IsDestroyed() || a.session == nil {
		return
	}
	if reason != "crashed" && reason != "killed" {
		reason = "unknown"
	}
	log.Printf("Android WebView остановлен: %s", reason)
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 3*time.Second)
		defer cancel()
		_ = platformandroid.RecordRendererExit(ctx, reason)
	}()
	if a.scanner != nil {
		a.scanner.window.Destroy()
	}
	if a.setup != nil {
		a.setup.Destroy()
	}
	if time.Since(a.lastWebRecovery) >= 20*time.Second {
		a.reopenLibrary(window)
		return
	}
	var fallback *mygo.Window
	tr := a.nativeAndroidLanguage().tr
	fallback = mygo.NewWindow(mygo.WindowOptions{Title: "Foliowake", Content: ui.View(func(c *ui.Context) {
		ui.Column(c).Padding(20).Gap(12).Children(func() {
			ui.Text(c, tr("Экран библиотеки остановлен", "The library screen stopped", "Кітапхана экраны тоқтады")).Bold()
			ui.Text(c, tr("Откройте библиотеку снова. Книги и сохранённый прогресс на месте.",
				"Open the library again. Your books and saved reading progress are still on this device.",
				"Кітапхананы қайта ашыңыз. Кітаптарыңыз бен оқу барысы құрылғыда сақтаулы."))
			ui.PrimaryButton(c, tr("Открыть библиотеку", "Open library", "Кітапхананы ашу")).OnClick(func() { a.reopenLibrary(fallback) })
		})
	})})
	a.library, a.recoveryWindow = fallback, fallback
	a.gateway.attach(nil, a.session)
	fallback.OnClosed(func() {
		if a.library == fallback {
			a.gateway.detach(nil)
		}
	})
	fallback.Show()
	window.Destroy()
}

func (a *mobileApp) reopenLibrary(previous *mygo.Window) {
	if a.library != previous || previous.IsDestroyed() || a.session == nil {
		return
	}
	a.lastWebRecovery = time.Now()
	a.library, a.recoveryWindow = a.newLibraryWindow(), nil
	page := a.library.Page()
	a.gateway.attach(page, a.session)
	// После сбоя открывается библиотека, чтобы не загружать повторно потерянную страницу.
	if err := page.LoadURL(a.session.appOrigin() + "/"); err != nil {
		log.Printf("Не удалось восстановить экран библиотеки: %v", err)
	}
	previous.Destroy()
	a.drainReceivedBooks()
}
