package secretbox_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/secretbox"
)

func TestAADIsDistinctForDistinctParts(t *testing.T) {
	long := strings.Repeat("x", 300) // length needs more than one uvarint byte
	cases := []struct {
		name string
		a, b []byte
	}{
		{"separator inside a part", secretbox.AAD("p", "a/b", "c"), secretbox.AAD("p", "a", "b/c")},
		{"parts moved across a boundary", secretbox.AAD("p", "ab", "c"), secretbox.AAD("p", "a", "bc")},
		{"split into more parts", secretbox.AAD("p", "ab"), secretbox.AAD("p", "a", "b")},
		{"trailing empty part", secretbox.AAD("p", "a"), secretbox.AAD("p", "a", "")},
		{"no parts and one empty part", secretbox.AAD("p"), secretbox.AAD("p", "")},
		{"order", secretbox.AAD("p", "a", "b"), secretbox.AAD("p", "b", "a")},
		{"purpose", secretbox.AAD("p", "a"), secretbox.AAD("q", "a")},
		{"purpose and first part", secretbox.AAD("pa", "b"), secretbox.AAD("p", "ab")},
		{"NUL inside a part", secretbox.AAD("p", "a\x00b"), secretbox.AAD("p", "a", "b")},
		{"long part", secretbox.AAD("p", long, "a"), secretbox.AAD("p", long+"a")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if bytes.Equal(tc.a, tc.b) {
				t.Fatalf("AAD collision: %q", tc.a)
			}
		})
	}
}

func TestAADIsStable(t *testing.T) {
	// Arrange: the encoding is part of the stored ciphertext's format.
	want := []byte("\x01p\x02ab\x00")

	// Act
	got := secretbox.AAD("p", "ab", "")

	// Assert
	if !bytes.Equal(got, want) {
		t.Fatalf("AAD = %q, want %q", got, want)
	}
}
