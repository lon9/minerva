package tokenverify

import "testing"

func TestBearerToken(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		token string
		ok    bool
	}{
		{"canonical", "Bearer abc", "abc", true},
		{"lowercase scheme", "bearer abc", "abc", true},
		{"trims token", "Bearer  abc ", "abc", true},
		{"empty", "", "", false},
		{"other scheme", "Basic abc", "", false},
		{"no token", "Bearer", "", false},
		{"blank token", "Bearer  ", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token, ok := BearerToken(tc.in)
			if token != tc.token || ok != tc.ok {
				t.Fatalf("BearerToken(%q) = (%q, %v), want (%q, %v)", tc.in, token, ok, tc.token, tc.ok)
			}
		})
	}
}
