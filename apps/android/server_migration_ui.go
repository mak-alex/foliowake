package main

import (
	"context"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (a *mobileApp) showServerMigration() {
	if a.setup != nil || a.session == nil || a.last.origin == nil || a.connecting || a.switching || a.deviceConnecting || a.importing {
		return
	}
	previous := a.session
	address := ""
	a.message = ""
	var window *mygo.Window
	migrate := func() {
		if a.connecting || a.switching || a.importing || a.session != previous || a.setup != window {
			return
		}
		a.message, a.connecting = "Проверяем прежний профиль по новому адресу…", true
		candidate := address
		ctx, cancel := context.WithCancel(a.ctx)
		off := window.OnClosed(cancel)
		go func() {
			defer cancel()
			defer off()
			next, err := prepareServerMigration(ctx, a.ctx, a.client, previous.pair, candidate)
			mygo.RunOnMain(func() {
				if a.setup != window || a.session != previous || ctx.Err() != nil {
					if next != nil {
						next.close()
					}
					return
				}
				if err != nil {
					window.Update(func() { a.message, a.connecting = err.Error(), false })
					return
				}
				if a.importing {
					next.close()
					window.Update(func() {
						a.message, a.connecting = "Дождитесь завершения импорта книг.", false
					})
					return
				}
				a.message, a.switching = "Открываем библиотеку…", true
				window.Update(func() {})
				go a.switchLibrary(window, previous, next)
			})
		}()
	}
	window = mygo.NewWindow(mygo.WindowOptions{Title: "Сменить адрес сервера", Hidden: true, Content: ui.View(func(c *ui.Context) {
		theme := c.Theme()
		c.Root().Background(theme.Background)
		ui.Column(c).Fill().Padding(16).Gap(14).Children(func() {
			ui.Text(c, "Укажите новый адрес той же библиотеки после её переноса. Книги на устройстве и очередь синхронизации сохранятся.").TextColor(theme.TextMuted)
			ui.Field(c, "Новый HTTPS-адрес", func() {
				ui.TextInput(c, &address).FillWidth().Placeholder("https://").Disabled(a.connecting).
					Keyboard(ui.KeyboardURL).Capitalize(ui.CapitalizeNone).Autocorrect(false).ReturnKey(ui.ReturnGo).OnSubmit(migrate)
			})
			if a.message != "" {
				ui.Text(c, a.message)
			}
			ui.PrimaryButton(c, "Перенести подключение").Disabled(a.connecting).OnClick(migrate)
		})
	})})
	a.setup = window
	window.OnClosed(func() {
		if a.setup == window {
			a.setup = nil
			if !a.switching {
				a.connecting = false
			}
		}
	})
	a.library.Push(window)
}
