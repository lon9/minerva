package observability_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/observability"
)

// TestBuildInfoVersion_returnsNonEmptyString proves BuildInfoVersion never
// panics or returns an empty string, whatever runtime/debug.ReadBuildInfo()
// reports in the test binary - the exact value (a VCS revision under `go
// build`, "unknown" under `go test`/`go run`) is runtime-environment
// dependent and not itself the contract (design doc 3章: Config.ServiceVersion
// comes from debug.ReadBuildInfo() rather than ldflags injection).
func TestBuildInfoVersion_returnsNonEmptyString(t *testing.T) {
	// Act
	version := observability.BuildInfoVersion()

	// Assert
	if version == "" {
		t.Fatal("expected a non-empty version string, got \"\"")
	}
}
