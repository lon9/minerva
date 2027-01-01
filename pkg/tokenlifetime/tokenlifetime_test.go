package tokenlifetime

import (
	"encoding/base64"
	"fmt"
	"testing"
	"time"
)

func bearerWithExpiry(exp time.Time) string {
	payload := base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, `{"exp":%d}`, exp.Unix()))
	return "Bearer e30." + payload + ".sig"
}

func TestRemaining(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	const limit = 10 * time.Minute
	tests := []struct {
		name   string
		header string
		want   time.Duration
	}{
		{"ends when the token expires", bearerWithExpiry(now.Add(3 * time.Minute)), 3 * time.Minute},
		{"never outlives the limit", bearerWithExpiry(now.Add(time.Hour)), limit},
		{"ends at once on an expired token", bearerWithExpiry(now.Add(-time.Minute)), 0},
		{"uses the limit without a token", "", limit},
		{"uses the limit on an unreadable token", "Bearer x", limit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Remaining(tt.header, now, limit); got != tt.want {
				t.Fatalf("Remaining() = %v, want %v", got, tt.want)
			}
		})
	}
}
