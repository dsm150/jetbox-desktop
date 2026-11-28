package dnscheck

import (
	"net"
	"testing"
)

func TestFingerprint(t *testing.T) {
	cidr := func(s string) net.Addr {
		ip, n, _ := net.ParseCIDR(s)
		n.IP = ip
		return n
	}
	ifs := []net.Interface{
		{Name: "Wi-Fi", Flags: net.FlagUp},
		{Name: "JetBox", Flags: net.FlagUp},
		{Name: "lo", Flags: net.FlagUp | net.FlagLoopback},
		{Name: "eth1", Flags: 0},
	}
	addrs := map[string][]net.Addr{
		"Wi-Fi":  {cidr("192.168.1.23/24"), cidr("fe80::1/64"), cidr("2001:db8::5/64")},
		"JetBox": {cidr("100.64.0.9/16")},
		"lo":     {cidr("127.0.0.1/8")},
		"eth1":   {cidr("10.0.0.5/24")},
	}
	get := func(i net.Interface) []net.Addr { return addrs[i.Name] }
	if got := fingerprint(ifs, "jetbox", get); got != "Wi-Fi=192.168.1.23" {
		t.Fatalf("%q", got)
	}
	addrs["Wi-Fi"] = []net.Addr{cidr("fe80::1/64"), cidr("2001:db8::5/64")}
	if got := fingerprint(ifs, "JetBox", get); got != "Wi-Fi=2001:db8::5" {
		t.Fatalf("только v6: %q", got)
	}
	if LocalNetwork("JetBox") == "" {
		t.Log("у машины нет сети — отпечаток пуст")
	}
}
