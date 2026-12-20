package main

import (
	"context"
	"net/netip"
	"net/url"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/camera"
	"github.com/egoist/mygo/plugins/permissionflow"
	"github.com/egoist/mygo/ui"
)

type qrScanner struct {
	window      *mygo.Window
	camera      *camera.Camera
	message     string
	prompt      string
	invalid     string
	denied      string
	unavailable string
	closeLabel  string
	accept      func(string) bool
	matched     bool
}

func (a *mobileApp) scanQR() {
	if a.scanner != nil || a.connecting || a.setup == nil {
		return
	}
	setup := a.setup
	var found pairing
	tr := a.nativeAndroidLanguage().tr
	scan := &qrScanner{
		prompt: tr("Наведите камеру на QR-код в LibreShelf на компьютере.",
			"Point the camera at the QR code in Foliowake on your computer.", "Камераны компьютердегі Foliowake QR кодына бағыттаңыз."),
		invalid: tr("В кадре нет QR-кода приглашения, подключения или книги LibreShelf.",
			"No Foliowake invitation, connection or book QR code was found.", "Foliowake шақыруының, қосылымының немесе кітабының QR коды табылмады."),
		denied: tr("Разрешите камеру в настройках Android или введите адрес и токен вручную.",
			"Allow camera access in Android settings or enter the address and token manually.", "Android баптауларында камераға рұқсат беріңіз немесе мекенжай мен токенді қолмен енгізіңіз."),
		unavailable: tr("Камера недоступна. Адрес и токен можно ввести вручную.",
			"The camera is unavailable. You can enter the address and token manually.", "Камера қолжетімсіз. Мекенжай мен токенді қолмен енгізуге болады."),
		closeLabel: tr("Ввести вручную", "Enter manually", "Қолмен енгізу"),
		accept: func(raw string) bool {
			pair, err := parseDeviceInvitation(raw)
			if err != nil {
				pair, err = parsePairing(raw, "")
			}
			if err != nil || !pair.device && pair.token == "" && pair.book == "" && pair.pin == "" {
				return false
			}
			found = pair
			return true
		},
	}
	a.openQRScanner(a.ctx, setup, scan, func() {
		setup.Update(func() {
			if a.setup != setup {
				return
			}
			pair := found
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
}

func nearbyScanBook(raw string) (string, bool) {
	if raw == "" {
		return "", true
	}
	if len(raw) > 90 {
		return "", false
	}
	query, err := url.ParseQuery(raw)
	id := query.Get("book")
	return id, err == nil && len(query) == 1 && len(query["book"]) == 1 && validBookID(id)
}

func (a *mobileApp) openNearbyURL(raw string) {
	if _, err := parseNearbyBookInvite(raw, time.Now()); err != nil {
		a.nearbyLinkError(err)
		return
	}
	if a.library == nil || a.session == nil {
		a.nearbyIncoming = raw
		return
	}
	if a.scanner != nil || a.setup != nil || a.connecting || a.switching || a.deviceConnecting || a.importing || a.recoveryWindow != nil {
		a.nearbyLinkError(errNearbyBusy)
		return
	}
	mode, err := a.session.nearbyJobs.storeInvitation(raw, time.Now())
	if err == nil {
		err = a.library.Page().LoadURL(a.session.appOrigin() + "/?nearby=" + mode + "#library")
	}
	if err != nil {
		a.nearbyLinkError(err)
	}
}

func (a *mobileApp) nearbyLinkError(err error) {
	if a.library == nil {
		return
	}
	parent := a.library
	tr := a.nativeAndroidLanguage().tr
	message := tr("Не удалось открыть приглашение. Покажите новый QR-код и попробуйте ещё раз.", "Could not open the invitation. Show a new QR code and try again.", "Шақыруды ашу мүмкін болмады. Жаңа QR кодын көрсетіп, қайта көріңіз.")
	if err == errNearbyBusy {
		message = tr("Завершите текущее действие в Foliowake и снова откройте приглашение.", "Finish the current action in Foliowake and reopen the invitation.", "Foliowake қолданбасындағы ағымдағы әрекетті аяқтап, шақыруды қайта ашыңыз.")
	}
	go func() {
		_, _ = mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Type: mygo.MessageInfo,
			Title: tr("Передача книги", "Book transfer", "Кітапты тасымалдау"), Message: message})
	}()
}

func (a *mobileApp) scanNearbyQR(bookID string) {
	if a.library == nil || a.session == nil || a.scanner != nil || a.switching || a.deviceConnecting || a.importing {
		return
	}
	session, library := a.session, a.library
	if job := session.nearbyJobs.snapshot(); job != nil && job.active() {
		return
	}
	language := a.nativeAndroidLanguage()
	tr := language.tr
	prompt := tr("Наведите камеру на QR-код, который показал отправитель в Foliowake.", "Point the camera at the QR code shown by the sender in Foliowake.", "Камераны жіберуші Foliowake ішінде көрсеткен QR кодына бағыттаңыз.")
	if bookID != "" {
		prompt = tr("Наведите камеру на QR-код, который показал получатель в Foliowake.", "Point the camera at the QR code shown by the recipient in Foliowake.", "Камераны алушы Foliowake ішінде көрсеткен QR кодына бағыттаңыз.")
	}
	var invitation string
	scan := &qrScanner{
		prompt:      prompt,
		invalid:     tr("Нужен действующий QR-код передачи книги от второго устройства.", "A valid book transfer QR code from the other device is required.", "Екінші құрылғының жарамды кітап тасымалдау QR коды қажет."),
		denied:      tr("Разрешите камеру или введите приглашение вручную.", "Allow camera access or enter the invitation manually.", "Камераға рұқсат беріңіз немесе шақыруды қолмен енгізіңіз."),
		unavailable: tr("Камера недоступна. Покажите QR-код на этом устройстве или введите приглашение.", "The camera is unavailable. Show your QR code or enter the invitation.", "Камера қолжетімсіз. Осы құрылғыда QR кодын көрсетіңіз немесе шақыруды енгізіңіз."),
		closeLabel:  tr("Вернуться к передаче", "Back to transfer", "Тасымалдауға оралу"),
		accept: func(raw string) bool {
			if validateNearbyRole(raw, bookID != "") != nil {
				return false
			}
			invitation = raw
			return true
		},
	}
	a.openQRScanner(session.ctx, library, scan, func() {
		if a.session != session || a.library != library {
			return
		}
		if err := session.startNearbyJob(bookID, netip.Addr{}, invitation); err != nil {
			go func() {
				_, _ = mygo.Dialog.Message(mygo.MessageOptions{Parent: library, Type: mygo.MessageInfo,
					Title: tr("Передача книги", "Book transfer", "Кітапты тасымалдау"), Message: language.nearbyJobMessage(err)})
			}()
		}
	})
}

func (a *mobileApp) openQRScanner(parent context.Context, window *mygo.Window, scan *qrScanner, accepted func()) {
	ctx, cancel := context.WithCancel(parent)
	a.scanner = scan
	title := a.nativeAndroidLanguage().tr("Сканировать QR-код", "Scan QR code", "QR кодын сканерлеу")
	scan.window = mygo.NewWindow(mygo.WindowOptions{Title: title, Hidden: true, Content: ui.View(scan.view)})
	scan.window.OnClosed(func() {
		cancel()
		if scan.camera != nil {
			scan.camera.Destroy()
		}
		a.scanner = nil
		if scan.matched && parent.Err() == nil {
			accepted()
		}
	})
	window.Push(scan.window)
	go func() {
		status, err := permissionflow.Request(ctx, permissionflow.Camera)
		scan.window.Update(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil || status != permissionflow.Granted {
				scan.message = scan.denied
				return
			}
			scan.camera, err = camera.New(scan.window, camera.Options{OnCode: scan.receive})
			if err != nil {
				scan.message = scan.unavailable
			}
		})
	}()
}

func (s *qrScanner) receive(code camera.Code) {
	if !s.acceptCode(code.Text) {
		s.window.Update(func() {
			s.message = s.invalid
		})
	}
}

func (s *qrScanner) acceptCode(raw string) bool {
	if s.matched {
		return true
	}
	if !s.accept(raw) {
		return false
	}
	s.matched = true
	s.window.Pop()
	return true
}

func (s *qrScanner) view(c *ui.Context) {
	theme := c.Theme()
	c.Root().Background(theme.Background)
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		ui.Text(c, s.prompt).TextColor(theme.TextMuted)
		if s.camera != nil {
			ui.WebView(c, s.camera).Grow(1).FillWidth()
		}
		if s.message != "" {
			ui.Text(c, s.message).TextColor(theme.TextMuted)
		}
		ui.Button(c, s.closeLabel).OnClick(s.window.Pop)
	})
}
