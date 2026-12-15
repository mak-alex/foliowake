package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"libreshelf/web"
)

var errSecureShareOwner = errors.New("Не удалось подтвердить защищённое подключение. Откройте QR владельца в настройках LibreShelf на компьютере")

func (s *readerSession) secureShareOwner(ctx context.Context) (pairing, *http.Client, error) {
	p := s.pair
	if p.origin == nil || p.accountID != "" || p.device || !validToken(p.token) || s.client == nil {
		return pairing{}, nil, errSecureShareOwner
	}
	if p.origin.Scheme == "https" && validFingerprint(p.pin) {
		return p, s.client, nil
	}
	target, err := parsePairing(accountSetupAddress(p.origin), "")
	if err != nil || p.origin.Scheme != "http" || p.pin != "" || target.origin.Scheme != "https" {
		return pairing{}, nil, errSecureShareOwner
	}
	pin, err := verifyOwnerProof(ctx, s.client, target.origin, p.token)
	if err != nil {
		return pairing{}, nil, errSecureShareOwner
	}
	p.origin, p.pin = target.origin, pin
	return p, pairingClient(s.client, p), nil
}

func verifyOwnerProof(ctx context.Context, base *http.Client, address *url.URL, token string) (string, error) {
	secret, valid := web.DecodeMobileOwnerProofValue(token)
	transport, standard := base.Transport.(*http.Transport)
	if !valid || !standard {
		return "", errSecureShareOwner
	}
	var nonce [sha256.Size]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", errSecureShareOwner
	}
	host := address.Hostname()
	challenge := *address
	challenge.Path = web.MobileOwnerProofPath
	challenge.RawQuery = "nonce=" + base64.RawURLEncoding.EncodeToString(nonce[:])
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, challenge.String(), nil)
	if err != nil {
		return "", errSecureShareOwner
	}
	anonymous := transport.Clone()
	anonymous.Proxy = nil
	anonymous.TLSClientConfig = &tls.Config{
		ServerName: host, MinVersion: tls.VersionTLS12,
		// Доверие к конкретному ключу устанавливается только после проверки одноразового ответа.
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			_, err := certificateFingerprint(host, state)
			return err
		},
	}
	client := &http.Client{Transport: anonymous, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	response, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.TLS == nil {
		return "", errSecureShareOwner
	}
	spki, certErr := certificateFingerprint(host, *response.TLS)
	body, bodyErr := io.ReadAll(io.LimitReader(response.Body, web.MobileOwnerProofEncodedSize+1))
	proof, valid := web.DecodeMobileOwnerProofValue(string(body))
	expected := web.MobileOwnerProof(secret, nonce, spki)
	if certErr != nil || bodyErr != nil || !valid || !hmac.Equal(proof[:], expected[:]) {
		return "", errSecureShareOwner
	}
	return hex.EncodeToString(spki[:]), nil
}
