package dial

import "testing"

func TestParseEndpoint_picksTransportByScheme(t *testing.T) {
	tests := []struct {
		name     string
		endpoint string
		target   string
		useTLS   bool
		wantErr  bool
	}{
		{name: "bare host:port stays plaintext", endpoint: "localhost:8000", target: "localhost:8000"},
		{name: "gRPC resolver target is kept", endpoint: "passthrough:///bufnet", target: "passthrough:///bufnet"},
		{name: "dns target is kept", endpoint: "dns:///traefik.traefik.svc:8000", target: "dns:///traefik.traefik.svc:8000"},
		{name: "http scheme is plaintext", endpoint: "http://localhost:8000", target: "localhost:8000"},
		{name: "https defaults to 443", endpoint: "https://api.example.com", target: "api.example.com:443", useTLS: true},
		{name: "https keeps its port", endpoint: "https://api.example.com:8443/", target: "api.example.com:8443", useTLS: true},
		{name: "https IPv6 without a port", endpoint: "https://[::1]", target: "[::1]:443", useTLS: true},
		{name: "https with a path is refused", endpoint: "https://api.example.com/iam", wantErr: true},
		{name: "https without a host is refused", endpoint: "https://", wantErr: true},
		{name: "https with userinfo is refused", endpoint: "https://u:p@api.example.com", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target, useTLS, err := parseEndpoint(tt.endpoint)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseEndpoint(%q) = %q, %v; want an error", tt.endpoint, target, useTLS)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseEndpoint(%q): %v", tt.endpoint, err)
			}
			if target != tt.target || useTLS != tt.useTLS {
				t.Errorf("parseEndpoint(%q) = %q, tls=%v; want %q, tls=%v", tt.endpoint, target, useTLS, tt.target, tt.useTLS)
			}
		})
	}
}
