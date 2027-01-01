package cmdutil

import "testing"

func TestPublicURL(t *testing.T) {
	tests := []struct {
		name     string
		port     string
		hostname string
		want     string
	}{
		{"empty hostname has no URL", "", "", ""},
		{"empty hostname ignores the port", "9443", "", ""},
		{"defaults to https on the standard port", "", "web.apps.example.com", "https://web.apps.example.com"},
		{"appends the configured port", "9443", "web.apps.localtest.me", "https://web.apps.localtest.me:9443"},
		{"ignores a non-numeric port", "abc", "web.apps.example.com", "https://web.apps.example.com"},
		{"ignores an out-of-range port", "70000", "web.apps.example.com", "https://web.apps.example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(EnvAppsPort, tt.port)

			if got := PublicURL(tt.hostname); got != tt.want {
				t.Errorf("PublicURL(%q) = %q, want %q", tt.hostname, got, tt.want)
			}
		})
	}
}
