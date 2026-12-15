package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo"
)

func (a *mobileApp) openDeviceURL(raw string) {
	if !strings.HasPrefix(raw, "libreshelf://device") {
		return
	}
	invitation, err := parseDeviceInvitation(raw)
	if err != nil {
		if a.library != nil {
			a.showDeviceInvitationError(a.setup, err)
		}
		return
	}
	if a.library == nil {
		a.incoming = &invitation
		return
	}
	if scanner := a.scanner; scanner != nil {
		scanner.acceptCode(raw)
		return
	}
	a.startDeviceInvitation(invitation, true)
}

func (a *mobileApp) resumeDeviceInvitation() {
	if a.library == nil || a.session == nil || a.files.noBackup == "" || a.connecting || a.deviceConnecting || a.switching {
		return
	}
	session := a.session
	go func() {
		saved, err := a.files.pendingDevice()
		if err != nil || saved.Link == "" || saved.Token == session.pair.token {
			return
		}
		invitation, err := parseDeviceInvitation(saved.Link)
		if err != nil {
			return
		}
		mygo.RunOnMain(func() {
			if a.session == session && a.setup == nil {
				a.startDeviceInvitation(invitation, false)
			}
		})
	}()
}

func (a *mobileApp) startDeviceInvitation(invitation pairing, confirm bool) {
	if a.library == nil || a.session == nil || a.connecting || a.deviceConnecting || a.switching || a.importing {
		return
	}
	setup, previous, oldPair := a.setup, a.session, a.last
	local := previous.local
	local.mu.Lock()
	hasLocalLibrary := len(local.books) > 0 || len(local.shelves) > 0
	local.mu.Unlock()
	confirmProfile := confirm && (oldPair.origin != nil || hasLocalLibrary)
	parent := a.library
	ctx, cancel := context.WithCancel(a.ctx)
	deferClose := func() {}
	if setup != nil {
		parent = setup
		deferClose = setup.OnClosed(cancel)
	}
	a.connecting, a.deviceConnecting, a.message = true, true, ""
	if setup != nil {
		setup.Update(func() {})
	}
	tr := a.nativeAndroidLanguage().tr
	go func() {
		defer cancel()
		defer deferClose()
		accepted := true
		if confirmProfile {
			message := fmt.Sprintf(tr("Подключиться к %s с отдельным профилем этого устройства?",
				"Connect to %s with a separate profile for this device?", "Бұл құрылғының жеке профилімен %s серверіне қосылу керек пе?"), invitation.origin.Host)
			if oldPair.origin != nil {
				message += " " + tr("Активное подключение сменится. Локальная библиотека и прогресс сохранятся.",
					"The active connection will change. Your local library and reading progress will be kept.",
					"Ағымдағы қосылым өзгереді. Жергілікті кітапхана мен оқу барысы сақталады.")
			}
			answer, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Type: mygo.MessageQuestion,
				Title: tr("Приглашение Foliowake", "Foliowake invitation", "Foliowake шақыруы"), Message: message,
				Buttons:       []string{tr("Подключить", "Connect", "Қосу"), tr("Отмена", "Cancel", "Бас тарту")},
				DefaultButton: 1, CancelButton: 1})
			accepted = err == nil && answer.Button == 0 && ctx.Err() == nil
		}
		var pair pairing
		var err error
		var next *readerSession
		if accepted {
			pair, err = a.files.acceptDevice(ctx, a.client, invitation)
			if err == nil {
				next = newReaderSession(a.ctx, pair, a.client)
				if probeErr := next.probe(ctx); probeErr != nil {
					err = errDeviceRetry
				}
			}
		}
		cancelled := ctx.Err() != nil
		mygo.RunOnMain(func() {
			a.connecting, a.deviceConnecting = false, false
			defer a.drainReceivedBooks()
			if setup != a.setup || cancelled {
				if next != nil {
					next.close()
				}
				if confirm && accepted {
					a.files.clearPendingDevice()
				}
				return
			}
			if !accepted || err != nil {
				if next != nil {
					next.close()
				}
				if errors.Is(err, errDeviceInvite) {
					a.files.clearPendingDevice()
				}
				if err != nil && confirm {
					a.showDeviceInvitationError(setup, err)
				}
				if setup != nil {
					setup.Update(func() {})
				}
				return
			}
			a.switching = true
			go a.switchLibrary(setup, previous, next)
		})
	}()
}

func (a *mobileApp) showDeviceInvitationError(setup *mygo.Window, err error) {
	if setup != nil {
		setup.Update(func() { a.message = err.Error() })
		return
	}
	parent := a.library
	language := a.nativeAndroidLanguage()
	go func() {
		_, _ = mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Type: mygo.MessageError,
			Title:   language.tr("Не удалось принять приглашение", "Could not accept the invitation", "Шақыруды қабылдау мүмкін болмады"),
			Message: language.connectionStatus(err.Error())})
	}()
}
