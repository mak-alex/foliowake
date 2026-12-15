package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

var (
	errMigrationNoConnection = errors.New("Сначала подключитесь к своей библиотеке")
	errMigrationAddress      = errors.New("Укажите только новый HTTPS-адрес сервера")
	errMigrationSameAddress  = errors.New("Этот адрес уже используется")
	errMigrationMissingKey   = errors.New("В прежнем подключении отсутствует проверенный ключ сервера")
	errMigrationOwnerProof   = errors.New("Новый адрес не подтвердил прежний ключ доступа владельца")
	errMigrationProfile      = errors.New("Новый сервер не подтвердил ваш прежний профиль")
)

func prepareServerMigration(ctx context.Context, appCtx context.Context, client *http.Client, previous pairing, address string) (*readerSession, error) {
	if previous.origin == nil || !validToken(previous.token) {
		return nil, errMigrationNoConnection
	}
	address = strings.TrimSpace(address)
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	target, err := parsePairing(address, "")
	if err != nil || target.origin.Scheme != "https" || target.token != "" || target.pin != "" || target.invite != "" || target.book != "" {
		return nil, errMigrationAddress
	}
	if target.origin.String() == previous.origin.String() {
		return nil, errMigrationSameAddress
	}

	pair := previous
	pair.origin, pair.book, pair.page = target.origin, "", 0
	pair.cacheOrigin, pair.ownerHTTPCache = previous.storageOrigin(), false
	if !validFingerprint(pair.pin) {
		if previous.origin.Scheme != "http" || previous.accountID != "" || previous.device {
			return nil, errMigrationMissingKey
		}
		pair.pin, err = verifyOwnerProof(ctx, client, pair.origin, pair.token)
		if err != nil {
			return nil, errMigrationOwnerProof
		}
	}

	next := newReaderSession(appCtx, pair, client)
	if err := next.verifyMigrationProfile(ctx); err != nil {
		next.close()
		return nil, err
	}
	if err := next.probe(ctx); err != nil {
		next.close()
		return nil, err
	}
	return next, nil
}

func (s *readerSession) verifyMigrationProfile(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	request, err := s.newRequest(ctx, http.MethodGet, "/api/v1/auth/profile", "", nil)
	if err != nil {
		return err
	}
	response, err := s.client.Do(request)
	if err != nil {
		if errors.Is(err, errServerKeyChanged) {
			return errServerKeyChanged
		}
		return errors.New("Не удалось проверить защищённое подключение по новому адресу")
	}
	defer response.Body.Close()
	var profile struct {
		ID     string `json:"id"`
		Device bool   `json:"device"`
	}
	id := s.pair.accountID
	if id == "" {
		id = "owner"
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&profile) != nil ||
		profile.ID != id || profile.Device != s.pair.device {
		return errMigrationProfile
	}
	return nil
}
