package poll_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/sdk/go/internal/poll"
)

var rpcCodes = map[string]codes.Code{
	"unavailable":        codes.Unavailable,
	"deadline_exceeded":  codes.DeadlineExceeded,
	"resource_exhausted": codes.ResourceExhausted,
	"internal":           codes.Internal,
}

// Golden fixtures shared with the other SDK languages (sdk/testdata/poll.json).
func TestGolden_Poll(t *testing.T) {
	var fixture struct {
		Cases []struct {
			Name       string   `json:"name"`
			IntervalMs int      `json:"intervalMs"`
			DoneValues []string `json:"doneValues"`
			Steps      []struct {
				Value string `json:"value"`
				Error string `json:"error"`
				Code  string `json:"code"`
			} `json:"steps"`
			Expect struct {
				Value *string `json:"value"`
				Gets  int     `json:"gets"`
				Error bool    `json:"error"`
			} `json:"expect"`
		} `json:"cases"`
	}
	data, err := os.ReadFile("../../../testdata/poll.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			// Arrange
			gets := 0
			get := func(context.Context) (string, error) {
				step := tc.Steps[gets]
				gets++
				if step.Error != "" {
					if step.Code == "" {
						return "", errors.New(step.Error)
					}
					code, ok := rpcCodes[step.Code]
					if !ok {
						t.Fatalf("unknown code %q in the fixture", step.Code)
					}
					return "", status.Error(code, step.Error)
				}
				return step.Value, nil
			}
			done := func(v string) bool {
				for _, d := range tc.DoneValues {
					if v == d {
						return true
					}
				}
				return false
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			// Act
			v, err := poll.Until(ctx, time.Duration(tc.IntervalMs)*time.Millisecond, get, done)

			// Assert
			if (err != nil) != tc.Expect.Error || gets != tc.Expect.Gets {
				t.Fatalf("err=%v gets=%d; want error=%v gets=%d", err, gets, tc.Expect.Error, tc.Expect.Gets)
			}
			if tc.Expect.Value != nil && v != *tc.Expect.Value {
				t.Errorf("value = %q, want %q", v, *tc.Expect.Value)
			}
		})
	}
}
