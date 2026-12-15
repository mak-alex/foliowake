package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/skip2/go-qrcode"
	"libreshelf/catalog"
	"libreshelf/mobilehost"
	"libreshelf/service"
)

const launcherLimit = 12

type desktopLauncher struct {
	ctx      context.Context
	app      *service.App
	main     *mygo.Window
	panel    *mygo.Window
	tray     *mygo.Tray
	openBook *mygo.Event[string]
	bookURL  func(string) (string, error)
	shortcut string
	quitting bool
	language string

	query   string
	results []catalog.Record
	covers  map[string]*ui.Bitmap
	chosen  int
	input   ui.Handle
	list    ui.ListState
	pending bool
	cancel  context.CancelFunc
	message string
	qr      *ui.Bitmap
	qrTitle string
}

func setupDesktopLauncher(ctx context.Context, app *service.App, main *mygo.Window, bookURL func(string) (string, error)) {
	l := &desktopLauncher{
		ctx: ctx, app: app, main: main, bookURL: bookURL,
		openBook: mygo.NewEvent[string]("launcher-open-book"),
		language: launcherLanguage(app.Config().Appearance.Language, mygo.App.PreferredLanguages()),
	}
	for _, shortcut := range []string{"Alt+Shift+Space", "CmdOrCtrl+Alt+Shift+Space"} {
		if err := mygo.GlobalShortcut.Register(shortcut, l.toggle); err == nil {
			l.shortcut = shortcut
			break
		} else {
			log.Printf("Быстрый поиск · %s: %v", shortcut, err)
		}
	}
	tray, err := mygo.NewTray(mygo.TrayOptions{ID: "libreshelf", Icon: launcherTrayIcon(), IconIsTemplate: runtime.GOOS == "darwin", ToolTip: "Foliowake", Menu: l.menu()})
	if err != nil {
		log.Printf("Значок Foliowake: %v", err)
	}
	l.tray = tray
	main.OnBlur(l.refreshLanguage)

	main.OnClose(func(event *mygo.CloseEvent) {
		if l.tray != nil && !l.quitting {
			event.PreventDefault()
			main.Hide()
		}
	})
	main.OnClosed(func() {
		if !l.quitting {
			mygo.App.Quit()
		}
	})
	mygo.App.OnActivate(func(visible bool) {
		if !visible && !l.quitting {
			l.showMain()
		}
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		l.quitting = true
		l.cancelSearch()
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		if l.shortcut != "" {
			mygo.GlobalShortcut.Unregister(l.shortcut)
		}
		if l.tray != nil {
			l.tray.Destroy()
		}
	})
}

func launcherLanguage(preference string, preferred []string) string {
	switch preference {
	case "en", "ru", "kk":
		return preference
	}
	if match := i18n.Match(preferred, []string{"ru", "en", "kk"}); match != "" {
		return match
	}
	return "ru"
}

func (l *desktopLauncher) menu() *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: l.tr("Открыть библиотеку", "Open library", "Кітапхананы ашу"), Click: func(*mygo.MenuItem, *mygo.Window) { l.showMain() }},
		{Label: l.tr("Быстрый поиск", "Quick search", "Жылдам іздеу"), Accelerator: l.shortcut, Click: func(*mygo.MenuItem, *mygo.Window) { l.show() }},
		mygo.Separator(),
		{Label: l.tr("Выйти из Foliowake", "Quit Foliowake", "Foliowake қолданбасынан шығу"), Role: mygo.RoleQuit},
	})
}

func (l *desktopLauncher) refreshLanguage() {
	language := launcherLanguage(l.app.Config().Appearance.Language, mygo.App.PreferredLanguages())
	if language == l.language {
		return
	}
	l.language = language
	if l.tray != nil {
		l.tray.SetMenu(l.menu())
	}
	if l.panel != nil {
		l.panel.SetTitle(l.tr("Быстрый поиск", "Quick search", "Жылдам іздеу"))
	}
}

func (l *desktopLauncher) showMain() {
	l.main.Show()
	l.main.Focus()
}

func (l *desktopLauncher) show() {
	if l.quitting {
		return
	}
	l.refreshLanguage()
	if l.panel == nil {
		l.panel = mygo.NewWindow(mygo.WindowOptions{
			Title: l.tr("Быстрый поиск", "Quick search", "Жылдам іздеу"), Panel: true, Hidden: true,
			Frameless: true, CornerRadius: 16, DisableResize: true,
			Width: 640, Height: 408, Content: ui.View(l.view),
		})
		l.panel.OnClose(func(event *mygo.CloseEvent) {
			if !l.quitting {
				event.PreventDefault()
				l.hide()
			}
		})
		l.panel.OnBlur(l.hide)
	}
	if l.panel.IsVisible() {
		l.panel.Focus()
		return
	}
	l.query, l.message, l.qrTitle = "", "", ""
	l.results, l.covers, l.qr, l.pending, l.chosen = nil, nil, nil, false, 0
	display := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
	w, h := l.panel.Size()
	l.panel.SetPosition(display.WorkArea.X+max(0, (display.WorkArea.Width-w)/2), display.WorkArea.Y+max(0, (display.WorkArea.Height-h)/3))
	l.panel.Show()
	l.input.Focus()
}

func (l *desktopLauncher) hide() {
	l.cancelSearch()
	if l.panel.IsVisible() {
		l.panel.Hide()
	}
}

func (l *desktopLauncher) toggle() {
	if l.panel != nil && l.panel.IsVisible() {
		l.hide()
	} else {
		l.show()
	}
}

func (l *desktopLauncher) cancelSearch() {
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
}

func (l *desktopLauncher) search() {
	l.cancelSearch()
	l.results, l.covers, l.chosen, l.message = nil, nil, 0, ""
	query := strings.TrimSpace(l.query)
	l.pending = query != ""
	if !l.pending {
		return
	}
	ctx, cancel := context.WithCancel(l.ctx)
	l.cancel = cancel
	go func() {
		if !waitLauncher(ctx, 160*time.Millisecond) {
			return
		}
		l.app.MarkArchiveActivity()
		books, err := searchLauncherBooks(ctx, l.app, query)
		l.panel.Update(func() {
			if ctx.Err() != nil {
				return
			}
			l.pending = false
			if err != nil {
				l.message = l.tr("Не удалось выполнить поиск", "Search failed", "Іздеу мүмкін болмады")
				return
			}
			l.results = books
			l.covers = make(map[string]*ui.Bitmap, len(books))
		})
		if err == nil {
			l.loadCovers(ctx, books)
		}
	}()
}

func waitLauncher(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func searchLauncherBooks(ctx context.Context, app *service.App, query string) ([]catalog.Record, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	prefs := app.Config().Library
	filter := catalog.Query{Q: query, Languages: prefs.Languages, IncludeDeleted: prefs.ShowDeleted, Limit: launcherLimit}
	if !prefs.ShowMissing {
		filter.Availability = "present"
	}
	page, err := app.Catalog.Search(ctx, filter)
	return page.Items, err
}

func loadLauncherCover(ctx context.Context, app *service.App, id string) *ui.Bitmap {
	data, mime, err := app.Cover(ctx, id)
	if err != nil || mime == "image/svg+xml" || ctx.Err() != nil {
		return nil
	}
	bitmap, _ := ui.DecodeBitmap(data)
	return bitmap
}

func (l *desktopLauncher) loadCovers(ctx context.Context, books []catalog.Record) {
	// Повторная проверка даёт локальной очереди время подготовить видимые обложки.
	for pass := 0; pass < 2 && len(books) > 0; pass++ {
		if pass > 0 && !waitLauncher(ctx, 500*time.Millisecond) {
			return
		}
		var pending []catalog.Record
		for _, book := range books {
			if ctx.Err() != nil {
				return
			}
			if cover := loadLauncherCover(ctx, l.app, book.ID); cover != nil {
				l.panel.Update(func() {
					if ctx.Err() == nil {
						l.covers[book.ID] = cover
					}
				})
			} else {
				pending = append(pending, book)
			}
		}
		books = pending
	}
}

func (l *desktopLauncher) openSelection() {
	if l.chosen >= len(l.results) {
		return
	}
	if err := l.openBook.Emit(l.main, l.results[l.chosen].ID); err != nil {
		l.message = l.tr("Не удалось открыть книгу", "Could not open the book", "Кітапты ашу мүмкін болмады")
		return
	}
	l.hide()
	l.showMain()
}

func (l *desktopLauncher) shareSelection() {
	if l.chosen >= len(l.results) {
		return
	}
	book := l.results[l.chosen]
	link, err := l.bookURL(book.ID)
	if err != nil {
		if errors.Is(err, mobilehost.ErrServerNotRunning) {
			l.message = l.tr(mobilehost.ErrServerNotRunning.Error(), "Start the mobile server in Settings first.", "Алдымен Баптаулар бөлімінде мобильді серверді іске қосыңыз.")
		} else {
			l.message = l.tr("Не удалось подготовить ссылку на книгу", "Could not create the book link", "Кітап сілтемесін жасау мүмкін болмады")
		}
		return
	}
	qr, err := qrcode.New(link, qrcode.Medium)
	if err != nil {
		l.message = l.tr("Не удалось подготовить QR-код", "Could not create the QR code", "QR кодын жасау мүмкін болмады")
		return
	}
	l.qr, l.qrTitle, l.message = ui.NewBitmap(qr.Image(256)), book.Metadata.Title, ""
}

func launcherTrayIcon() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	ink := color.NRGBA{R: 72, G: 131, B: 255, A: 255}
	if runtime.GOOS == "darwin" {
		ink = color.NRGBA{A: 255}
	}
	paint := image.NewUniform(ink)
	for _, line := range []image.Rectangle{
		image.Rect(4, 7, 7, 25), image.Rect(25, 7, 28, 25),
		image.Rect(5, 6, 15, 9), image.Rect(17, 6, 27, 9),
		image.Rect(5, 23, 15, 26), image.Rect(17, 23, 27, 26), image.Rect(14, 8, 18, 27),
	} {
		draw.Draw(img, line, paint, image.Point{}, draw.Src)
	}
	var out bytes.Buffer
	_ = png.Encode(&out, img)
	return out.Bytes()
}
