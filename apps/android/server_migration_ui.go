package main

import (
	"context"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"libreshelf-android/internal/platformandroid"
)

func (a *mobileApp) showServerMigration() {
	if a.setup != nil || a.session == nil || a.last.origin == nil || a.connecting || a.switching || a.deviceConnecting || a.importing {
		return
	}
	previous := a.session
	language := a.nativeAndroidLanguage()
	text := serverMigrationText(language)
	address := ""
	a.message = ""
	var window *mygo.Window
	migrate := func() {
		if a.connecting || a.switching || a.importing || a.session != previous || a.setup != window {
			return
		}
		a.message, a.connecting = text.checking, true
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
					window.Update(func() { a.message, a.connecting = text.connectionError(err), false })
					return
				}
				if a.importing {
					next.close()
					window.Update(func() {
						a.message, a.connecting = text.importing, false
					})
					return
				}
				a.message, a.switching = text.opening, true
				window.Update(func() {})
				go a.switchLibrary(window, previous, next)
			})
		}()
	}
	window = mygo.NewWindow(mygo.WindowOptions{Title: text.title, Hidden: true, Content: ui.View(func(c *ui.Context) {
		theme := c.Theme()
		c.Root().Background(theme.Background)
		ui.Column(c).Fill().Children(func() {
			ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Padding(16).Gap(14).Children(func() {
					ui.Text(c, text.description).TextColor(theme.TextMuted)
					a.addressField(c, language, text.address, address, "https://", true, func(result platformandroid.ServerAddressEdit) {
						if result.Accepted {
							address = result.Address
							if result.Submitted {
								migrate()
							}
						}
					})
					message := a.message
					switch message {
					case serverAddressEditorError:
						message = language.connectionStatus(message)
					case switchLibraryOpenFailed:
						message = text.openFailed
					case switchLibraryChangeFailed:
						message = text.switchFailed
					}
					if message != "" {
						ui.Text(c.Key("migration-status"), message).Role(ui.RoleStatus)
					}
				})
			})
			ui.Divider(c)
			ui.Column(c).FillWidth().Padding(12, 16).Children(func() {
				ui.PrimaryButton(c, text.submit).FillWidth().Disabled(a.connecting).OnClick(migrate)
			})
		})
	})})
	a.setup = window
	window.OnClosed(func() {
		if a.setup == window {
			a.setup = nil
			a.addressEditing = false
			if !a.switching {
				a.connecting = false
				a.message = ""
			}
		}
	})
	a.library.Push(window)
}
