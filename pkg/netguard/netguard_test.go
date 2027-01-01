package netguard_test

import (
	"net/netip"
	"testing"

	"github.com/lon9/minerva/pkg/netguard"
)

func TestIsPublic(t *testing.T) {
	tests := map[string]bool{
		"93.184.216.34":   true,
		"2606:4700::1111": true,
		"127.0.0.1":       false,
		"::1":             false,
		"10.1.2.3":        false,
		"192.168.0.1":     false,
		"172.16.0.1":      false,
		"169.254.169.254": false,
		"100.64.0.1":      false,
		"192.0.0.1":       false,
		"198.18.0.1":      false,
		"0.0.0.0":         false,
		"224.0.0.1":       false,
		"fe80::1":         false,
		"fe80::1%eth0":    false,
		"::ffff:10.0.0.1": false,
		// NAT64 (RFC 6052): judged by the IPv4 address it carries, so DNS64
		// answers for public hosts keep working.
		"64:ff9b::a9fe:a9fe": false, // 169.254.169.254
		"64:ff9b::a00:1":     false, // 10.0.0.1
		"64:ff9b::5db8:d822": true,  // 93.184.216.34
		"64:ff9b:1::5db8:1":  false, // local-use NAT64 (RFC 8215)
		// 6to4 (RFC 3056) carries the IPv4 address in bytes 2..5.
		"2002:7f00:1::1":    false, // 127.0.0.1
		"2002:a00:1::1":     false, // 10.0.0.1
		"2002:5db8:d822::1": true,  // 93.184.216.34
	}
	for in, want := range tests {
		if got := netguard.IsPublic(netip.MustParseAddr(in)); got != want {
			t.Errorf("IsPublic(%s) = %v, want %v", in, got, want)
		}
	}
	if netguard.IsPublic(netip.Addr{}) {
		t.Error("IsPublic(zero Addr) = true, want false")
	}
}
