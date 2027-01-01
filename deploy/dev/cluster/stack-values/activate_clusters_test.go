package stackvalues_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A workload-only cluster registers as STANDBY (ADR-0146), so bootstrap.sh
// activates the dev ones; otherwise no Project is ever placed on them.
func TestActivateDevCluster(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	script, err := filepath.Abs("../activate-clusters.sh")
	if err != nil {
		t.Fatal(err)
	}
	const clusters = `[{"clusterId":"default","state":"ACTIVE","connectionFingerprint":"aaa"},
		{"clusterId":"wl2","state":"STATE","connectionFingerprint":"bbb"}]`
	tests := []struct {
		name, id, state string
		wantCalls       []string
		wantErr         bool
	}{
		{"a standby cluster is checked in and activated", "wl2", "STANDBY", []string{
			"clusters record-verification wl2 --fingerprint bbb --yes",
			"clusters set-state wl2 ACTIVE --yes",
		}, false},
		{"an active cluster is left alone", "wl2", "ACTIVE", nil, false},
		{"a cluster the developer drained stays drained", "wl2", "DRAINING", nil, false},
		{"an unregistered cluster is an error", "wl3", "STANDBY", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange: op answers the list and records every other call.
			calls := filepath.Join(t.TempDir(), "calls")
			harness := `set -euo pipefail
op() { if [ "$*" = "clusters list -o json" ]; then printf '%s' "$CLUSTERS"; else echo "$*" >>"$CALLS"; fi; }
. "$1"
activate_dev_cluster "$2"`
			cmd := exec.Command("bash", "-c", harness, "bash", script, tt.id)
			cmd.Env = append(os.Environ(), "CALLS="+calls, "CLUSTERS="+strings.Replace(clusters, `"STATE"`, `"`+tt.state+`"`, 1))

			// Act
			out, err := cmd.CombinedOutput()

			// Assert
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, want error %v\n%s", err, tt.wantErr, out)
			}
			recorded, _ := os.ReadFile(calls)
			if got, want := strings.TrimSpace(string(recorded)), strings.Join(tt.wantCalls, "\n"); got != want {
				t.Errorf("calls = %q, want %q", got, want)
			}
		})
	}
}
