package cmdutil

import "testing"

func TestRoundQuantity(t *testing.T) {
	if got := RoundQuantity(0.30000000000000004); got != "0.3" {
		t.Errorf("RoundQuantity = %q, want 0.3", got)
	}
	if got := RoundQuantity(1234); got != "1234" {
		t.Errorf("RoundQuantity = %q, want 1234", got)
	}
}
