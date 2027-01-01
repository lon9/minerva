package auditlog

import (
	"fmt"
	"strings"
	"testing"
)

func evt(id string, outcome Outcome) Event {
	return Event{ID: id, Outcome: outcome}
}

func ids(events []Event) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.ID
	}
	return out
}

func assertIDs(t *testing.T, got []Event, want ...string) {
	t.Helper()
	if fmt.Sprint(ids(got)) != fmt.Sprint(want) {
		t.Fatalf("ids = %v, want %v", ids(got), want)
	}
}

func TestEventApproxSizeGrowsWithEveryStringField(t *testing.T) {
	base := Event{}.approxSize()
	for name, e := range map[string]Event{
		"metadata": {Metadata: strings.Repeat("x", 500)},
		"actor id": {ActorID: strings.Repeat("x", 500)},
		"action":   {Action: strings.Repeat("x", 500)},
	} {
		if got := e.approxSize(); got < base+500 {
			t.Errorf("%s: approxSize = %d, want at least %d", name, got, base+500)
		}
	}
}

func TestIsPriorityMarksDeniedAndErrorOnly(t *testing.T) {
	cases := []struct {
		outcome Outcome
		want    bool
	}{
		{OutcomeSuccess, false},
		{OutcomeDenied, true},
		{OutcomeError, true},
		{"", false},
		{"bogus", false},
	}
	for _, tc := range cases {
		if got := isPriority(tc.outcome); got != tc.want {
			t.Errorf("isPriority(%q) = %v, want %v", tc.outcome, got, tc.want)
		}
	}
}
