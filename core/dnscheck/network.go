package dnscheck

import (
	"net"
	"net/netip"
	"sort"
	"strings"
)

// LocalNetwork — отпечаток локальной сети: адреса поднятых интерфейсов, кроме интерфейса
// JetBox (skip) и петли. Смена отпечатка (офис → дом, другой Wi-Fi) — повод перепроверить DNS:
// туннель при этом может остаться Connected. Берутся IPv4; IPv6 — только если IPv4 нет (временные
// адреса IPv6 меняются сами по себе). Ошибка — пусто.
func LocalNetwork(skip string) string {
	ifs, err := net.Interfaces()
	if err != nil {
		return ""
	}
	return fingerprint(ifs, skip, func(i net.Interface) []net.Addr {
		a, _ := i.Addrs()
		return a
	})
}

func fingerprint(ifs []net.Interface, skip string, addrs func(net.Interface) []net.Addr) string {
	var v4, v6 []string
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || strings.EqualFold(i.Name, skip) {
			continue
		}
		for _, a := range addrs(i) {
			p, err := netip.ParsePrefix(a.String())
			if err != nil {
				continue
			}
			ip := p.Addr().Unmap()
			if ip.IsLinkLocalUnicast() || ip.IsLoopback() || ip.IsUnspecified() {
				continue
			}
			if ip.Is4() {
				v4 = append(v4, i.Name+"="+ip.String())
			} else {
				v6 = append(v6, i.Name+"="+ip.String())
			}
		}
	}
	if len(v4) == 0 {
		v4 = v6
	}
	sort.Strings(v4)
	return strings.Join(v4, ",")
}
