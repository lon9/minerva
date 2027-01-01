package routing

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"fmt"
	"strings"
)

const (
	tokenBytes           = 32 // 256 bit (ADR-0104 1.)
	challengeLabel       = "_minerva-challenge"
	challengeValuePrefix = "minerva-verification="
)

var tokenEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewVerificationToken returns a fresh per-domain ownership token: 256 random
// bits, base32 without padding.
func NewVerificationToken() (string, error) {
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("routing: generate verification token: %w", err)
	}
	return tokenEncoding.EncodeToString(b), nil
}

// ChallengeRecord returns the name and TXT value the domain owner must publish
// for hostname.
func ChallengeRecord(hostname, token string) (name, value string) {
	return challengeLabel + "." + hostname, challengeValuePrefix + token
}

// TokenMatches reports whether any TXT record carries the token. The
// comparison is constant time so response timing does not leak the token.
func TokenMatches(records []string, token string) bool {
	want := []byte(challengeValuePrefix + token)
	matched := 0
	for _, r := range records {
		if !strings.HasPrefix(r, challengeValuePrefix) {
			continue
		}
		matched |= subtle.ConstantTimeCompare([]byte(r), want)
	}
	return matched == 1
}
