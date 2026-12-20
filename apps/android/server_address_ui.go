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
		ui.Button(c, label).Label(title + ": " + label).FillWidth().Disabled(a.connecting || a.addressEditing).OnClick(func() {
			window := a.setup
			if window == nil || a.connecting || a.addressEditing {
				return
			}
			a.addressEditing = true
			ctx, cancel := context.WithCancel(a.ctx)
			off := window.OnClosed(cancel)
			go func() {
				defer cancel()
				defer off()
				result, err := platformandroid.EditServerAddress(ctx, title, address, hint, string(language), submit)
				window.Update(func() {
					if a.setup != window {
						return
					}
					a.addressEditing = false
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
