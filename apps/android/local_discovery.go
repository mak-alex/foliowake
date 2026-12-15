package main

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"libreshelf-android/internal/platformandroid"
	"libreshelf/landiscovery"
)

type lanSearch struct {
	pending, complete bool
	servers           []landiscovery.Server
}

func (a *mobileApp) discoverLAN() {
	session := a.session
	if session == nil || session.pair.origin != nil || a.lan.pending {
		return
	}
	a.lan.pending = true
	go func() {
		ctx, cancel := context.WithTimeout(session.ctx, 700*time.Millisecond)
		addresses, _ := platformandroid.LANPrefixes(ctx)
		cancel()
		var prefixes []netip.Prefix
		for _, address := range addresses {
			if prefix, err := netip.ParsePrefix(address); err == nil {
				prefixes = append(prefixes, prefix)
			}
		}
		servers, _ := landiscovery.Find(session.ctx, prefixes)
		mygo.RunOnMain(func() {
			if a.session != session {
				return
			}
			a.lan = lanSearch{complete: true, servers: servers}
			session.serverFound.Store(len(servers) > 0)
			session.setDiscoveredUpdateSource(servers)
			if setup := a.setup; setup != nil {
				setup.Update(func() {
					if a.setup == setup && a.session == session {
						a.prefillLAN()
					}
				})
			}
		})
	}()
}

func (s *readerSession) setDiscoveredUpdateSource(servers []landiscovery.Server) {
	var address netip.AddrPort
	for _, server := range servers {
		peer := server.HTTP
		if !peer.Addr().Is4() || !peer.Addr().IsPrivate() || peer.Port() == 0 {
			continue
		}
		if address.IsValid() && address != peer {
			s.discoveredAPK.Store(nil)
			return
		}
		address = peer
	}
	if !address.IsValid() {
		s.discoveredAPK.Store(nil)
		return
	}
	s.discoveredAPK.Store(&url.URL{Scheme: "http", Host: address.String()})
}

func lanURL(server landiscovery.Server, mode string) string {
	if mode == "token" || mode == "device" {
		return "http://" + server.HTTP.String()
	}
	if server.SecurePort != 0 {
		return "https://" + netip.AddrPortFrom(server.HTTP.Addr(), server.SecurePort).String()
	}
	return ""
}

func (a *mobileApp) prefillLAN() {
	if a.last.origin == nil && len(a.lan.servers) == 1 && strings.TrimSpace(a.address) == "" &&
		a.linked.origin == nil && !a.connecting {
		a.address = lanURL(a.lan.servers[0], a.mode)
	}
}

func (a *mobileApp) deviceSetupAddress(address string) string {
	ip, err := netip.ParseAddr(address)
	if err != nil || !ip.Is4() {
		return address
	}
	if a.last.origin != nil && a.last.origin.Hostname() == ip.String() {
		return a.last.origin.String()
	}
	for _, server := range a.lan.servers {
		if server.HTTP.Addr() == ip && server.SecurePort != 0 {
			return "https://" + netip.AddrPortFrom(ip, server.SecurePort).String()
		}
	}
	return netip.AddrPortFrom(ip, 7410).String()
}

func (a *mobileApp) accountLANOrigin(origin *url.URL) *url.URL {
	for _, server := range a.lan.servers {
		if server.HTTP.String() == origin.Host && server.SecurePort != 0 {
			return &url.URL{Scheme: "https", Host: netip.AddrPortFrom(server.HTTP.Addr(), server.SecurePort).String()}
		}
	}
	if a.last.origin != nil && a.last.origin.Scheme == "http" && a.last.origin.Host == origin.Host {
		secure, _ := url.Parse(accountSetupAddress(a.last.origin))
		return secure
	}
	if origin.Port() == "7410" {
		return &url.URL{Scheme: "https", Host: net.JoinHostPort(origin.Hostname(), "7411")}
	}
	return origin
}

func (a *mobileApp) changeLANMode(mode string) {
	if a.last.origin != nil || a.linked.origin != nil || a.address == "" {
		return
	}
	for _, server := range a.lan.servers {
		if a.address == lanURL(server, a.mode) {
			a.address, a.token = lanURL(server, mode), ""
			return
		}
	}
}

func (a *mobileApp) lanFields(c *ui.Context, tr func(string, string, string) string) {
	if a.last.origin != nil || a.linked.origin != nil {
		return
	}
	theme := c.Theme()
	switch {
	case a.lan.pending:
		ui.Text(c, tr("Ищем Foliowake в локальной сети…", "Looking for Foliowake on the local network…", "Foliowake жергілікті желіден ізделіп жатыр…")).TextColor(theme.TextMuted)
	case len(a.lan.servers) > 0:
		ui.Text(c, tr("Foliowake найден в домашней сети.", "Foliowake was found on the home network.", "Foliowake үй желісінен табылды.")).TextColor(theme.TextMuted)
		for _, server := range a.lan.servers {
			mode := a.mode
			address := lanURL(server, mode)
			if address == "" {
				mode = "token"
				address = lanURL(server, mode)
			}
			if address == a.address {
				continue
			}
			ui.Button(c, address).Disabled(a.connecting).OnClick(func() {
				a.address, a.mode, a.token = address, mode, ""
				if a.credentials.Invite != "" {
					a.credentials = accountForm{}
				}
				a.resetAccountCode()
			})
		}
	case a.lan.complete:
		ui.Text(c, tr("Сервер не найден. Можно ввести адрес или отсканировать QR-код.",
			"No server was found. Enter its address or scan a QR code.", "Сервер табылмады. Мекенжайын енгізіңіз немесе QR кодын сканерлеңіз.")).TextColor(theme.TextMuted)
	}
	ui.Button(c, tr("Найти в локальной сети", "Find on local network", "Жергілікті желіден іздеу")).Disabled(a.connecting || a.lan.pending).OnClick(a.discoverLAN)
}
