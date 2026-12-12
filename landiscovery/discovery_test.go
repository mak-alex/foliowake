package landiscovery

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestDiscoveryRespondsWithActualPorts(t *testing.T) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	target := conn.LocalAddr().(*net.UDPAddr).AddrPort()
	ctx, cancel := context.WithTimeout(t.Context(), 160*time.Millisecond)
	defer cancel()
	go respond(ctx, conn, 5681, 6704, func(peer netip.AddrPort) bool { return peer.Addr().IsLoopback() })
	found, err := find(ctx, []netip.AddrPort{target, target}, func(peer netip.AddrPort) bool { return peer == target })
	if err != nil || len(found) != 1 || found[0].HTTP.String() != "127.0.0.1:5681" || found[0].SecurePort != 6704 {
		t.Fatalf("ожидался один ответ с адресом отправителя и портами TCP: %v, %v", found, err)
	}
}

func TestDiscoveryRejectsDifferentNonceAndOversizedReply(t *testing.T) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	target := conn.LocalAddr().(*net.UDPAddr).AddrPort()
	done := make(chan error, 1)
	go func() {
		var packet [packetSize + 1]byte
		_, peer, err := conn.ReadFromUDPAddrPort(packet[:])
		if err == nil {
			packet[len(signature)] = 1
			packet[nonceStart] ^= 0xff
			binary.BigEndian.PutUint16(packet[portsStart:], 6199)
			_, err = conn.WriteToUDPAddrPort(packet[:packetSize], peer)
		}
		if err == nil {
			packet[nonceStart] ^= 0xff
			_, err = conn.WriteToUDPAddrPort(packet[:], peer)
		}
		done <- err
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 160*time.Millisecond)
	defer cancel()
	found, err := find(ctx, []netip.AddrPort{target}, func(peer netip.AddrPort) bool { return peer == target })
	if err != nil || len(found) != 0 {
		t.Fatalf("ложное обнаружение сервера: %v, %v", found, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestDiscoveryChecksPrivateSubnet(t *testing.T) {
	prefix := netip.MustParsePrefix("192.168.20.46/23")
	if broadcast(prefix).String() != "192.168.21.255" {
		t.Fatal("широковещательный адрес должен учитывать фактическую маску")
	}
	for address, expected := range map[string]bool{
		"192.168.21.146": true,
		"192.168.20.19":  true,
		"192.168.20.0":   false,
		"192.168.21.255": false,
		"192.168.22.46":  false,
		"127.0.0.1":      false,
	} {
		if got := localPeer(netip.MustParseAddr(address), []netip.Prefix{prefix}); got != expected {
			t.Fatalf("проверка адреса %s: %t", address, got)
		}
	}
}
