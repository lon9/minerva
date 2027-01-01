package clusters_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

func (f *fakeAdmin) SetClusterState(_ context.Context, r *projectv1.SetClusterStateRequest) (*projectv1.SetClusterStateResponse, error) {
	f.gotClusterState = r
	return &projectv1.SetClusterStateResponse{Cluster: &projectv1.ClusterInfo{ClusterId: r.GetClusterId(), State: r.GetState()}}, nil
}

func (f *fakeAdmin) UpdateClusterLimits(_ context.Context, r *projectv1.UpdateClusterLimitsRequest) (*projectv1.UpdateClusterLimitsResponse, error) {
	f.gotClusterLimits = r
	return &projectv1.UpdateClusterLimitsResponse{Cluster: &projectv1.ClusterInfo{ClusterId: r.GetClusterId()}}, nil
}

func (f *fakeAdmin) RecordClusterVerification(_ context.Context, r *projectv1.RecordClusterVerificationRequest) (*projectv1.RecordClusterVerificationResponse, error) {
	f.gotClusterVerification = r
	return &projectv1.RecordClusterVerificationResponse{Cluster: &projectv1.ClusterInfo{ClusterId: r.GetClusterId(), Verified: true}}, nil
}

func TestClustersSetState_SendsTheStateAfterYes(t *testing.T) {
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// The state is accepted in any case.
	err := execCommand(t, f, stdout, "clusters", "set-state", "w1", "active", "--yes")

	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if got := admin.gotClusterState; got.GetClusterId() != "w1" || got.GetState() != "ACTIVE" {
		t.Errorf("request = %v", got)
	}
	if !strings.Contains(stdout.String(), "ACTIVE") {
		t.Errorf("output = %q", stdout.String())
	}
}

// activate is the last step of adding a cluster (ADR-0147): only the state
// changes.
func TestClustersActivate_SetsTheClusterActive(t *testing.T) {
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	err := execCommand(t, f, stdout, "clusters", "activate", "w1", "--yes")

	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if got := admin.gotClusterState; got.GetClusterId() != "w1" || got.GetState() != "ACTIVE" {
		t.Errorf("request = %v", got)
	}
	if admin.gotClusterLimits != nil || admin.gotClusterVerification != nil {
		t.Error("activate changed more than the state")
	}
}

func TestClustersChanges_NeedConfirmationWithoutATerminal(t *testing.T) {
	commands := map[string][]string{
		"set-state":           {"clusters", "set-state", "w1", "DRAINING"},
		"activate":            {"clusters", "activate", "w1"},
		"set-limits":          {"clusters", "set-limits", "w1", "--capacity-units", "10"},
		"record-verification": {"clusters", "record-verification", "w1", "--fingerprint", "abc"},
	}
	for name, args := range commands {
		t.Run(name, func(t *testing.T) {
			admin := &fakeAdmin{}
			f, stdout := newTestFactory(t, admin)

			err := execCommand(t, f, stdout, args...)

			if err == nil {
				t.Fatalf("ran without --yes:\n%s", stdout.String())
			}
			if admin.gotClusterState != nil || admin.gotClusterLimits != nil || admin.gotClusterVerification != nil {
				t.Error("the change was sent without confirmation")
			}
		})
	}
}

func TestClustersSetLimits_SendsOnlyTheGivenFlags(t *testing.T) {
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	err := execCommand(t, f, stdout, "clusters", "set-limits", "w1", "--placement-units", "0", "--function-capacity", "30", "-y")

	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	got := admin.gotClusterLimits
	if paths := got.GetUpdateMask().GetPaths(); !slices.Equal(paths, []string{"placement_units", "function_capacity"}) {
		t.Errorf("update_mask = %v, want only placement_units and function_capacity", paths)
	}
	// 0 is a value (stop placing here): only the mask tells it from a line left out.
	if r := got.GetResource(); r.GetPlacementUnits() != 0 || r.GetFunctionCapacity() != 30 || r.GetCapacityUnits() != 0 || r.GetFunctionPlacement() != 0 {
		t.Errorf("resource = %v, want placement_units=0 and function_capacity=30 only", r)
	}
}

func TestClustersSetLimits_RefusesNoFlags(t *testing.T) {
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	err := execCommand(t, f, stdout, "clusters", "set-limits", "w1", "-y")

	if err == nil || admin.gotClusterLimits != nil {
		t.Fatalf("err = %v, request = %v; want an error and nothing sent", err, admin.gotClusterLimits)
	}
}

func TestClustersRecordVerification_SendsTheFingerprint(t *testing.T) {
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	err := execCommand(t, f, stdout, "clusters", "record-verification", "w1", "--fingerprint", "abc", "-y")

	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if got := admin.gotClusterVerification; got.GetClusterId() != "w1" || got.GetConnectionFingerprint() != "abc" {
		t.Errorf("request = %v", got)
	}
}

func TestClustersList_PrintsRegisteredClusters(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{clusters: []*projectv1.ClusterInfo{{
		ClusterId: "cluster-a", State: "ACTIVE", PlacementUnits: 41, CapacityUnits: 52,
		ReservedUnits: 13, ReservedFunctions: 7, FunctionPlacement: 24, FunctionCapacity: 31,
	}}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "clusters", "list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	for _, want := range []string{
		"cluster-a", "ACTIVE", "PLACEMENT_UNITS", "41", "52", "13",
		"VERIFIED", "RESERVED_FUNCTIONS", "7", "FUNCTION_PLACEMENT", "24", "FUNCTION_CAPACITY", "31",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}
