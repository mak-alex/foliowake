package main

import (
	"context"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/camera"
	"github.com/egoist/mygo/plugins/permissionflow"
	"github.com/egoist/mygo/ui"
)

type qrScanner struct {
	window  *mygo.Window
	camera  *camera.Camera
	message string
	found   *pairing
}

func (a *mobileApp) scanQR() {
	if a.scanner != nil || a.connecting || a.setup == nil {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	scan := &qrScanner{}
	setup := a.setup
	a.scanner = scan
	scan.window = mygo.NewWindow(mygo.WindowOptions{Title: "Сканировать QR-код", Hidden: true, Content: ui.View(scan.view)})
	scan.window.OnClosed(func() {
		cancel()
		if scan.camera != nil {
			scan.camera.Destroy()
		}
		a.scanner = nil
		setup.Update(func() {
			if scan.found == nil || a.setup != setup {
				return
			}
			pair := *scan.found
			if pair.device {
				a.startDeviceInvitation(pair, true)
				return
			}
			a.linked, a.address, a.token = pair, pair.origin.String(), pair.token
			a.linked.token = ""
			a.needsCode, a.credentials = false, accountForm{Invite: pair.invite}
			a.mode = "device"
			if pair.invite != "" {
				a.mode = "account"
				a.credentials.Password = accountPassword()
				a.message = "Заполните профиль и сохраните пароль перед созданием учётной записи."
			}
			if pair.token != "" {
				a.mode = "token"
				a.connect()
			} else if pair.book != "" && pair.pin == "" {
				a.message = "Подключитесь к серверу, чтобы открыть книгу из QR-кода."
				if a.last.origin != nil && a.last.origin.String() == pair.origin.String() {
					if a.last.accountID == "" {
						a.mode = "token"
					}
					a.connect()
				}
			}
		})
	})
	setup.Push(scan.window)
	go func() {
		status, err := permissionflow.Request(ctx, permissionflow.Camera)
		scan.window.Update(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil || status != permissionflow.Granted {
				scan.message = "Разрешите камеру в настройках Android или введите адрес и токен вручную."
				return
			}
			scan.camera, err = camera.New(scan.window, camera.Options{OnCode: scan.receive})
			if err != nil {
				scan.message = "Камера недоступна. Адрес и токен можно ввести вручную."
			}
		})
	}()
}

func (s *qrScanner) receive(code camera.Code) {
	if s.found != nil {
		return
	}
	pair, err := parseDeviceInvitation(code.Text)
	if err != nil {
		pair, err = parsePairing(code.Text, "")
	}
	if err != nil || !pair.device && pair.token == "" && pair.book == "" && pair.pin == "" {
		s.window.Update(func() {
			s.message = "В кадре нет QR-кода приглашения, подключения или книги LibreShelf."
		})
		return
	}
	s.found = &pair
	s.window.Pop()
}

func (s *qrScanner) view(c *ui.Context) {
	theme := c.Theme()
	c.Root().Background(theme.Background)
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		ui.Text(c, "Наведите камеру на QR-код в LibreShelf на компьютере.").TextColor(theme.TextMuted)
		if s.camera != nil {
			ui.WebView(c, s.camera).Grow(1).FillWidth()
		}
		if s.message != "" {
			ui.Text(c, s.message).TextColor(theme.TextMuted)
		}
		ui.Button(c, "Ввести вручную").OnClick(s.window.Pop)
	})
}
