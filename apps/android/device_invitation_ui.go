package main

import (
	"context"
	"errors"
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
		scanner.found = &invitation
		scanner.window.Pop()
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
	go func() {
		defer cancel()
		defer deferClose()
		accepted := true
		if confirmProfile {
			message := "Подключиться к " + invitation.origin.Host + " с отдельным профилем этого устройства?"
			if oldPair.origin != nil {
				message += " Активное подключение сменится. Локальная библиотека и прогресс сохранятся."
			}
			answer, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Type: mygo.MessageQuestion,
				Title: "Приглашение Foliowake", Message: message, Buttons: []string{"Подключить", "Отмена"},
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
	go func() {
		_, _ = mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Type: mygo.MessageError,
			Title: "Не удалось принять приглашение", Message: err.Error()})
	}()
}
