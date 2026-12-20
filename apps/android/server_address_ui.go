package main

import (
	"context"

	"github.com/egoist/mygo/ui"
	"libreshelf-android/internal/platformandroid"
)

const serverAddressEditorError = "Не удалось открыть поле адреса сервера."

func (a *mobileApp) addressField(c *ui.Context, language androidLanguage, title, address, hint string, submit bool, accept func(platformandroid.ServerAddressEdit)) {
	ui.Field(c, title, func() {
		label := address
		if label == "" {
			label = hint
		}
		ui.Button(c, label).Label(title + ": " + label).FillWidth().Disabled(a.connecting).OnClick(func() {
			window := a.setup
			if window == nil || a.connecting {
				return
			}
			if a.addressCancel != nil {
				a.addressCancel()
			}
			ctx, cancel := context.WithCancel(a.ctx)
			a.addressCancel = cancel
			a.addressEditID++
			editID := a.addressEditID
			off := window.OnClosed(cancel)
			go func() {
				defer off()
				if ctx.Err() != nil {
					return
				}
				result, err := platformandroid.EditServerAddress(ctx, editID, title, address, hint, string(language), submit)
				window.Update(func() {
					defer cancel()
					if a.setup != window || ctx.Err() != nil {
						return
					}
					a.addressCancel = nil
					if err != nil {
						a.message = serverAddressEditorError
						return
					}
					accept(result)
				})
			}()
		})
	})
}
