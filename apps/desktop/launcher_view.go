package main

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (l *desktopLauncher) tr(ru, en, kk string) string {
	switch l.language {
	case "en":
		return en
	case "kk":
		return kk
	default:
		return ru
	}
}

func (l *desktopLauncher) view(c *ui.Context) {
	theme := c.Theme()
	c.Root().Background(theme.Background)
	c.OnShortcut(ui.Cmd, ui.KeyQ, mygo.App.Quit)
	if c.Shortcut(0, ui.KeyEscape) {
		switch {
		case l.qr != nil:
			l.qr = nil
		case l.query != "":
			l.query = ""
			l.search()
		default:
			l.hide()
		}
	}
	if l.qr != nil {
		l.viewQR(c)
		return
	}
	if c.Shortcut(0, ui.KeyDown) {
		l.choose(1)
	}
	if c.Shortcut(0, ui.KeyUp) {
		l.choose(-1)
	}
	label := l.tr("Название, автор или серия", "Title, author or series", "Атауы, авторы немесе сериясы")
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(10).Padding(14).Children(func() {
			ui.TextInputBase(c, &l.query).Bind(&l.input).AutoFocus().Grow(1).FontSize(21).
				Placeholder(label).Label(label).OnChange(l.search).OnSubmit(l.openSelection)
			ui.Button(c, l.tr("Закрыть", "Close", "Жабу")).OnClick(l.hide)
		})
		ui.Divider(c)
		l.list.Selected = &l.chosen
		l.list.Key = func(i int) any { return l.results[i].ID }
		l.list.Label = func(i int) string { return l.results[i].Metadata.Title }
		ui.List(c, &l.list, len(l.results), func(i int) { l.row(c, i) }).Grow(1).Padding(6).OnSubmit(l.openSelection).Children(func() {
			if len(l.results) == 0 {
				hint := l.tr("Введите название, автора или серию.", "Enter a title, author or series.", "Кітап атауын, авторын немесе сериясын енгізіңіз.")
				if l.pending {
					hint = l.tr("Ищем книги…", "Searching…", "Кітаптар ізделуде…")
				} else if strings.TrimSpace(l.query) != "" && l.message == "" {
					hint = l.tr("Книги не найдены", "No books found", "Кітаптар табылмады")
				}
				if l.message == "" {
					ui.Text(c, hint).TextColor(theme.TextMuted).Padding(12)
				}
			}
		})
		ui.Divider(c)
		if l.message != "" {
			ui.Text(c, l.message).TextColor(theme.Danger).MaxLines(2).Padding(7, 12)
		}
		ui.Row(c).AlignItems(ui.Center).Gap(8).Padding(8, 12).Children(func() {
			hint := l.tr("↑↓ Выбор · ↵ Открыть", "↑↓ Select · ↵ Open", "↑↓ Таңдау · ↵ Ашу")
			if shortcut := l.shortcut; shortcut != "" {
				if runtime.GOOS == "darwin" {
					shortcut = strings.NewReplacer("CmdOrCtrl+", "⌘", "Alt+", "⌥", "Shift+", "⇧", "Space", l.tr("Пробел", "Space", "Бос орын")).Replace(shortcut)
				}
				hint = shortcut + " · " + hint
			}
			ui.Text(c, hint).TextColor(theme.TextMuted).FontSize(12).SingleLine().Grow(1)
			ui.Button(c, l.tr("На телефон · QR", "To phone · QR", "Телефонға · QR")).Disabled(len(l.results) == 0).OnClick(l.shareSelection)
			ui.PrimaryButton(c, l.tr("Открыть", "Open", "Ашу")).Disabled(len(l.results) == 0).OnClick(l.openSelection)
		})
	})
}

func (l *desktopLauncher) choose(delta int) {
	if len(l.results) == 0 {
		return
	}
	l.chosen = max(0, min(l.chosen+delta, len(l.results)-1))
	l.list.ScrollIntoView(l.chosen)
}

func (l *desktopLauncher) row(c *ui.Context, i int) {
	record := l.results[i]
	theme := c.Theme()
	bg, title, subtitle := ui.Transparent, theme.Text, theme.TextMuted
	if i == l.chosen {
		bg, title, subtitle = theme.Accent, theme.AccentText, theme.AccentText.Alpha(.82)
	}
	ui.Row(c).Padding(5, 9).Gap(11).AlignItems(ui.Center).Radius(7).Background(bg).Children(func() {
		if cover := l.covers[record.ID]; cover != nil {
			ui.Image(c, cover).Size(28, 40).Fit(ui.Contain)
		} else {
			ui.Avatar(c, record.Metadata.Title, nil).Size(28, 40)
		}
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, record.Metadata.Title).TextColor(title).SingleLine()
			ui.Text(c, strings.Join(record.Metadata.Authors, ", ")).FontSize(12).TextColor(subtitle).SingleLine()
		})
		ui.Text(c, strings.ToUpper(record.Format)).FontSize(11).TextColor(subtitle)
	})
}

func (l *desktopLauncher) viewQR(c *ui.Context) {
	ui.Column(c).Fill().Padding(14).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, l.qrTitle).FontSize(18).SingleLine()
		ui.Image(c, l.qr.Pixelated()).Size(256, 256).Label(l.tr("QR-код ссылки на книгу", "QR code for the book link", "Кітап сілтемесінің QR коды"))
		ui.Text(c, l.tr("Подключите телефон к той же сети и отсканируйте код.", "Connect the phone to the same network and scan the code.", "Телефонды сол желіге қосып, кодты сканерлеңіз.")).MaxLines(2)
		ui.Button(c, l.tr("К результатам поиска", "Back to results", "Іздеу нәтижелеріне оралу")).OnClick(func() { l.qr = nil })
	})
}
