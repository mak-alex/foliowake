package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"libreshelf/web"
)

const pendingDeviceFile = "device-invitation.json"

var errDeviceInvite = errors.New("Приглашение для устройства недействительно или истекло")
var errDeviceRetry = errors.New("Не удалось подключить устройство. Проверьте Wi-Fi и снова откройте приглашение")
var errDeviceNoProfile = errors.New("Сервер ещё не подтвердил профиль устройства")
var errDirectDeviceUnavailable = errors.New("Сервер не поддерживает подключение по адресу. Обновите LibreShelf на компьютере или используйте QR-приглашение")

func isDeviceInvitationAddress(raw string) bool {
	if strings.HasPrefix(raw, "libreshelf:") {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "http" && u.Path == web.AndroidDeviceInvitationPath
}

func parseDeviceInvitation(raw string) (pairing, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) > 512 {
		return pairing{}, errDeviceInvite
	}
	if !strings.HasPrefix(raw, "libreshelf:") {
		raw = web.AndroidDeviceInviteLink(raw)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "libreshelf" || u.Host != "device" ||
		u.User != nil || u.Path != "" && u.Path != "/" || u.RawPath != "" || strings.Contains(raw, "#") {
		return pairing{}, errDeviceInvite
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(query) != 3 || len(query["server"]) != 1 || len(query["pin"]) != 1 || len(query["invite"]) != 1 {
		return pairing{}, errDeviceInvite
	}
	server, pin, invite := query.Get("server"), query.Get("pin"), query.Get("invite")
	p, err := parsePairing(server, "")
	if err != nil || p.origin.Scheme != "https" || strings.ContainsAny(server, "?#") ||
		!validFingerprint(pin) || !validDeviceInviteCode(invite) {
		return pairing{}, errDeviceInvite
	}
	p.pin, p.invite, p.device = strings.ToLower(pin), invite, true
	return p, nil
}

type pendingDevice struct {
	Link  string `json:"link"`
	Token string `json:"token"`
}

func (files pairingFiles) pendingDevice() (pendingDevice, error) {
	if files.noBackup == "" {
		return pendingDevice{}, errors.New("Защищённое хранилище устройства недоступно")
	}
	raw, err := os.ReadFile(filepath.Join(files.noBackup, pendingDeviceFile))
	if errors.Is(err, os.ErrNotExist) {
		return pendingDevice{}, nil
	}
	if err != nil {
		return pendingDevice{}, err
	}
	var pending pendingDevice
	if len(raw) > 2048 || json.Unmarshal(raw, &pending) != nil || !validDeviceInviteCode(pending.Token) {
		return pendingDevice{}, errors.New("Не удалось восстановить данные приглашения")
	}
	return pending, nil
}

func (files pairingFiles) acceptDevice(ctx context.Context, client *http.Client, p pairing) (pairing, error) {
	if err := ctx.Err(); err != nil {
		return pairing{}, err
	}
	pending, err := files.pendingDevice()
	if err != nil {
		return pairing{}, err
	}
	link := web.AndroidDeviceLink(p.origin.String(), p.pin, p.invite)
	retry := pending.Link == link
	if !retry {
		var raw [32]byte
		rand.Read(raw[:])
		pending = pendingDevice{Link: link, Token: base64.RawURLEncoding.EncodeToString(raw[:])}
		data, err := json.Marshal(pending)
		if err != nil {
			return pairing{}, err
		}
		if _, err := atomicOfflineFile(files.noBackup, pendingDeviceFile, bytes.NewReader(data), 2048); err != nil {
			return pairing{}, err
		}
	}
	p.token = pending.Token
	return redeemDevice(ctx, client, p, retry)
}

func (files pairingFiles) clearPendingDevice() {
	if files.noBackup != "" {
		_ = os.Remove(filepath.Join(files.noBackup, pendingDeviceFile))
	}
}

func (files pairingFiles) connectDevice(ctx context.Context, client *http.Client, p pairing) (pairing, error) {
	if err := ctx.Err(); err != nil {
		return pairing{}, err
	}
	if p.origin == nil || p.origin.Scheme != "https" || !validFingerprint(p.pin) {
		return pairing{}, errAccountPin
	}
	if files.noBackup == "" {
		return pairing{}, errors.New("Защищённое хранилище устройства недоступно")
	}
	key := sha256.Sum256([]byte(p.origin.String() + "\x00" + p.pin))
	name := fmt.Sprintf("device-connect-%x.key", key)
	secret, err := os.ReadFile(filepath.Join(files.noBackup, name))
	if errors.Is(err, os.ErrNotExist) {
		// Ключ сохраняется до подключения, чтобы повторный запрос открывал тот же профиль.
		var raw [32]byte
		rand.Read(raw[:])
		secret = []byte(base64.RawURLEncoding.EncodeToString(raw[:]))
		_, err = atomicOfflineFile(files.noBackup, name, bytes.NewReader(secret), 43)
	}
	if err != nil || !validDeviceInviteCode(string(secret)) {
		return pairing{}, errors.New("Не удалось открыть ключ устройства в защищённом хранилище")
	}
	p.token, p.device = string(secret), true
	secure := pairingClient(client, p)
	defer secure.CloseIdleConnections()
	return requestDeviceProfile(ctx, secure, p, false)
}

func redeemDevice(ctx context.Context, client *http.Client, p pairing, retry bool) (pairing, error) {
	secure := pairingClient(client, p)
	defer secure.CloseIdleConnections()
	if retry {
		recovered, err := requestDeviceProfile(ctx, secure, p, true)
		if !errors.Is(err, errDeviceNoProfile) {
			return recovered, err
		}
	}
	confirmed, err := requestDeviceProfile(ctx, secure, p, false)
	if err == nil || !retry && !errors.Is(err, errDeviceRetry) || ctx.Err() != nil {
		return confirmed, err
	}
	// После потери ответа израсходованное приглашение восстанавливается по ключу устройства.
	if recovered, recoveryErr := requestDeviceProfile(ctx, secure, p, true); recoveryErr == nil {
		return recovered, nil
	}
	return pairing{}, err
}

func requestDeviceProfile(ctx context.Context, client *http.Client, p pairing, recoverProfile bool) (pairing, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	method, path := http.MethodPost, "/api/v1/auth/device-redeem"
	var body io.Reader
	if recoverProfile {
		method, path = http.MethodGet, "/api/v1/auth/profile"
	} else {
		payload := map[string]string{"token": p.token}
		if p.invite != "" {
			payload["invite"] = p.invite
		} else {
			path = "/api/v1/auth/device-connect"
		}
		data, _ := json.Marshal(payload)
		body = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, p.origin.String()+path, body)
	if err != nil {
		return pairing{}, errDeviceInvite
	}
	request.Header.Set("X-LibreShelf-Client", "android")
	if recoverProfile {
		request.Header.Set("Authorization", "Bearer "+p.token)
	} else {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(request)
	if err != nil {
		return pairing{}, errDeviceRetry
	}
	defer response.Body.Close()
	if recoverProfile && response.StatusCode == http.StatusUnauthorized {
		return pairing{}, errDeviceNoProfile
	}
	if !recoverProfile && p.invite == "" {
		switch response.StatusCode {
		case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
			return pairing{}, errDirectDeviceUnavailable
		case http.StatusForbidden, http.StatusUnauthorized:
			return pairing{}, errors.New("Сервер отклонил подключение устройства. Проверьте домашнюю сеть и доступ устройства в LibreShelf")
		}
	}
	if !recoverProfile {
		switch response.StatusCode {
		case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict, http.StatusGone:
			return pairing{}, errDeviceInvite
		}
	}
	if response.StatusCode != http.StatusOK && (recoverProfile || response.StatusCode != http.StatusCreated) {
		return pairing{}, errDeviceRetry
	}
	type deviceProfile struct {
		ID     string `json:"id"`
		Device bool   `json:"device"`
	}
	var profile deviceProfile
	data, err := io.ReadAll(io.LimitReader(response.Body, 8193))
	if err != nil || len(data) > 8192 {
		return pairing{}, errDeviceRetry
	}
	if recoverProfile {
		err = json.Unmarshal(data, &profile)
	} else {
		var session struct {
			Token   string        `json:"token"`
			Profile deviceProfile `json:"profile"`
		}
		err = json.Unmarshal(data, &session)
		if session.Token != p.token {
			err = errDeviceRetry
		}
		profile = session.Profile
	}
	if err != nil || !profile.Device || !validBookID(profile.ID) {
		return pairing{}, errDeviceRetry
	}
	p.accountID, p.invite = profile.ID, ""
	return p, nil
}
