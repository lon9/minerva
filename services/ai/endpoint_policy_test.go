package ai_test

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/ai"
)

// fakeResolver maps host names to fixed addresses; unknown hosts fail.
func fakeResolver(hosts map[string][]string) func(context.Context, string) ([]net.IP, error) {
	return func(_ context.Context, host string) ([]net.IP, error) {
		addrs, ok := hosts[host]
		if !ok {
			return nil, errors.New("no such host")
		}
		out := make([]net.IP, 0, len(addrs))
		for _, a := range addrs {
			out = append(out, net.ParseIP(a))
		}
		return out, nil
	}
}

// testPolicy is a strict policy whose resolver knows a public host and a few
// hostnames that point at internal addresses.
func testPolicy() ai.EndpointPolicy {
	return ai.EndpointPolicy{Resolver: fakeResolver(map[string][]string{
		"api.example.com":   {"93.184.216.34"},
		"example.com":       {"93.184.216.34"},
		"internal.example":  {"10.1.2.3"},
		"rebind.example":    {"93.184.216.34", "127.0.0.1"},
		"metadata.example":  {"169.254.169.254"},
		"v6-public.example": {"2606:4700::1111"},
		"v6-ula.example":    {"fd00::1"},
	})}
}

func TestEndpointPolicy_Check(t *testing.T) {
	tests := []struct {
		name    string
		policy  ai.EndpointPolicy
		url     string
		wantErr bool
	}{
		{name: "public https host", policy: testPolicy(), url: "https://api.example.com/v1"},
		{name: "public ipv6 host", policy: testPolicy(), url: "https://v6-public.example"},
		{name: "public ip literal", policy: testPolicy(), url: "https://93.184.216.34/v1"},
		{name: "http is refused", policy: testPolicy(), url: "http://api.example.com", wantErr: true},
		{name: "other schemes are refused", policy: testPolicy(), url: "ftp://api.example.com", wantErr: true},
		{name: "no scheme", policy: testPolicy(), url: "api.example.com/v1", wantErr: true},
		{name: "empty host", policy: testPolicy(), url: "https:///v1", wantErr: true},
		{name: "userinfo is refused", policy: testPolicy(), url: "https://user:pw@api.example.com", wantErr: true},
		{name: "loopback literal", policy: testPolicy(), url: "https://127.0.0.1", wantErr: true},
		{name: "ipv6 loopback literal", policy: testPolicy(), url: "https://[::1]", wantErr: true},
		{name: "private literal", policy: testPolicy(), url: "https://192.168.0.5", wantErr: true},
		{name: "metadata literal", policy: testPolicy(), url: "https://169.254.169.254/latest", wantErr: true},
		{name: "unspecified literal", policy: testPolicy(), url: "https://0.0.0.0", wantErr: true},
		{name: "ipv4-mapped loopback", policy: testPolicy(), url: "https://[::ffff:127.0.0.1]", wantErr: true},
		{name: "hostname resolving to private", policy: testPolicy(), url: "https://internal.example", wantErr: true},
		{name: "hostname resolving to metadata", policy: testPolicy(), url: "https://metadata.example", wantErr: true},
		{name: "one internal address among public ones", policy: testPolicy(), url: "https://rebind.example", wantErr: true},
		{name: "ipv6 unique local", policy: testPolicy(), url: "https://v6-ula.example", wantErr: true},
		{name: "unresolvable host", policy: testPolicy(), url: "https://nope.example", wantErr: true},
		{
			name:   "dev exception allows http loopback",
			policy: ai.EndpointPolicy{AllowInsecure: true, Resolver: testPolicy().Resolver},
			url:    "http://127.0.0.1:11434/v1",
		},
		{
			name:   "dev exception allows private hostname",
			policy: ai.EndpointPolicy{AllowInsecure: true, Resolver: testPolicy().Resolver},
			url:    "https://internal.example",
		},
		{
			name:    "dev exception still requires a scheme and host",
			policy:  ai.EndpointPolicy{AllowInsecure: true, Resolver: testPolicy().Resolver},
			url:     "127.0.0.1:11434",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			err := tt.policy.Check(context.Background(), tt.url)

			// Assert
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}
