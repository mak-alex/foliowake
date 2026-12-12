package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"time"
)

var (
	errLANReaderOnly        = errors.New("Этот HTTP-адрес открыт только для чтения в браузере. Подключите приложение по HTTPS")
	errLegacyHTTPUnverified = errors.New("Не удалось подтвердить сервер по HTTP. Проверьте адрес и домашнюю сеть")
)

// checkLegacyHTTP отличает действующий вход по токену от гостевой читалки до передачи токена.
func (s *readerSession) checkLegacyHTTP(ctx context.Context) error {
	origin := s.pair.origin
	if origin.Scheme != "http" || !net.ParseIP(origin.Hostname()).IsPrivate() {
		return nil
	}
	bounded, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(bounded, http.MethodGet, origin.String()+"/api/v1/settings", nil)
	if err != nil {
		return errLegacyHTTPUnverified
	}
	client := *s.client
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		return errLegacyHTTPUnverified
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.Header.Get("X-LibreShelf-Access") == "lan-reader" {
		return errLANReaderOnly
	}
	if response.StatusCode != http.StatusUnauthorized {
		return errLegacyHTTPUnverified
	}
	return nil
}

func isLegacyHTTPConnectionError(err error) bool {
	return errors.Is(err, errLANReaderOnly) || errors.Is(err, errLegacyHTTPUnverified)
}
