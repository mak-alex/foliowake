package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

func pairingClient(client *http.Client, pair pairing) *http.Client {
	if pair.pin == "" {
		return client
	}
	pin, _ := hex.DecodeString(pair.pin)
	transport := client.Transport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{
		MinVersion: tls.VersionTLS12,
		// Проверяется сохранённый ключ вместо системной цепочки доверия.
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			digest, err := certificateFingerprint(pair.origin.Hostname(), state)
			if err != nil {
				return err
			}
			if subtle.ConstantTimeCompare(digest[:], pin) != 1 {
				return errServerKeyChanged
			}
			return nil
		},
	}
	copy := *client
	copy.Transport = transport
	return &copy
}

func certificateFingerprint(host string, state tls.ConnectionState) ([sha256.Size]byte, error) {
	if len(state.PeerCertificates) != 1 {
		return [sha256.Size]byte{}, errors.New("ожидался один сертификат домашнего сервера")
	}
	cert := state.PeerCertificates[0]
	now := time.Now()
	if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
		return [sha256.Size]byte{}, errors.New("срок действия сертификата домашнего сервера истёк или ещё не начался")
	}
	if err := cert.VerifyHostname(host); err != nil {
		return [sha256.Size]byte{}, err
	}
	return sha256.Sum256(cert.RawSubjectPublicKeyInfo), nil
}

var (
	errTOTPRequired     = errors.New("Введите код из приложения-аутентификатора")
	errAccountHTTPS     = errors.New("Для входа с паролем нужен защищённый адрес HTTPS из настроек LibreShelf")
	errAccountPin       = errors.New("Не удалось проверить ключ сервера. Проверьте адрес LibreShelf")
	errServerKeyChanged = errors.New("Ключ сервера отличается от сохранённого. Проверьте сервер LibreShelf на компьютере")
)

func (p *pairing) useSavedPin(saved pairing) error {
	if saved.origin == nil || saved.origin.String() != p.origin.String() || saved.pin == "" {
		return nil
	}
	if p.pin != "" && p.pin != saved.pin {
		return errServerKeyChanged
	}
	p.pin = saved.pin
	return nil
}

func trustAccountServer(ctx context.Context, client *http.Client, pair pairing) (pairing, error) {
	if pair.origin == nil || pair.origin.Scheme != "https" {
		return pairing{}, errAccountHTTPS
	}
	if pair.pin != "" {
		if !validFingerprint(pair.pin) {
			return pairing{}, errAccountPin
		}
		return pair, nil
	}
	ctxProbe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	dial := new(net.Dialer).DialContext
	if transport, ok := client.Transport.(*http.Transport); ok && transport.DialContext != nil {
		dial = transport.DialContext
	}
	raw, err := dial(ctxProbe, "tcp", pair.origin.Host)
	if err != nil {
		return pairing{}, errors.New("Не удалось открыть защищённое соединение. Проверьте адрес и сеть Wi-Fi")
	}
	// При первом подключении ключ получают отдельным рукопожатием TLS без передачи пароля.
	conn := tls.Client(raw, &tls.Config{ServerName: pair.origin.Hostname(), MinVersion: tls.VersionTLS12, InsecureSkipVerify: true})
	err = conn.HandshakeContext(ctxProbe)
	state := conn.ConnectionState()
	_ = raw.Close()
	if err != nil {
		return pairing{}, errors.New("Сервер не ответил по HTTPS. Сверьте защищённый адрес в LibreShelf на компьютере")
	}
	pin, err := certificateFingerprint(pair.origin.Hostname(), state)
	if err != nil {
		return pairing{}, errors.New("Сертификат не подходит для этого адреса или даты. Сверьте адрес и время, затем повторите вход")
	}
	if err := ctx.Err(); err != nil {
		return pairing{}, err
	}
	pair.pin = hex.EncodeToString(pin[:])
	return pair, nil
}

type accountForm struct {
	Login    string `json:"login,omitempty"`
	Nickname string `json:"nickname,omitempty"`
	Email    string `json:"email,omitempty"`
	Password string `json:"password"`
	Code     string `json:"code,omitempty"`
	Invite   string `json:"invite,omitempty"`
}

func (form accountForm) validate(needsCode bool) error {
	if form.Invite == "" && strings.TrimSpace(form.Login) == "" {
		return errors.New("Введите никнейм или почту")
	}
	if form.Invite != "" && (strings.TrimSpace(form.Nickname) == "" || strings.TrimSpace(form.Email) == "") {
		return errors.New("Введите никнейм и почту для регистрации")
	}
	if form.Password == "" || len(form.Password) > 512 {
		return errors.New("Введите пароль учётной записи")
	}
	code := strings.TrimSpace(form.Code)
	if (needsCode || code != "") && (len(code) != 6 || strings.ContainsFunc(code, func(r rune) bool { return r < '0' || r > '9' })) {
		return errors.New("Введите шестизначный код из приложения-аутентификатора")
	}
	return nil
}

func authenticate(ctx context.Context, client *http.Client, pair pairing, form accountForm) (pairing, error) {
	if pair.origin == nil || pair.origin.Scheme != "https" {
		return pairing{}, errAccountHTTPS
	}
	if !validFingerprint(pair.pin) {
		return pairing{}, errAccountPin
	}
	if err := form.validate(false); err != nil {
		return pairing{}, err
	}
	form.Login, form.Code = strings.TrimSpace(form.Login), strings.TrimSpace(form.Code)
	path := "/api/v1/auth/login"
	if form.Invite != "" {
		path = "/api/v1/auth/register"
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	data, err := json.Marshal(form)
	if err != nil {
		return pairing{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, pair.origin.String()+path, bytes.NewReader(data))
	if err != nil {
		return pairing{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-LibreShelf-Client", "android")
	secure := pairingClient(client, pair)
	secure.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer secure.CloseIdleConnections()
	res, err := secure.Do(req)
	if err != nil {
		if errors.Is(err, errServerKeyChanged) {
			return pairing{}, errServerKeyChanged
		}
		return pairing{}, errors.New("Защищённое подключение не установлено. Проверьте адрес сервера и сеть Wi-Fi")
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests {
		return pairing{}, errors.New("Слишком много попыток. Повторите вход позже")
	}
	var result struct {
		Token   string `json:"token"`
		Code    string `json:"code"`
		Error   string `json:"error"`
		Profile struct {
			ID string `json:"id"`
		} `json:"profile"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 8192)).Decode(&result) != nil {
		return pairing{}, errors.New("Сервер не ответил на запрос входа")
	}
	if res.StatusCode == http.StatusUnauthorized && result.Code == "totp_required" {
		return pairing{}, errTOTPRequired
	}
	if res.StatusCode == http.StatusUnauthorized && result.Code == "invalid_credentials" && form.Code != "" {
		return pairing{}, errors.New("Не удалось войти. Проверьте пароль и введите актуальный одноразовый код")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 || !validToken(result.Token) || result.Profile.ID == "" || len(result.Profile.ID) > 64 || strings.ContainsAny(result.Profile.ID, `/\`) {
		if result.Error != "" {
			return pairing{}, errors.New(result.Error)
		}
		return pairing{}, errors.New("Проверьте данные учётной записи и приглашение")
	}
	pair.accountID, pair.token, pair.invite = result.Profile.ID, result.Token, ""
	return pair, nil
}
