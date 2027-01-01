package caller

import (
	"testing"

	"connectrpc.com/connect/v2"
)

func TestRequireClusterOf(t *testing.T) {
	trusted := func(name, group string) Caller {
		return Caller{IsTrustedSystemService: true, ServiceName: name, ServiceGroup: group}
	}
	tests := []struct {
		name      string
		caller    Caller
		service   string
		clusterID string
		want      bool
	}{
		{"platform-side service name is trusted for every cluster", trusted("build", "build"), "build", "wl2", true},
		{"cluster-scoped name matches its own cluster", trusted("build-wl2", "build"), "build", "wl2", true},
		{"cluster-scoped name is refused for another cluster", trusted("build-wl2", "build"), "build", "wl3", false},
		{"a prefix of the cluster id is not the cluster", trusted("build-wl2", "build"), "build", "wl20", false},
		{"a group-only account has no cluster and is refused", trusted("", "build"), "build", "wl2", false},
		{"another service's name is refused", trusted("storage", "storage"), "build", "wl2", false},
		{"an untrusted caller is refused", Caller{ServiceName: "build"}, "build", "wl2", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.caller.RequireClusterOf(tt.service, tt.clusterID)
			if (err == nil) != tt.want {
				t.Fatalf("RequireClusterOf() = %v, want allowed=%v", err, tt.want)
			}
			if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
				t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
			}
		})
	}
}
