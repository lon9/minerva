package project

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/db/projectrepo"
)

func TestParseClusters_AppliesDefaultsAndReadsEveryField(t *testing.T) {
	raw := `[
	  {"id":"default","arch":"amd64","api_server_url":"https://a.example:6443","oidc_issuer":"https://oidc.a.example","jwks_url":"https://oidc.a.example/jwks"},
	  {"id":"cluster-b","arch":"arm64","capacity_units":1000}
	]`

	got, err := ParseClusters(raw)
	if err != nil {
		t.Fatalf("ParseClusters: %v", err)
	}

	want := []projectrepo.Cluster{
		{ID: "default", Arch: "amd64", APIServerURL: "https://a.example:6443", OIDCIssuer: "https://oidc.a.example", JWKSURL: "https://oidc.a.example/jwks",
			PlacementUnits: 40000, CapacityUnits: 50000, FunctionPlacement: 2400, FunctionCapacity: 3000},
		{ID: "cluster-b", Arch: "arm64",
			PlacementUnits: 800, CapacityUnits: 1000, FunctionPlacement: 2400, FunctionCapacity: 3000},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("ParseClusters = %+v, want %+v", got, want)
	}
}

// An omitted placement line is derived from its reservation line, so lowering
// only the reservation line never produces an invalid pair (ADR-0146).
func TestParseClusters_Lines(t *testing.T) {
	tests := []struct {
		name   string
		fields string
		want   [4]int // placement, capacity, function placement, function capacity
	}{
		{"all omitted", ``, [4]int{40000, 50000, 2400, 3000}},
		{"explicit", `,"placement_units":7,"capacity_units":9,"function_placement":2,"function_capacity":3`, [4]int{7, 9, 2, 3}},
		{"equal lines", `,"placement_units":9,"capacity_units":9,"function_placement":3,"function_capacity":3`, [4]int{9, 9, 3, 3}},
		{"capacities only", `,"capacity_units":1000,"function_capacity":10`, [4]int{800, 1000, 8, 10}},
		{"placements only", `,"placement_units":100,"function_placement":5`, [4]int{100, 50000, 5, 3000}},
		{"derived placement is rounded down", `,"capacity_units":9,"function_capacity":4`, [4]int{7, 9, 3, 4}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseClusters(`[{"id":"a","arch":"amd64"` + tt.fields + `}]`)
			if err != nil {
				t.Fatalf("ParseClusters: %v", err)
			}
			lines := [4]int{got[0].PlacementUnits, got[0].CapacityUnits, got[0].FunctionPlacement, got[0].FunctionCapacity}
			if lines != tt.want {
				t.Fatalf("lines = %v, want %v", lines, tt.want)
			}
		})
	}
}

func TestParseClusters_EmptyInputYieldsNoClusters(t *testing.T) {
	got, err := ParseClusters("")
	if err != nil || len(got) != 0 {
		t.Fatalf("ParseClusters(\"\") = %+v, %v; want no clusters, nil", got, err)
	}
}

func TestParseClusters_RejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"malformed json", `[{`, "parse"},
		{"unknown field", `[{"id":"a","typo":1}]`, "typo"},
		{"missing id", `[{"arch":"amd64"}]`, "id is required"},
		{"duplicate id", `[{"id":"a","arch":"amd64"},{"id":"a","arch":"amd64"}]`, "duplicate"},
		{"id starts with a digit", `[{"id":"1a"}]`, "DNS-1035"},
		{"id has uppercase", `[{"id":"Cluster-A"}]`, "DNS-1035"},
		{"id has a dot", `[{"id":"a.b"}]`, "DNS-1035"},
		{"id ends with a hyphen", `[{"id":"a-"}]`, "DNS-1035"},
		{"id longer than 63 characters", `[{"id":"a` + strings.Repeat("b", 63) + `"}]`, "DNS-1035"},
		// The database owns the state (ADR-0146), so configuration cannot set it.
		{"state is no longer configurable", `[{"id":"a","arch":"amd64","state":"ACTIVE"}]`, "state"},
		{"negative capacity", `[{"id":"a","arch":"amd64","capacity_units":-1}]`, "capacity_units"},
		{"negative placement", `[{"id":"a","arch":"amd64","placement_units":-1}]`, "placement_units"},
		{"negative function capacity", `[{"id":"a","arch":"amd64","function_capacity":-1}]`, "function_capacity"},
		{"negative function placement", `[{"id":"a","arch":"amd64","function_placement":-1}]`, "function_placement"},
		{"placement above capacity", `[{"id":"a","arch":"amd64","placement_units":11,"capacity_units":10}]`, "placement_units 11 must not exceed capacity_units 10"},
		{"placement above the default capacity", `[{"id":"a","arch":"amd64","placement_units":50001}]`, "must not exceed capacity_units"},
		{"function placement above capacity", `[{"id":"a","arch":"amd64","function_placement":3001}]`, "must not exceed function_capacity"},
		{"non-http api server url", `[{"id":"a","arch":"amd64","api_server_url":"ftp://x"}]`, "api_server_url"},
		{"non-http jwks url", `[{"id":"a","arch":"amd64","jwks_url":"file:///x"}]`, "jwks_url"},
		{"missing arch", `[{"id":"a"}]`, "arch is required"},
		{"unknown arch", `[{"id":"a","arch":"linux/arm64"}]`, "arch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseClusters(tt.raw)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

type fakeClusterRegistrar struct {
	calls []string
	err   error
}

func (f *fakeClusterRegistrar) Register(_ context.Context, c projectrepo.Cluster) error {
	f.calls = append(f.calls, "register "+c.ID)
	return f.err
}

func (f *fakeClusterRegistrar) Drain(_ context.Context, id string) error {
	f.calls = append(f.calls, "drain "+id)
	return f.err
}

func TestSyncClusters_RegistersEveryClusterInOrder(t *testing.T) {
	repo := &fakeClusterRegistrar{}
	clusters := []projectrepo.Cluster{{ID: "a"}, {ID: "b"}}

	if err := SyncClusters(context.Background(), repo, clusters, false); err != nil {
		t.Fatalf("SyncClusters: %v", err)
	}
	if want := []string{"register a", "register b"}; !slices.Equal(repo.calls, want) {
		t.Fatalf("calls = %v, want %v", repo.calls, want)
	}
}

// A Platform with no workloads of its own drains the bundled cluster before it
// serves, so the first Project cannot be placed there.
func TestSyncClusters_DrainsTheUnusedDefaultClusterAfterRegistering(t *testing.T) {
	for name, clusters := range map[string][]projectrepo.Cluster{
		"listed": {{ID: "default"}}, "no clusters configured": nil,
	} {
		t.Run(name, func(t *testing.T) {
			repo := &fakeClusterRegistrar{}

			if err := SyncClusters(context.Background(), repo, clusters, true); err != nil {
				t.Fatalf("SyncClusters: %v", err)
			}

			if len(repo.calls) != len(clusters)+1 || repo.calls[len(repo.calls)-1] != "drain default" {
				t.Fatalf("calls = %v, want drain default last", repo.calls)
			}
		})
	}
}

func TestSyncClusters_StopsAtFirstError(t *testing.T) {
	boom := errors.New("boom")
	repo := &fakeClusterRegistrar{err: boom}

	err := SyncClusters(context.Background(), repo, []projectrepo.Cluster{{ID: "a"}, {ID: "b"}}, true)

	if !errors.Is(err, boom) || len(repo.calls) != 1 {
		t.Fatalf("err = %v after %v, want boom after 1 call", err, repo.calls)
	}
}
