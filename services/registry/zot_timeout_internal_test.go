package registry

import (
	"testing"
	"time"
)

type noSigner struct{ tokenSigner }

// A stalled zot must be answered with its reason and trace id before the CLI gives up on the
// call, which it does after 30 seconds (IMP-45).
func TestNewZotClient_givesUpBeforeTheCaller(t *testing.T) {
	// Act
	c, err := NewZotClient("http://zot.registry.svc:5000", noSigner{}, nil)

	// Assert
	if err != nil {
		t.Fatalf("NewZotClient: %v", err)
	}
	if c.http.Timeout != 20*time.Second {
		t.Errorf("timeout = %v, want 20s", c.http.Timeout)
	}
}
