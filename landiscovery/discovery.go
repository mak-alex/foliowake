// Package landiscovery обнаруживает LibreShelf в пределах частной сети без передачи учётных данных.
package landiscovery

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"slices"
	"time"
)

const (
	port       = 7410
	signature  = "LibreShelf\x01"
	nonceStart = len(signature) + 1
	portsStart = nonceStart + 16
	packetSize = portsStart + 4
)

// Server хранит адрес ответа и номера слушателей HTTP и HTTPS.
type Server struct {
	HTTP       netip.AddrPort
	SecurePort uint16
}

// Advertise принимает запросы, пока работает соответствующий TCP-сервер.
func Advertise(ctx context.Context, httpAddr, httpsAddr netip.AddrPort) (*net.UDPConn, error) {
	var config net.ListenConfig
	listener, err := config.ListenPacket(ctx, "udp4", "0.0.0.0:7410")
	if err != nil {
		return nil, err
	}
	conn := listener.(*net.UDPConn)
	bound := httpAddr.Addr().Unmap()
	var prefixes []netip.Prefix
	var refresh time.Time
	go respond(ctx, conn, httpAddr.Port(), httpsAddr.Port(), func(peer netip.AddrPort) bool {
		if time.Now().After(refresh) {
			prefixes = localPrefixes(bound)
			refresh = time.Now().Add(5 * time.Second)
		}
		if !localPeer(peer.Addr(), prefixes) {
			return false
		}
		if bound.IsUnspecified() {
			return true
		}
		// Для выбранного интерфейса адрес ответа должен совпадать с адресом TCP.
		route, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(peer))
		if err != nil {
			return false
		}
		defer route.Close()
		return route.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap() == bound
	})
	return conn, nil
}

func respond(ctx context.Context, conn *net.UDPConn, httpPort, securePort uint16, allowed func(netip.AddrPort) bool) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	var data [packetSize + 1]byte
	for {
		n, source, err := conn.ReadFromUDPAddrPort(data[:])
		if err != nil || ctx.Err() != nil {
			return
		}
		if n != packetSize || string(data[:len(signature)]) != signature || data[len(signature)] != 0 ||
			binary.BigEndian.Uint32(data[portsStart:packetSize]) != 0 || !allowed(source) {
			continue
		}
		data[len(signature)] = 1
		binary.BigEndian.PutUint16(data[portsStart:], httpPort)
		binary.BigEndian.PutUint16(data[portsStart+2:], securePort)
		_, _ = conn.WriteToUDPAddrPort(data[:n], source)
	}
}

// Find выполняет один поиск с ограничением времени, адресатов и числа ответов.
func Find(ctx context.Context, prefixes []netip.Prefix) ([]Server, error) {
	if len(prefixes) == 0 {
		prefixes = localPrefixes(netip.IPv4Unspecified())
	}
	targets := make([]netip.AddrPort, 0, 17)
	for _, prefix := range prefixes {
		if !prefix.IsValid() || !prefix.Addr().Is4() || !prefix.Addr().IsPrivate() || prefix.Bits() >= 31 {
			continue
		}
		target := netip.AddrPortFrom(broadcast(prefix), port)
		if !slices.Contains(targets, target) {
			targets = append(targets, target)
			if len(targets) == 16 {
				break
			}
		}
	}
	if len(targets) == 0 {
		return nil, nil
	}
	targets = append(targets, netip.AddrPortFrom(netip.AddrFrom4([4]byte{255, 255, 255, 255}), port))
	return find(ctx, targets, func(from netip.AddrPort) bool {
		return from.Port() == port && localPeer(from.Addr(), prefixes)
	})
}

func find(ctx context.Context, targets []netip.AddrPort, allowed func(netip.AddrPort) bool) ([]Server, error) {
	ctx, cancel := context.WithTimeout(ctx, 1300*time.Millisecond)
	defer cancel()
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	var query [packetSize]byte
	copy(query[:], signature)
	if _, err := rand.Read(query[nonceStart:portsStart]); err != nil {
		return nil, err
	}
	var sendErr error
	sent := false
	for _, target := range targets {
		_, sendErr = conn.WriteToUDPAddrPort(query[:], target)
		sent = sent || sendErr == nil
	}
	if !sent {
		return nil, sendErr
	}
	query[len(signature)] = 1
	found := make([]Server, 0, 2)
	var response [packetSize + 1]byte
	for len(found) < 8 {
		n, from, err := conn.ReadFromUDPAddrPort(response[:])
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
				return nil, err
			}
			break
		}
		if n != packetSize || !slices.Equal(response[:portsStart], query[:portsStart]) || !allowed(from) {
			continue
		}
		server := Server{
			HTTP:       netip.AddrPortFrom(from.Addr().Unmap(), binary.BigEndian.Uint16(response[portsStart:])),
			SecurePort: binary.BigEndian.Uint16(response[portsStart+2:]),
		}
		if server.HTTP.Port() != 0 && !slices.ContainsFunc(found, func(existing Server) bool { return existing.HTTP == server.HTTP }) {
			found = append(found, server)
		}
	}
	slices.SortFunc(found, func(a, b Server) int { return a.HTTP.Compare(b.HTTP) })
	return found, nil
}

func localPrefixes(bound netip.Addr) []netip.Prefix {
	addresses, _ := net.InterfaceAddrs()
	var result []netip.Prefix
	for _, address := range addresses {
		prefix, err := netip.ParsePrefix(address.String())
		if err == nil && prefix.Addr().Is4() && prefix.Addr().IsPrivate() && prefix.Bits() < 31 &&
			(bound.IsUnspecified() || prefix.Addr() == bound) {
			result = append(result, prefix.Masked())
		}
	}
	return result
}

func localPeer(address netip.Addr, prefixes []netip.Prefix) bool {
	address = address.Unmap()
	if !address.Is4() || !address.IsPrivate() {
		return false
	}
	for _, prefix := range prefixes {
		if prefix.Contains(address) && prefix.Bits() < 31 &&
			address != prefix.Masked().Addr() && address != broadcast(prefix) {
			return true
		}
	}
	return false
}

func broadcast(prefix netip.Prefix) netip.Addr {
	bytes := prefix.Masked().Addr().As4()
	address := binary.BigEndian.Uint32(bytes[:])
	binary.BigEndian.PutUint32(bytes[:], address|(^uint32(0)>>prefix.Bits()))
	return netip.AddrFrom4(bytes)
}
