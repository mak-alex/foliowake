package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	nearbyALPN        = "foliowake-book/1"
	nearbyInviteTTL   = 2 * time.Minute
	nearbyTransferTTL = 6 * time.Minute
	nearbyHandshake   = 5 * time.Second
	nearbySend        = byte(1)
	nearbyReceive     = byte(2)
)

var (
	errNearbyInvite = errors.New("приглашение передачи недействительно или истекло")
	errNearbyBusy   = errors.New("на устройстве уже идёт передача книги")
	errNearbyTrust  = errors.New("не удалось проверить ключ устройства из приглашения")
	errNearbyRole   = errors.New("для передачи выберите отправителя и получателя")
)

type nearbyBookAction struct {
	SendBookID string
	Offered    func()
	// Accept решает, сохранять ли предложенную книгу, и завершается при отмене ctx.
	Accept func(context.Context, nearbyBookOffer) bool
	// Progress вызывается в задаче передачи и не должен ждать действий пользователя.
	Progress func(nearbyBookProgress)
}

func (a nearbyBookAction) role() (byte, error) {
	switch {
	case validBookID(a.SendBookID) && a.Accept == nil:
		return nearbySend, nil
	case a.SendBookID == "" && a.Accept != nil:
		return nearbyReceive, nil
	default:
		return 0, errNearbyRole
	}
}

type nearbyBookResult struct {
	// На принимающей стороне ID остаётся доступен, если финальный ответ не дошёл до отправителя.
	BookID    string
	Duplicate bool
}

type nearbyBookOutcome struct {
	Result nearbyBookResult
	Err    error
}

type nearbyBookInvite struct {
	address netip.AddrPort
	pin     [sha256.Size]byte
	secret  [32]byte
	role    byte
	expires time.Time
}

func (i nearbyBookInvite) link() string {
	u := url.URL{Scheme: "foliowake", Host: "transfer", RawQuery: url.Values{
		"address": {i.address.String()},
		"pin":     {hex.EncodeToString(i.pin[:])},
		"code":    {base64.RawURLEncoding.EncodeToString(i.secret[:])},
		"role":    {strconv.Itoa(int(i.role))},
		"expires": {strconv.FormatInt(i.expires.Unix(), 10)},
	}.Encode()}
	return u.String()
}

func parseNearbyBookInvite(raw string, now time.Time) (nearbyBookInvite, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) > 512 || strings.ContainsRune(raw, '#') {
		return nearbyBookInvite{}, errNearbyInvite
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "foliowake" || u.Host != "transfer" || u.User != nil || u.Path != "" {
		return nearbyBookInvite{}, errNearbyInvite
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q) != 5 || len(q["address"]) != 1 || len(q["pin"]) != 1 ||
		len(q["code"]) != 1 || len(q["role"]) != 1 || len(q["expires"]) != 1 {
		return nearbyBookInvite{}, errNearbyInvite
	}
	var invite nearbyBookInvite
	invite.address, err = netip.ParseAddrPort(q.Get("address"))
	if err != nil || !nearbyIPv4(invite.address.Addr()) || invite.address.Port() == 0 || !validFingerprint(q.Get("pin")) {
		return nearbyBookInvite{}, errNearbyInvite
	}
	pin, _ := hex.DecodeString(q.Get("pin"))
	copy(invite.pin[:], pin)
	secret, err := base64.RawURLEncoding.Strict().DecodeString(q.Get("code"))
	if err != nil || len(secret) != len(invite.secret) {
		return nearbyBookInvite{}, errNearbyInvite
	}
	copy(invite.secret[:], secret)
	switch q.Get("role") {
	case "1":
		invite.role = nearbySend
	case "2":
		invite.role = nearbyReceive
	default:
		return nearbyBookInvite{}, errNearbyInvite
	}
	expiry, err := strconv.ParseInt(q.Get("expires"), 10, 64)
	invite.expires = time.Unix(expiry, 0)
	if err != nil || !now.Before(invite.expires) || invite.expires.After(now.Add(2*nearbyInviteTTL)) {
		return nearbyBookInvite{}, errNearbyInvite
	}
	return invite, nil
}

func nearbyIPv4(addr netip.Addr) bool {
	return addr.Is4() && (addr.IsPrivate() || addr.IsLoopback())
}

func (s *readerSession) beginNearbyBook(ctx context.Context) (context.Context, func(), error) {
	if s.local == nil || s.ctx.Err() != nil {
		return nil, nil, errors.New("локальная библиотека недоступна")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !s.nearbyTransfer.CompareAndSwap(false, true) {
		return nil, nil, errNearbyBusy
	}
	ctx, cancel := context.WithTimeout(ctx, nearbyTransferTTL)
	stop := context.AfterFunc(s.ctx, cancel)
	return ctx, func() {
		stop()
		cancel()
		s.nearbyTransfer.Store(false)
	}, nil
}

func (s *readerSession) hostBookTransfer(ctx context.Context, address netip.Addr, action nearbyBookAction) (string, <-chan nearbyBookOutcome, error) {
	role, err := action.role()
	if err != nil {
		return "", nil, err
	}
	if !nearbyIPv4(address) {
		return "", nil, errors.New("выберите IPv4-адрес устройства в локальной сети")
	}
	ctx, release, err := s.beginNearbyBook(ctx)
	if err != nil {
		return "", nil, err
	}
	now := time.Now()
	invite := nearbyBookInvite{role: role, expires: now.Add(nearbyInviteTTL)}
	cert, pin, err := nearbyCertificate(address, now, now.Add(nearbyTransferTTL))
	if err != nil {
		release()
		return "", nil, err
	}
	invite.pin = pin
	rand.Read(invite.secret[:])
	lc := net.ListenConfig{}
	listener, err := lc.Listen(ctx, "tcp4", netip.AddrPortFrom(address, 0).String())
	if err != nil {
		release()
		return "", nil, err
	}
	tcp := listener.(*net.TCPListener)
	invite.address = netip.AddrPortFrom(address, uint16(tcp.Addr().(*net.TCPAddr).Port))
	outcome := make(chan nearbyBookOutcome, 1)
	go func() {
		defer close(outcome)
		result, err := s.acceptNearbyBook(ctx, tcp, invite, cert, action)
		release()
		outcome <- nearbyBookOutcome{Result: result, Err: err}
	}()
	return invite.link(), outcome, nil
}

func (s *readerSession) acceptNearbyBook(ctx context.Context, listener *net.TCPListener, invite nearbyBookInvite, cert tls.Certificate, action nearbyBookAction) (nearbyBookResult, error) {
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	defer listener.Close()
	_ = listener.SetDeadline(invite.expires)
	config := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, NextProtos: []string{nearbyALPN}}
	for {
		raw, err := listener.AcceptTCP()
		if err != nil {
			if ctx.Err() != nil {
				return nearbyBookResult{}, ctx.Err()
			}
			return nearbyBookResult{}, errNearbyInvite
		}
		if !nearbyIPv4(raw.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()) {
			_ = raw.Close()
			continue
		}
		conn := tls.Server(raw, config)
		deadline := minTime(invite.expires, time.Now().Add(nearbyHandshake))
		handshake, cancel := context.WithDeadline(ctx, deadline)
		_ = raw.SetDeadline(deadline)
		stopPeer := context.AfterFunc(ctx, func() { _ = raw.Close() })
		err = conn.HandshakeContext(handshake)
		if err == nil && conn.ConnectionState().NegotiatedProtocol == nearbyALPN {
			err = readNearbyClaim(conn, invite)
		} else {
			err = errNearbyInvite
		}
		cancel()
		if err != nil || !time.Now().Before(invite.expires) {
			stopPeer()
			_ = raw.Close()
			continue
		}
		_ = listener.Close()
		_ = raw.SetDeadline(time.Time{})
		defer stopPeer()
		defer raw.Close()
		wire := nearbyWire{conn}
		if err := wire.sendStatus(nearbyOK); err != nil {
			return nearbyBookResult{}, nearbyError(ctx, err)
		}
		return s.runNearbyBook(ctx, wire, action)
	}
}

func (s *readerSession) joinBookTransfer(ctx context.Context, link string, action nearbyBookAction) (nearbyBookResult, error) {
	invite, err := parseNearbyBookInvite(link, time.Now())
	if err != nil {
		return nearbyBookResult{}, err
	}
	role, err := action.role()
	if err != nil || role == invite.role {
		return nearbyBookResult{}, errNearbyRole
	}
	ctx, release, err := s.beginNearbyBook(ctx)
	if err != nil {
		return nearbyBookResult{}, err
	}
	defer release()
	handshake, cancel := context.WithDeadline(ctx, minTime(invite.expires, time.Now().Add(nearbyHandshake)))
	defer cancel()
	raw, err := new(net.Dialer).DialContext(handshake, "tcp4", invite.address.String())
	if err != nil {
		return nearbyBookResult{}, nearbyError(ctx, err)
	}
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()
	host := invite.address.Addr().String()
	conn := tls.Client(raw, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS13, NextProtos: []string{nearbyALPN},
		// QR содержит ключ конкретного краткоживущего устройства.
		InsecureSkipVerify: true, VerifyConnection: func(state tls.ConnectionState) error {
			pin, err := certificateFingerprint(host, state)
			if err != nil || subtle.ConstantTimeCompare(pin[:], invite.pin[:]) != 1 || state.NegotiatedProtocol != nearbyALPN {
				return errNearbyTrust
			}
			return nil
		},
	})
	if err := conn.HandshakeContext(handshake); err != nil {
		if errors.Is(err, errNearbyTrust) {
			return nearbyBookResult{}, errNearbyTrust
		}
		return nearbyBookResult{}, nearbyError(ctx, err)
	}
	wire := nearbyWire{conn}
	var claim [33]byte
	claim[0] = role
	copy(claim[1:], invite.secret[:])
	if err := wire.write(claim[:]); err != nil {
		return nearbyBookResult{}, nearbyError(ctx, err)
	}
	if err := wire.expectStatus(nearbyHandshake); err != nil {
		return nearbyBookResult{}, nearbyError(ctx, err)
	}
	return s.runNearbyBook(ctx, wire, action)
}

func nearbyCertificate(address netip.Addr, now, expiry time.Time) (tls.Certificate, [sha256.Size]byte, error) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, [sha256.Size]byte{}, err
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		return tls.Certificate{}, [sha256.Size]byte{}, err
	}
	template := &x509.Certificate{NotBefore: now.Add(-nearbyInviteTTL), NotAfter: expiry,
		IPAddresses: []net.IP{net.IP(address.AsSlice())}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	return tls.Certificate{Certificate: [][]byte{cert}, PrivateKey: private}, sha256.Sum256(der), err
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
