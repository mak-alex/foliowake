package main

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"libreshelf-android/internal/platformandroid"
	"libreshelf/web"
)

type mobileApp struct {
	ctx                context.Context
	client             *http.Client
	gateway            gateway
	dataDir            string
	files              pairingFiles
	library            *mygo.Window
	session            *readerSession
	setup              *mygo.Window
	scanner            *qrScanner
	lan                lanSearch
	compatibilityAudio bool
	lastWebRecovery    time.Time
	recoveryWindow     *mygo.Window

	mode             string
	credentials      accountForm
	needsCode        bool
	showPassword     bool
	updating         bool
	address          string
	token            string
	message          string
	connecting       bool
	deviceConnecting bool
	switching        bool
	importing        bool
	receivedPending  bool
	checkingReceived bool
	last             pairing
	linked           pairing
	accountTrust     pairing
	incoming         *pairing
	annotationLink   string
}

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := &mobileApp{ctx: ctx, client: lanClient()}
	defer app.client.CloseIdleConnections()
	if err := mygo.Protocol.Handle("mygo", &app.gateway); err != nil {
		log.Fatal(err)
	}
	// MyGo вычисляет путь файлов профиля по этому имени.
	mygo.App.SetName("LibreShelf")
	mygo.App.OnOpenURL(app.openAppURL)
	mygo.App.OnDidBecomeActive(app.resumeDeviceInvitation)
	mygo.Native("libreshelfBookImport").On("received", func([]byte) { app.receivedBooks() })
	mygo.App.WhenReady(func() {
		dir, err := mygo.App.Path(mygo.PathUserData)
		if err != nil {
			app.showStartupError(err)
			return
		}
		go app.startLibrary(dir)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func (a *mobileApp) openAppURL(raw string) {
	fragment := web.AnnotationLinkFragment(raw)
	if fragment == "" {
		a.openDeviceURL(raw)
		return
	}
	if a.library == nil || a.session == nil || a.switching {
		a.annotationLink = fragment
		return
	}
	if err := a.library.Page().LoadURL(a.session.appOrigin() + "/" + fragment); err != nil {
		log.Print("Не удалось открыть ссылку на заметку")
	}
}

func (a *mobileApp) startLibrary(dir string) {
	ctx, cancel := context.WithTimeout(a.ctx, 3*time.Second)
	defer cancel()
	compatibilityAudio, _ := platformandroid.UseCompatibleAudio(ctx)
	noBackup, _ := platformandroid.NoBackupPath(ctx)
	files := pairingFiles{dir: dir, noBackup: noBackup}
	pair, pairErr := files.load()
	session, err := newOfflineSession(a.ctx, pair, a.client, dir)
	mygo.App.WhenReady(func() {
		if err != nil {
			a.showStartupError(err)
			return
		}
		a.dataDir, a.files, a.compatibilityAudio = dir, files, compatibilityAudio
		if pairErr != nil {
			a.message = "Проверьте сохранённое подключение в настройках."
		}
		a.library = a.newLibraryWindow()
		if err := a.loadLibrary(session, pair); err != nil {
			a.showStartupError(err)
			return
		}
		if a.incoming != nil {
			invitation := *a.incoming
			a.incoming = nil
			a.startDeviceInvitation(invitation, true)
		} else {
			a.resumeDeviceInvitation()
		}
	})
}

func (a *mobileApp) showStartupError(err error) {
	log.Print(err)
	mygo.NewWindow(mygo.WindowOptions{Title: "Foliowake", Content: ui.View(func(c *ui.Context) {
		ui.Column(c).Padding(20).Gap(12).Children(func() {
			ui.Text(c, "Не удалось открыть локальную библиотеку").Bold()
			ui.Text(c, "Проверьте наличие свободного места и снова запустите приложение.")
		})
	})})
}

func (a *mobileApp) navigate(event *mygo.NavigateEvent) {
	if a.session == nil || a.session.readerNavigation(event.URL) {
		return
	}
	event.PreventDefault()
	u, err := url.Parse(event.URL)
	if err != nil || !event.UserInitiated || u.User != nil || u.RawPath != "" || u.Fragment != "" {
		return
	}
	if crashIssueURL(u) {
		go func() { _ = mygo.Shell.OpenExternal(u.String()) }()
		return
	}
	if u.RawQuery != "" && u.Path != "/android/install-update" && u.Path != "/android/nearby-scan" {
		return
	}
	origin := u.Scheme + "://" + u.Host
	if origin == a.session.appOrigin() || origin == a.session.androidOrigin() {
		switch u.Path {
		case "/android/connect":
			a.showConnection(false)
		case "/android/migrate-server":
			a.showServerMigration()
		case "/android/account":
			a.showConnection(true)
		case "/android/import":
			a.pickLocalBooks(importFiles)
		case "/android/import-folder":
			a.pickLocalBooks(importFolder)
		case "/android/import-downloads":
			a.pickLocalBooks(importDownloads)
		case "/android/import-storage":
			a.pickLocalBooks(importStorage)
		case "/android/nearby-scan":
			if id, ok := nearbyScanBook(u.RawQuery); ok {
				a.scanNearbyQR(id)
			}
		case "/android/install-update":
			query, err := url.ParseQuery(u.RawQuery)
			version := query.Get("version")
			if err == nil && (u.RawQuery == "" || len(query) == 1 && len(query["version"]) == 1 && len(version) > 0 && len(version) <= 64) {
				a.installUpdate(version)
			}
		case "/android/disconnect":
			a.disconnect()
		}
	}
}

func crashIssueURL(u *url.URL) bool {
	if u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.RawPath != "" || u.Fragment != "" ||
		u.Path != "/mak-alex/foliowake/issues/new" || len(u.RawQuery) > 2500 {
		return false
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(query) != 6 || query.Get("template") != "bug.yml" {
		return false
	}
	for _, key := range []string{"template", "title", "version", "environment", "result", "attachments"} {
		if len(query[key]) != 1 {
			return false
		}
	}
	return true
}

func (a *mobileApp) showConnection(account bool) {
	if a.setup != nil || a.switching || a.deviceConnecting {
		return
	}
	a.mode = "device"
	a.accountTrust = pairing{}
	if a.last.origin != nil {
		a.address = a.last.origin.String()
	}
	title := "Сервер Foliowake"
	if account {
		a.mode = "account"
		a.address = accountSetupAddress(a.last.origin)
		title = "Вход в Foliowake"
	}
	a.prefillLAN()
	a.setup = mygo.NewWindow(mygo.WindowOptions{Title: title, Hidden: true, Content: ui.View(a.setupView)})
	a.setup.OnClosed(func() {
		a.setup = nil
		a.connecting = false
		a.token = ""
		a.credentials, a.needsCode, a.showPassword = accountForm{}, false, false
		a.linked, a.accountTrust = pairing{}, pairing{}
	})
	a.library.Push(a.setup)
	if len(a.lan.servers) == 0 {
		a.discoverLAN()
	}
}

func (a *mobileApp) setupView(c *ui.Context) {
	theme := c.Theme()
	c.Root().Background(theme.Background)
	deviceInvite := isDeviceInvitationAddress(strings.TrimSpace(a.address))
	ui.Column(c).Fill().Children(func() {
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(16).Gap(10).Children(func() {
				instruction := "Запустите мобильный сервер в настройках Foliowake на компьютере. Подключите телефон к той же сети Wi-Fi."
				if a.mode == "device" {
					instruction = "Выберите найденный сервер или введите адрес компьютера или NAS с портом. Телефон должен быть в той же домашней сети."
				} else if a.mode == "account" {
					instruction = "Введите никнейм или почту и пароль. При первом входе в домашней сети профиль создастся автоматически."
				}
				ui.Text(c, instruction).TextColor(theme.TextMuted)
				ui.PrimaryButton(c, "Сканировать QR-код").Disabled(a.connecting).OnClick(a.scanQR)
				a.lanFields(c)
				ui.Divider(c)
				addressLabel, example := "Адрес сервера или ссылка", "https://192.168.1.12:7411"
				if a.mode != "account" {
					example = "192.168.1.12:7410"
				}
				ui.Field(c, addressLabel, func() {
					addressInput := ui.TextInput(c, &a.address).FillWidth().Placeholder(example).Disabled(a.connecting).
						Keyboard(ui.KeyboardURL).Capitalize(ui.CapitalizeNone).Autocorrect(false).OnChange(a.addressEdited)
					if deviceInvite || a.mode == "device" {
						addressInput.ReturnKey(ui.ReturnGo).OnSubmit(a.connect)
					} else {
						addressInput.ReturnKey(ui.ReturnNext)
					}
				})
				if !deviceInvite {
					ui.Row(c).Gap(8).Children(func() {
						if a.mode != "device" {
							ui.Button(c, "Как устройство").Disabled(a.connecting).OnClick(func() {
								a.changeLANMode("device")
								a.resetAccountCode()
								a.mode = "device"
							})
						}
						if a.mode != "account" {
							ui.Button(c, "Учётная запись").Disabled(a.connecting).OnClick(func() {
								if a.last.origin != nil && a.address == a.last.origin.String() {
									a.address = accountSetupAddress(a.last.origin)
								}
								a.changeLANMode("account")
								a.resetAccountCode()
								a.mode = "account"
							})
						}
						if a.mode != "token" {
							ui.Button(c, "По токену").Disabled(a.connecting).OnClick(func() {
								if a.last.origin != nil && a.last.accountID == "" && a.address == accountSetupAddress(a.last.origin) {
									a.address = a.last.origin.String()
								}
								a.changeLANMode("token")
								a.resetAccountCode()
								a.mode = "token"
							})
						}
					})
					if a.mode == "token" {
						ui.Field(c, "Токен доступа", func() {
							ui.TextInput(c, &a.token).FillWidth().Placeholder("Из настроек сервера").
								Disabled(a.connecting).Password().ReturnKey(ui.ReturnGo).OnSubmit(a.connect)
						})
					} else if a.mode == "account" {
						a.accountFields(c)
					}
				}
				if a.linked.book != "" {
					ui.Text(c, "После подключения откроется книга из QR-кода.").TextColor(theme.TextMuted)
				}
			})
		})
		ui.Divider(c)
		ui.Column(c).FillWidth().Padding(12, 16).Gap(6).Children(func() {
			label := "Подключиться"
			if a.mode == "account" {
				label = "Войти"
				if a.credentials.Invite != "" {
					label = "Создать учётную запись"
				} else if strings.Contains(a.address, "invite=") {
					label = "Открыть приглашение"
				}
			}
			if deviceInvite || a.mode == "device" {
				label = "Подключить устройство"
			}
			if a.connecting {
				label = "Подключаемся…"
			}
			if a.message != "" {
				ui.Text(c.Key("connection-status"), a.message).Role(ui.RoleStatus)
			}
			ui.PrimaryButton(c, label).FillWidth().Disabled(a.connecting).OnClick(a.connect)
		})
	})
}

func (a *mobileApp) accountFields(c *ui.Context) {
	if a.credentials.Invite != "" {
		ui.Text(c, "Создание учётной записи по приглашению").Bold()
		ui.Field(c, "Никнейм", func() {
			ui.TextInput(c, &a.credentials.Nickname).FillWidth().Disabled(a.connecting).Capitalize(ui.CapitalizeNone).Autocorrect(false)
		})
		ui.Field(c, "Почта", func() {
			ui.TextInput(c, &a.credentials.Email).FillWidth().Disabled(a.connecting).Keyboard(ui.KeyboardEmail).Capitalize(ui.CapitalizeNone).Autocorrect(false)
		})
		ui.Button(c, "Выбрать почту Google").Disabled(a.connecting).OnClick(a.chooseEmail)
		ui.Button(c, "Сгенерировать пароль").Disabled(a.connecting).OnClick(func() { a.credentials.Password = accountPassword() })
	} else {
		ui.Field(c, "Никнейм или почта", func() {
			ui.TextInput(c, &a.credentials.Login).FillWidth().Placeholder("Ваш никнейм или адрес почты").
				Disabled(a.connecting).Capitalize(ui.CapitalizeNone).Autocorrect(false).ReturnKey(ui.ReturnNext).OnChange(a.resetAccountCode)
		})
	}
	ui.Field(c, "Пароль", func() {
		password := ui.TextInput(c, &a.credentials.Password).FillWidth().Placeholder("Пароль учётной записи").
			Disabled(a.connecting).OnChange(a.resetAccountCode)
		if a.needsCode {
			password.ReturnKey(ui.ReturnNext)
		} else {
			password.ReturnKey(ui.ReturnGo).OnSubmit(a.connect)
		}
		if !a.showPassword {
			password.Password()
		}
	})
	if a.credentials.Invite != "" {
		label := "Показать пароль"
		if a.showPassword {
			label = "Скрыть пароль"
		}
		ui.Button(c, label).Disabled(a.connecting).OnClick(func() { a.showPassword = !a.showPassword })
	}
	if a.needsCode {
		ui.Field(c, "Одноразовый код", func() {
			ui.TextInput(c, &a.credentials.Code).FillWidth().Placeholder("6 цифр из приложения-аутентификатора").
				Disabled(a.connecting).Keyboard(ui.KeyboardNumber).ReturnKey(ui.ReturnGo).OnSubmit(a.connect)
		})
	}
}

func (a *mobileApp) resetAccountCode() {
	a.credentials.Code, a.message, a.needsCode = "", "", false
}

func (a *mobileApp) addressEdited() {
	a.resetAccountCode()
	if a.linked.origin != nil && strings.TrimSpace(a.address) != a.linked.origin.String() {
		if a.credentials.Invite != "" {
			a.credentials = accountForm{}
		}
		a.linked = pairing{}
	}
}

func accountPassword() string { return rand.Text() + "a9!" }

func (a *mobileApp) connect() {
	if a.connecting || a.setup == nil {
		return
	}
	address, token := strings.TrimSpace(a.address), a.token
	if isDeviceInvitationAddress(address) {
		pair, err := parseDeviceInvitation(address)
		if err != nil {
			a.message = err.Error()
		} else {
			a.startDeviceInvitation(pair, true)
		}
		return
	}
	if a.mode == "device" {
		address = a.deviceSetupAddress(address)
	}
	manualAccountAddress := a.mode == "account" && !strings.Contains(address, "://")
	if a.mode != "token" {
		token = ""
		if manualAccountAddress {
			address = "https://" + address
		}
	}
	pair, err := parsePairing(address, token)
	if err != nil {
		a.message = err.Error()
		return
	}
	directDevice := a.mode == "device" && pair.invite == ""
	enteredOrigin := pair.origin.String()
	if a.mode != "token" && (manualAccountAddress || pair.origin.Scheme == "http") {
		pair.origin = a.accountLANOrigin(pair.origin)
	}
	if directDevice && a.last.origin != nil && a.last.origin.String() == enteredOrigin {
		pair.origin = a.last.origin
	} else if directDevice && pair.origin.Scheme == "http" {
		pair.origin, _ = url.Parse(accountSetupAddress(pair.origin))
	}
	sameServer := func(other pairing) bool { return other.origin != nil && other.origin.String() == pair.origin.String() }
	if sameServer(a.linked) || a.linked.origin != nil && a.linked.origin.String() == enteredOrigin {
		if pair.book == "" {
			pair.book, pair.page = a.linked.book, a.linked.page
		}
		if pair.pin == "" {
			pair.pin = a.linked.pin
		}
	}
	if err := pair.useSavedPin(a.last); err != nil {
		a.message = err.Error()
		return
	}
	form := a.credentials
	if directDevice {
		pair.token = ""
		if sameServer(a.last) && validToken(a.last.token) {
			pair.token, pair.accountID, pair.device = a.last.token, a.last.accountID, a.last.device
		} else if pair.origin.Scheme != "https" {
			a.message = errDirectDeviceUnavailable.Error()
			return
		}
		if pair.pin == "" && sameServer(a.accountTrust) {
			pair.pin = a.accountTrust.pin
		}
	} else if a.mode != "token" {
		pair.token = ""
		if pair.invite != "" && form.Invite != pair.invite {
			a.linked, a.credentials = pair, accountForm{Invite: pair.invite, Password: accountPassword()}
			a.mode = "account"
			a.address, a.needsCode = pair.origin.String(), false
			a.message = "Заполните профиль и сохраните пароль перед созданием учётной записи."
			return
		}
		if pair.pin == "" && sameServer(a.accountTrust) {
			pair.pin = a.accountTrust.pin
		}
		if pair.origin.Scheme != "https" {
			a.message = errAccountHTTPS.Error()
			return
		}
		if sameServer(a.last) && a.last.accountID != "" && form.Login == "" && form.Invite == "" && form.Password == "" && form.Code == "" {
			pair.token, pair.accountID, pair.device = a.last.token, a.last.accountID, a.last.device
		}
	} else {
		if pair.token == "" && sameServer(a.last) && a.last.accountID == "" {
			pair.token = a.last.token
		}
		if pair.token == "" {
			a.message = "Введите токен доступа или отсканируйте QR-код подключения"
			return
		}
	}
	needsLogin := pair.token == ""
	if needsLogin && !directDevice {
		if err := form.validate(a.needsCode); err != nil {
			a.message = err.Error()
			return
		}
	}
	a.message, a.connecting = "Проверяем подключение к серверу…", true
	if needsLogin && !directDevice {
		a.message = "Проверяем данные для входа…"
	}
	setup := a.setup
	ctx, cancel := context.WithCancel(a.ctx)
	off := setup.OnClosed(cancel)
	go func() {
		defer cancel()
		defer off()
		var err error
		var trusted pairing
		var next *readerSession
		if needsLogin {
			trusted, err = trustAccountServer(ctx, a.client, pair)
			if err == nil {
				if directDevice {
					pair, err = a.files.connectDevice(ctx, a.client, trusted)
				} else {
					pair, err = authenticate(ctx, a.client, trusted, form)
				}
			}
			if err == nil {
				setup.Update(func() {
					if a.setup == setup {
						a.message = "Вход выполнен. Проверяем доступ к библиотеке…"
						if directDevice {
							a.message = "Устройство подключено. Проверяем доступ к библиотеке…"
						}
					}
				})
			}
		}
		if err == nil {
			next = newReaderSession(a.ctx, pair, a.client)
			err = next.probe(ctx)
		}
		setup.Update(func() {
			if a.setup != setup {
				if next != nil {
					next.close()
				}
				return
			}
			if trusted.origin != nil {
				a.accountTrust = trusted
			}
			if err != nil {
				if next != nil {
					next.close()
				}
				a.connecting = false
				a.needsCode = a.needsCode || errors.Is(err, errTOTPRequired)
				a.message = err.Error()
				if needsLogin && pair.token != "" {
					if directDevice {
						a.message = "Устройство получило доступ. " + a.message
					} else {
						a.message = "Вход выполнен. " + a.message
					}
				}
				return
			}
			pair.keepConnectionCache(a.last)
			next.pair = pair
			a.message = "Открываем библиотеку…"
			a.switching = true
			go a.switchLibrary(setup, a.session, next)
		})
	}()
}

func (a *mobileApp) disconnect() {
	if a.switching || a.deviceConnecting || a.importing || a.session == nil || a.last.origin == nil {
		return
	}
	a.switching = true
	previous, parent := a.session, a.library
	go func() {
		// Несинхронизированные данные остаются доступны после повторного входа в тот же профиль.
		answer, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Type: mygo.MessageQuestion,
			Title: "Отключиться от сервера?", Message: "Файлы и прогресс этого профиля сохранятся на устройстве.",
			Buttons: []string{"Отключиться", "Отмена"}, DefaultButton: 1, CancelButton: 1})
		if err != nil || answer.Button != 0 {
			mygo.RunOnMain(func() {
				a.switching = false
				a.drainReceivedBooks()
			})
			return
		}
		a.switchLibrary(nil, previous, newReaderSession(a.ctx, pairing{}, a.client))
	}()
}

func (a *mobileApp) switchLibrary(setup *mygo.Window, previous, next *readerSession) {
	// Чтение на устройстве и синхронизация используют одни файлы состояния.
	previous.close()
	pair := next.pair
	session, err := a.files.commitSession(next)
	if err == nil {
		a.files.clearPendingDevice()
	}
	var recoverErr error
	if err != nil {
		pair = previous.pair
		session, recoverErr = newOfflineSession(a.ctx, pair, a.client, a.dataDir)
	}
	mygo.RunOnMain(func() {
		a.connecting, a.switching = false, false
		if recoverErr != nil {
			log.Print(recoverErr)
			a.message = "Не удалось открыть локальную библиотеку. Проверьте свободное место на устройстве."
			if setup != nil && a.setup == setup {
				setup.Update(func() {})
			} else {
				a.showStartupError(recoverErr)
			}
			return
		}
		if loadErr := a.loadLibrary(session, pair); loadErr != nil || err != nil {
			a.message = "Не удалось переключить библиотеку. Проверьте свободное место на устройстве."
			if setup != nil && a.setup == setup {
				setup.Update(func() {})
			} else {
				parent := a.library
				go func() {
					_, _ = mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Type: mygo.MessageError, Title: "Foliowake", Message: "Не удалось переключить библиотеку."})
				}()
			}
			return
		}
		a.message = ""
		if setup != nil && a.setup == setup {
			setup.Pop()
		}
	})
}

func (a *mobileApp) loadLibrary(session *readerSession, pair pairing) error {
	if a.recoveryWindow != nil {
		defer a.recoveryWindow.Destroy()
		a.recoveryWindow = nil
		a.library = a.newLibraryWindow()
	}
	page := a.library.Page()
	session.compatibilityAudio = a.compatibilityAudio
	session.mux.HandleFunc("POST /android/immersive", readerImmersive)
	session.mux.HandleFunc("POST /android/appearance", readerAppearance)
	session.mux.HandleFunc("GET /android/update", session.updateStatus)
	a.gateway.attach(page, session)
	a.session, a.last = session, pair
	a.lan = lanSearch{}
	start := pair.webPath()
	if a.annotationLink != "" {
		start = "/" + a.annotationLink
	}
	if err := page.LoadURL(session.appOrigin() + start); err != nil {
		return err
	}
	a.annotationLink = ""
	a.discoverLAN()
	a.receivedBooks()
	return nil
}
