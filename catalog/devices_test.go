package catalog

import (
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestDeviceInviteRedemptionIsSingleUseAcrossStores(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "catalog.sqlite")
	first, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	invite, err := first.CreateDeviceInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var ready sync.WaitGroup
	for _, store := range []*Store{first, second} {
		ready.Add(1)
		go func() {
			ready.Done()
			<-start
			_, err := store.RedeemDeviceInvite(ctx, invite.Invite, profileToken())
			results <- err
		}()
	}
	ready.Wait()
	close(start)
	a := <-results
	b := <-results
	if !((a == nil && errors.Is(b, ErrProfileInvite)) || (b == nil && errors.Is(a, ErrProfileInvite))) {
		t.Fatalf("приглашение погашено неоднозначно: %v, %v", a, b)
	}
	if devices, err := first.DeviceProfiles(ctx); err != nil || len(devices) != 1 {
		t.Fatalf("не создан единственный профиль устройства: %+v, %v", devices, err)
	}
}

func TestDeviceConnectIsIdempotentAcrossStores(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "catalog.sqlite")
	first, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	start := make(chan struct{})
	results := make(chan struct {
		session ProfileSession
		err     error
	}, 2)
	token := profileToken()
	for _, store := range []*Store{first, second} {
		go func() {
			<-start
			session, err := store.ConnectDevice(ctx, token)
			results <- struct {
				session ProfileSession
				err     error
			}{session, err}
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || !a.session.Profile.Device || a.session != b.session {
		t.Fatalf("параллельное подключение не сохранило единый профиль: %v, %v", a.err, b.err)
	}
	if devices, err := first.DeviceProfiles(ctx); err != nil || len(devices) != 1 {
		t.Fatalf("ожидался один профиль устройства: %+v, %v", devices, err)
	}
	if err := first.RevokeDeviceProfile(ctx, a.session.Profile.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := second.ConnectDevice(ctx, token); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("подключено отозванное устройство: %v", err)
	}
	invite, err := first.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	account, err := first.RegisterProfile(ctx, invite.Invite, "Reader", "reader@example.test", "q")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.ConnectDevice(ctx, account.Token); !errors.Is(err, ErrDeviceToken) {
		t.Fatalf("ключ учётной записи принят как ключ устройства: %v", err)
	}
}

func TestDeviceInviteFailureDoesNotConsumeUnexpiredGrant(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	deviceInvite := func() string {
		t.Helper()
		invite, err := store.CreateDeviceInvite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return invite.Invite
	}
	expired := deviceInvite()
	if _, err := store.db.ExecContext(ctx, `UPDATE device_invites SET expires_at=? WHERE token_sha=?`, time.Now().Unix()-1, profileHash(expired)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RedeemDeviceInvite(ctx, expired, ""); !errors.Is(err, ErrProfileInvite) {
		t.Fatalf("принято истёкшее приглашение: %v", err)
	}
	session, err := store.RedeemDeviceInvite(ctx, deviceInvite(), "")
	if err != nil {
		t.Fatal(err)
	}
	next := deviceInvite()
	for _, token := range []string{next, session.Token, "некорректный ключ"} {
		if _, err := store.RedeemDeviceInvite(ctx, next, token); !errors.Is(err, ErrDeviceToken) {
			t.Fatalf("принят недопустимый ключ устройства: %v", err)
		}
	}
	newToken := profileToken()
	if newSession, err := store.RedeemDeviceInvite(ctx, next, newToken); err != nil || newSession.Token != newToken || newSession.Profile.ID == session.Profile.ID {
		t.Fatalf("приглашение потеряно после неудачной попытки: %+v, %v", newSession.Profile, err)
	}

	account, err := store.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RedeemDeviceInvite(ctx, account.Invite, ""); !errors.Is(err, ErrProfileInvite) {
		t.Fatalf("приглашение учётной записи использовано для устройства: %v", err)
	}
	const password = "проверочный пароль"
	salt := randBytes(16)
	if _, err := store.db.ExecContext(ctx, `UPDATE member_profiles SET salt=?,password_hash=? WHERE id=?`,
		salt, profilePassword(password, salt), session.Profile.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoginProfile(ctx, "device:"+session.Profile.ID, password, ""); !errors.Is(err, ErrProfileCredentials) {
		t.Fatalf("внутренний профиль доступен через пароль: %v", err)
	}
	if _, err := store.BeginProfileTOTP(WithProfile(ctx, session.Profile.ID), "пример"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("профиль устройства разрешает настройку второго фактора: %v", err)
	}
}
