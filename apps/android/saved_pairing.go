package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type savedPairing struct {
	Address        string `json:"address"`
	Token          string `json:"token,omitempty"`
	Pin            string `json:"pin,omitempty"`
	AccountID      string `json:"account_id,omitempty"`
	Device         bool   `json:"device,omitempty"`
	OwnerHTTPCache bool   `json:"owner_http_cache,omitempty"`
}

func loadPairing(dir string) (pairing, error) {
	return (pairingFiles{dir: dir}).load()
}

type pairingFiles struct {
	dir, noBackup string
}

func (files pairingFiles) load() (pairing, error) {
	raw, err := os.ReadFile(filepath.Join(files.dir, "server.json"))
	if errors.Is(err, os.ErrNotExist) {
		return pairing{}, nil
	}
	if err != nil {
		return pairing{}, err
	}
	var saved savedPairing
	if len(raw) > 2048 || json.Unmarshal(raw, &saved) != nil {
		return pairing{}, errors.New("Повреждены настройки подключения к серверу")
	}
	if saved.Device {
		if saved.Token != "" || files.noBackup == "" || !validFingerprint(saved.Pin) || !validBookID(saved.AccountID) {
			return pairing{}, errors.New("На устройстве отсутствует ключ профиля")
		}
		secret, err := os.ReadFile(filepath.Join(files.noBackup, saved.deviceFile()))
		if err != nil || !validDeviceInviteCode(string(secret)) {
			return pairing{}, errors.New("На устройстве отсутствует ключ профиля")
		}
		saved.Token = string(secret)
	}
	if !validToken(saved.Token) {
		return pairing{}, errors.New("Повреждены настройки подключения к серверу")
	}
	pair, err := parsePairing(saved.Address, saved.Token)
	if err != nil {
		return pairing{}, err
	}
	if saved.Pin != "" && (pair.origin.Scheme != "https" || !validFingerprint(saved.Pin)) ||
		saved.AccountID != "" && (pair.origin.Scheme != "https" || len(saved.AccountID) > 64 || strings.ContainsAny(saved.AccountID, "/\\")) {
		return pairing{}, errors.New("Повреждены настройки защищённого подключения")
	}
	pair.pin, pair.accountID, pair.device = strings.ToLower(saved.Pin), saved.AccountID, saved.Device
	pair.ownerHTTPCache = saved.OwnerHTTPCache && pair.ownerHTTPOrigin() != ""
	return pair, nil
}

func savePairing(dir string, pair pairing) error {
	return (pairingFiles{dir: dir}).save(pair)
}

func (files pairingFiles) save(pair pairing) error {
	if pair.origin == nil {
		err := os.Remove(filepath.Join(files.dir, "server.json"))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	saved := savedPairing{Address: pair.origin.String(), Token: pair.token, Pin: pair.pin, AccountID: pair.accountID,
		Device: pair.device, OwnerHTTPCache: pair.ownerHTTPCache}
	if pair.device {
		if files.noBackup == "" || pair.origin.Scheme != "https" || !validDeviceInviteCode(saved.Token) ||
			!validBookID(saved.AccountID) || !validFingerprint(saved.Pin) {
			return errors.New("Не удалось сохранить ключ профиля в памяти устройства")
		}
		if _, err := atomicOfflineFile(files.noBackup, saved.deviceFile(), strings.NewReader(saved.Token), 43); err != nil {
			return err
		}
		saved.Token = ""
	}
	data, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	_, err = atomicOfflineFile(files.dir, "server.json", bytes.NewReader(data), 2048)
	return err
}

func (p savedPairing) deviceFile() string {
	key := sha256.Sum256([]byte(p.Address + "\x00" + p.Pin + "\x00" + p.AccountID))
	return "device-" + hex.EncodeToString(key[:]) + ".key"
}
