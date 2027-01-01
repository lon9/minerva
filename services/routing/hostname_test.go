package routing

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func newTestPolicy() HostnamePolicy {
	return HostnamePolicy{
		AppsBaseDomain:  "apps.minerva.example",
		ReservedDomains: []string{"console.minerva.example", "registry.minerva.example"},
	}
}

func TestHostnamePolicy_NormalizeAccepts(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain subdomain", "www.example.com", "www.example.com"},
		{"apex", "example.com", "example.com"},
		{"uppercase is lowered", "WWW.Example.COM", "www.example.com"},
		{"trailing dot is stripped", "www.example.com.", "www.example.com"},
		{"idn becomes punycode", "例え.jp", "xn--r8jz45g.jp"},
		{"surrounding spaces are trimmed", "  www.example.com ", "www.example.com"},
		{"private suffix hosting is a normal registrable name", "foo.github.io", "foo.github.io"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			p := newTestPolicy()

			// Act
			got, err := p.Normalize(tt.in)

			// Assert
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestHostnamePolicy_NormalizeRejects(t *testing.T) {
	longLabel := strings.Repeat("a", 64) + ".example.com"
	longName := strings.Repeat("a.", 127) + "com"
	tests := []struct {
		name string
		in   string
	}{
		{"empty", ""},
		{"wildcard", "*.example.com"},
		{"ipv4 literal", "192.0.2.1"},
		{"ipv6 literal", "[2001:db8::1]"},
		{"ipv6 bare", "2001:db8::1"},
		{"public suffix itself", "com"},
		{"multi-label public suffix", "co.uk"},
		{"single label", "localhost"},
		{"underscore", "a_b.example.com"},
		{"space inside", "a b.example.com"},
		{"traefik rule injection", "a`) || Host(`b.example.com"},
		{"path", "example.com/x"},
		{"port", "example.com:443"},
		{"scheme", "https://example.com"},
		{"leading hyphen label", "-a.example.com"},
		{"trailing hyphen label", "a-.example.com"},
		{"empty label", "a..example.com"},
		{"label over 63", longLabel},
		{"name over 253", longName},
		{"apps base domain itself", "apps.minerva.example"},
		{"under apps base domain", "foo.apps.minerva.example"},
		{"under a cluster subdomain of apps", "foo.c1.apps.minerva.example"},
		{"reserved exact", "console.minerva.example"},
		{"under reserved", "x.registry.minerva.example"},
		{"reserved is case insensitive", "CONSOLE.minerva.example"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newTestPolicy()

			_, err := p.Normalize(tt.in)

			require.ErrorIs(t, err, ErrInvalidHostname)
		})
	}
}

func TestHostnamePolicy_NormalizeDoesNotRejectLookalikeOfAppsDomain(t *testing.T) {
	p := newTestPolicy()

	got, err := p.Normalize("notapps.minerva.example")

	require.NoError(t, err)
	require.Equal(t, "notapps.minerva.example", got)
}
