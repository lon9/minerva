// Package netguard decides whether an address may be reached on behalf of a
// tenant. Every outbound SSRF guard shares it so that they cannot drift apart.
package netguard

import "net/netip"

var (
	nat64Prefix  = netip.MustParsePrefix("64:ff9b::/96")
	sixToFour    = netip.MustParsePrefix("2002::/16")
	nonPublicNet = []netip.Prefix{
		netip.MustParsePrefix("100.64.0.0/10"), // CGNAT, includes cloud metadata
		netip.MustParsePrefix("192.0.0.0/24"),  // IETF protocol assignments
		netip.MustParsePrefix("198.18.0.0/15"), // benchmarking
		netip.MustParsePrefix("64:ff9b:1::/48"),
	}
)

// IsPublic reports whether a is publicly routable: not loopback, link-local,
// private, CGNAT, reserved, multicast or unspecified. An IPv6 address that
// translates to IPv4 (mapped, NAT64, 6to4) is judged by the IPv4 address.
func IsPublic(a netip.Addr) bool {
	a = embeddedIPv4(a.WithZone("").Unmap())
	if !a.IsValid() || a.IsUnspecified() || a.IsLoopback() || a.IsPrivate() ||
		a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast() || a.IsMulticast() {
		return false
	}
	for _, p := range nonPublicNet {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// embeddedIPv4 returns the IPv4 address a translation prefix carries, or a
// itself.
func embeddedIPv4(a netip.Addr) netip.Addr {
	switch {
	case nat64Prefix.Contains(a):
		b := a.As16()
		return netip.AddrFrom4([4]byte(b[12:16]))
	case sixToFour.Contains(a):
		b := a.As16()
		return netip.AddrFrom4([4]byte(b[2:6]))
	}
	return a
}
