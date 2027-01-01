package orchestrator

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckAPIServerExcluded(t *testing.T) {
	tests := []struct {
		name       string
		host       string
		configured []string
		wantErr    string
	}{
		{name: "a private ClusterIP is inside the built-in ranges", host: "https://10.96.0.1:443"},
		{name: "a bare host:port is accepted", host: "172.20.0.2:6443"},
		{name: "a public address outside every range is refused", host: "https://203.0.113.7:6443", wantErr: "203.0.113.7"},
		{name: "a public address the operator listed is accepted", host: "https://203.0.113.7:6443", configured: []string{"203.0.113.0/24"}},
		{name: "an IPv6 address outside every range is refused", host: "https://[2001:db8::1]:6443", wantErr: "2001:db8::1"},
		{name: "loopback is a host-run development kubeconfig, not what a Pod reaches", host: "https://127.0.0.1:41234"},
		{name: "a hostname cannot be judged without resolving it", host: "https://kubernetes.example.com:6443"},
		{name: "an empty host is a configuration error", host: "", wantErr: "empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			err := CheckAPIServerExcluded(tt.host, tt.configured)

			// Assert
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}
