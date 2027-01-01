package metering

import "testing"

func TestQuantityCell(t *testing.T) {
	tests := map[string]string{
		"0.30000000000000004": "0.3",
		"1234":                "1234",
		"abc":                 "abc",
		"123456789012345678":  "123456789012345678",
	}
	for in, want := range tests {
		if got := quantityCell(in); got != want {
			t.Errorf("quantityCell(%q) = %q, want %q", in, got, want)
		}
	}
}
