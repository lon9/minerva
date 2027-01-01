package workloadid_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/workloadid"
)

// dns1035Label is the K8s Service-name rule (starts with a lowercase letter).
var dns1035Label = regexp.MustCompile(`^[a-z]([-a-z0-9]*[a-z0-9])?$`)

func TestNew_ProducesDNS1035LabelWithinBudgetForEveryKind(t *testing.T) {
	for _, kind := range []workloadid.Kind{workloadid.Application, workloadid.Release, workloadid.Build, workloadid.Function, workloadid.FunctionVersion, workloadid.Database, workloadid.GitCredential} {
		t.Run(string(kind), func(t *testing.T) {
			// Act
			id := workloadid.New(kind)

			// Assert
			if !dns1035Label.MatchString(id) {
				t.Fatalf("New(%q) = %q, not a DNS-1035 label", kind, id)
			}
			if !strings.HasPrefix(id, string(kind)+"-") {
				t.Fatalf("New(%q) = %q, want prefix %q", kind, id, string(kind)+"-")
			}
			// Deployment name is <application-id>-<release-id>; it must stay a label (<=63).
			if got := len(workloadid.New(workloadid.Application)) + 1 + len(workloadid.New(workloadid.Release)); got > 63 {
				t.Fatalf("<application-id>-<release-id> is %d chars, want <= 63", got)
			}
		})
	}
}

func TestNew_ReturnsDistinctIDs(t *testing.T) {
	// Arrange
	seen := map[string]bool{}

	// Act & Assert
	for i := range 1000 {
		id := workloadid.New(workloadid.Application)
		if seen[id] {
			t.Fatalf("duplicate id %q after %d draws", id, i)
		}
		seen[id] = true
	}
}

func TestValid_AcceptsOnlyWellFormedIDsOfTheGivenKind(t *testing.T) {
	cases := []struct {
		name string
		kind workloadid.Kind
		in   string
		want bool
	}{
		{"generated id", workloadid.Application, workloadid.New(workloadid.Application), true},
		{"wrong kind prefix", workloadid.Release, "app-abcdefghij", false},
		{"function id", workloadid.Function, workloadid.New(workloadid.Function), true},
		{"function version id", workloadid.FunctionVersion, workloadid.New(workloadid.FunctionVersion), true},
		{"function id is not a function version", workloadid.FunctionVersion, "fn-abcdefghij", false},
		{"uppercase", workloadid.Application, "app-ABCDEFGHIJ", false},
		{"too short suffix", workloadid.Application, "app-abc", false},
		{"too long suffix", workloadid.Application, "app-abcdefghijk", false},
		{"illegal character", workloadid.Application, "app-abcdefghi_", false},
		{"empty", workloadid.Application, "", false},
		{"uuid", workloadid.Application, "0b8f2a4e-1c3d-4e5f-8a9b-0c1d2e3f4a5b", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := workloadid.Valid(tc.kind, tc.in); got != tc.want {
				t.Fatalf("Valid(%q, %q) = %v, want %v", tc.kind, tc.in, got, tc.want)
			}
		})
	}
}
