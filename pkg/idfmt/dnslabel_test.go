package idfmt

import (
	"strings"
	"testing"
)

func TestIsEnvironmentID(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"a", true},
		{"0a-b1", true},
		{strings.Repeat("a", MaxEnvironmentIDLength), true},
		{strings.Repeat("a", MaxEnvironmentIDLength+1), false},
		{"", false},
		{"-a", false},
		{"a-", false},
		{"A", false},
		{"a_b", false},
	}
	for _, c := range cases {
		if got := IsEnvironmentID(c.in); got != c.want {
			t.Errorf("IsEnvironmentID(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}
