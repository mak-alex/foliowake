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
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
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
	secret, valid := web.DecodeMobileOwnerProofValue(p.token)
	host, hostErr := netip.ParseAddr(p.origin.Hostname())
	port, portErr := strconv.Atoi(p.origin.Port())
	transport, standard := s.client.Transport.(*http.Transport)
	if p.origin.Scheme != "http" || p.pin != "" || !valid || hostErr != nil || !host.Is4() || !host.IsPrivate() ||
		portErr != nil || port < 1 || port >= 65535 || !standard {
		return pairing{}, nil, errSecureShareOwner
	}
	var nonce [sha256.Size]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return pairing{}, nil, errSecureShareOwner
	}
	address := url.URL{Scheme: "https", Host: net.JoinHostPort(host.String(), strconv.Itoa(port+1))}
	challenge := address
	challenge.Path = web.MobileOwnerProofPath
	challenge.RawQuery = "nonce=" + base64.RawURLEncoding.EncodeToString(nonce[:])
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, challenge.String(), nil)
	if err != nil {
		return pairing{}, nil, errSecureShareOwner
	}
	anonymous := transport.Clone()
	anonymous.Proxy = nil
	anonymous.TLSClientConfig = &tls.Config{
		ServerName: host.String(), MinVersion: tls.VersionTLS12,
		// Доверие к конкретному ключу устанавливается только после проверки одноразового ответа.
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			_, err := certificateFingerprint(host.String(), state)
			return err
		},
	}
	client := &http.Client{Transport: anonymous, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	response, err := client.Do(req)
	if err != nil {
		return pairing{}, nil, errSecureShareOwner
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.TLS == nil {
		return pairing{}, nil, errSecureShareOwner
	}
	spki, certErr := certificateFingerprint(host.String(), *response.TLS)
	body, bodyErr := io.ReadAll(io.LimitReader(response.Body, web.MobileOwnerProofEncodedSize+1))
	proof, valid := web.DecodeMobileOwnerProofValue(string(body))
	expected := web.MobileOwnerProof(secret, nonce, spki)
	if certErr != nil || bodyErr != nil || !valid || !hmac.Equal(proof[:], expected[:]) {
		return pairing{}, nil, errSecureShareOwner
	}
	p.origin = &address
	p.pin = hex.EncodeToString(spki[:])
	return p, pairingClient(s.client, p), nil
}
