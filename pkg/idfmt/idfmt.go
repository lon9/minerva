// Package idfmt validates the shape of identifiers used across the control
// plane's ingest and query paths.
package idfmt

import "unicode/utf8"

const (
	ulidLength  = 26
	ulidMaxHead = '7' // the first character carries 3 bits: a larger one overflows 128 bits
)

// IsULID reports whether s is a canonical ULID: 26 characters of the
// Crockford base32 alphabet (0-9 A-Z without I, L, O, U), uppercase.
func IsULID(s string) bool {
	if len(s) != ulidLength || s[0] > ulidMaxHead {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
		case c >= 'A' && c <= 'Z' && c != 'I' && c != 'L' && c != 'O' && c != 'U':
		default:
			return false
		}
	}
	return true
}

// TruncateUTF8 cuts s to at most max bytes without splitting a rune.
func TruncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
