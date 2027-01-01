package routing

import (
	"encoding/base32"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewVerificationToken_is256BitBase32AndUnique(t *testing.T) {
	// Act
	a, err := NewVerificationToken()
	require.NoError(t, err)
	b, err := NewVerificationToken()
	require.NoError(t, err)

	// Assert
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(a)
	require.NoError(t, err)
	require.Len(t, raw, 32)
	require.NotEqual(t, a, b)
}

func TestChallengeRecord_buildsNameAndValue(t *testing.T) {
	name, value := ChallengeRecord("www.example.com", "TOKEN")

	require.Equal(t, "_minerva-challenge.www.example.com", name)
	require.Equal(t, "minerva-verification=TOKEN", value)
}

func TestTokenMatches(t *testing.T) {
	tests := []struct {
		name    string
		records []string
		want    bool
	}{
		{"exact match", []string{"minerva-verification=TOKEN"}, true},
		{"among other records", []string{"v=spf1 -all", "minerva-verification=TOKEN"}, true},
		{"other domain's token", []string{"minerva-verification=OTHER"}, false},
		{"prefix of token", []string{"minerva-verification=TOKE"}, false},
		{"token with suffix", []string{"minerva-verification=TOKENX"}, false},
		{"bare token without prefix", []string{"TOKEN"}, false},
		{"no records", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, TokenMatches(tt.records, "TOKEN"))
		})
	}
}
