package mobilehost

import (
	"errors"
	"net"
	"net/netip"
)

func connectedLANPrefix(address string) (netip.Prefix, error) {
	local, err := netip.ParseAddr(address)
	if err != nil || !local.Is4() || !local.IsPrivate() {
		return netip.Prefix{}, errors.New("для чтения по HTTP укажите частный IPv4-адрес сетевого интерфейса")
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return netip.Prefix{}, err
	}
	var subnet netip.Prefix
	for _, item := range interfaces {
		if item.Flags&net.FlagUp == 0 || item.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addresses, err := item.Addrs()
		if err != nil {
			return netip.Prefix{}, err
		}
		for _, address := range addresses {
			prefix, err := netip.ParsePrefix(address.String())
			if err != nil || prefix.Addr() != local {
				continue
			}
			prefix = prefix.Masked()
			if !prefix.Addr().IsPrivate() || subnet.IsValid() && subnet != prefix {
				return netip.Prefix{}, errors.New("не удалось определить единственную частную подсеть для чтения по HTTP")
			}
			subnet = prefix
		}
	}
	if !subnet.IsValid() {
		return netip.Prefix{}, errors.New("адрес чтения по HTTP отсутствует на подключённом сетевом интерфейсе")
	}
	return subnet, nil
}
