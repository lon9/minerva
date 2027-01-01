package project_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/project"
)

type fakeClusterOperator struct {
	previous projectrepo.ClusterState
	err      error
	// calls records the mutations that reached the repository.
	states       []projectrepo.ClusterState
	limits       []projectrepo.ClusterLimits
	fingerprints []string
	removed      []string
}

func (f *fakeClusterOperator) SetState(_ context.Context, _ string, s projectrepo.ClusterState) (projectrepo.ClusterState, error) {
	f.states = append(f.states, s)
	return f.previous, f.err
}

func (f *fakeClusterOperator) UpdateLimits(_ context.Context, _ string, l projectrepo.ClusterLimits) (projectrepo.Cluster, error) {
	f.limits = append(f.limits, l)
	return projectrepo.Cluster{}, f.err
}

func (f *fakeClusterOperator) RecordVerification(_ context.Context, _, fingerprint string) (projectrepo.Cluster, error) {
	f.fingerprints = append(f.fingerprints, fingerprint)
	return projectrepo.Cluster{}, f.err
}

func (f *fakeClusterOperator) Remove(_ context.Context, id string) error {
	f.removed = append(f.removed, id)
	return f.err
}

func (f *fakeClusterOperator) mutations() int {
	return len(f.states) + len(f.limits) + len(f.fingerprints)
}

type clusterOpsHarness struct {
	server *project.PlatformServer
	ops    *fakeClusterOperator
	audit  *fakeAuditRecorder
}

func newClusterOpsHarness(t *testing.T, ops *fakeClusterOperator, opts ...project.PlatformOption) clusterOpsHarness {
	t.Helper()
	rec := &fakeAuditRecorder{}
	lister := &fakeClusterLister{
		clusters: []projectrepo.Cluster{{ID: "w1", Arch: "amd64", State: projectrepo.ClusterActive, CapacityUnits: 100}},
		reserved: map[string]projectrepo.ClusterUsage{"w1": {Units: 4, Functions: 1}},
	}
	opts = append([]project.PlatformOption{
		project.WithClusterLister(lister), project.WithClusterOperator(ops), project.WithPlatformAuditRecorder(rec),
	}, opts...)
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{}, opts...)
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	return clusterOpsHarness{server: srv, ops: ops, audit: rec}
}

// clusterMutations calls each of the three changing RPCs with a valid request.
func clusterMutations(t testing.TB, srv *project.PlatformServer) map[string]func(clusterID string, headers map[string]string) (*projectv1.ClusterInfo, error) {
	ctx := context.Background()
	capacity := int32(200)
	return map[string]func(string, map[string]string) (*projectv1.ClusterInfo, error){
		"SetClusterState": func(id string, h map[string]string) (*projectv1.ClusterInfo, error) {
			resp, err := srv.SetClusterState(connecttest.WithRequest(t, ctx, withHeaders(&projectv1.SetClusterStateRequest{ClusterId: id, State: "DRAINING"}, h)))
			if err != nil {
				return nil, err
			}
			return resp.GetCluster(), nil
		},
		"UpdateClusterLimits": func(id string, h map[string]string) (*projectv1.ClusterInfo, error) {
			resp, err := srv.UpdateClusterLimits(connecttest.WithRequest(t, ctx, withHeaders(&projectv1.UpdateClusterLimitsRequest{ClusterId: id, Resource: &projectv1.ClusterInfo{CapacityUnits: capacity}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"capacity_units"}}}, h)))
			if err != nil {
				return nil, err
			}
			return resp.GetCluster(), nil
		},
		"RecordClusterVerification": func(id string, h map[string]string) (*projectv1.ClusterInfo, error) {
			resp, err := srv.RecordClusterVerification(connecttest.WithRequest(t, ctx, withHeaders(&projectv1.RecordClusterVerificationRequest{ClusterId: id, ConnectionFingerprint: "abc"}, h)))
			if err != nil {
				return nil, err
			}
			return resp.GetCluster(), nil
		},
	}
}

func TestPlatformServer_ClusterMutations_ReturnTheClusterAndAudit(t *testing.T) {
	actions := map[string]string{
		"SetClusterState":           "project.clusters.stateChange",
		"UpdateClusterLimits":       "project.clusters.limitsUpdate",
		"RecordClusterVerification": "project.clusters.verificationRecord",
	}
	for name, action := range actions {
		t.Run(name, func(t *testing.T) {
			h := newClusterOpsHarness(t, &fakeClusterOperator{previous: projectrepo.ClusterActive})

			got, err := clusterMutations(t, h.server)[name]("w1", operatorHeaders())

			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if got.GetClusterId() != "w1" || got.GetReservedUnits() != 4 || got.GetReservedFunctions() != 1 {
				t.Errorf("cluster = %v, want w1 with its usage", got)
			}
			if h.ops.mutations() != 1 || len(h.audit.Events) != 1 {
				t.Fatalf("mutations = %d, audit events = %d, want 1 each", h.ops.mutations(), len(h.audit.Events))
			}
			e := h.audit.Events[0]
			if e.Action != action || e.ResourceType != "cluster" || e.ResourceID != "w1" || e.ActorType != auditlog.ActorOperator ||
				e.ActorID != "operator-1" || e.ProjectID != project.InternalProjectID || e.Outcome != auditlog.OutcomeSuccess {
				t.Errorf("event = %+v", e)
			}
		})
	}
}

// automationMutations are the changes the dedicated cluster automation may
// make (ADR-0147); the lines stay with a human Operator.
var automationMutations = map[string]string{
	"SetClusterState":           "project.clusters.stateChange",
	"RecordClusterVerification": "project.clusters.verificationRecord",
}

// Which trusted service gets through is PlatformBindingPolicy's decision; the
// handler admits a trusted service and audits it as what it is.
func TestPlatformServer_ClusterMutations_AdmitATrustedSystemServiceAndAuditItAsAServiceAccount(t *testing.T) {
	for name, action := range automationMutations {
		t.Run(name, func(t *testing.T) {
			h := newClusterOpsHarness(t, &fakeClusterOperator{previous: projectrepo.ClusterActive})

			_, err := clusterMutations(t, h.server)[name]("w1", trustedSystemServiceHeaders)

			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if h.ops.mutations() != 1 || len(h.audit.Events) != 1 {
				t.Fatalf("mutations = %d, audit events = %d, want 1 each", h.ops.mutations(), len(h.audit.Events))
			}
			e := h.audit.Events[0]
			if e.Action != action || e.ActorType != auditlog.ActorServiceAccount || e.ActorID != "application-sa" {
				t.Errorf("event = %+v", e)
			}
		})
	}
}

func TestPlatformServer_UpdateClusterLimits_DeniesATrustedSystemService(t *testing.T) {
	h := newClusterOpsHarness(t, &fakeClusterOperator{})

	_, err := clusterMutations(t, h.server)["UpdateClusterLimits"]("w1", trustedSystemServiceHeaders)

	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("code = %v (err %v), want permission_denied", connect.CodeOf(err), err)
	}
	if h.ops.mutations() != 0 {
		t.Error("the call reached the repository")
	}
}

func TestPlatformServer_ClusterMutations_DenyOtherCallers(t *testing.T) {
	callers := map[string]map[string]string{
		"nobody": {},
		"plain user": {
			forwardauth.HeaderPrincipalType: "user",
			forwardauth.HeaderPrincipalID:   "user-1",
		},
		"untrusted service account": {
			forwardauth.HeaderPrincipalType: "service_account",
			forwardauth.HeaderPrincipalID:   "tenant-sa",
		},
	}
	for who, headers := range callers {
		h := newClusterOpsHarness(t, &fakeClusterOperator{})
		for name, call := range clusterMutations(t, h.server) {
			_, err := call("w1", headers)

			if code := connect.CodeOf(err); code != connect.CodePermissionDenied && code != connect.CodeUnauthenticated {
				t.Errorf("%s by %s: code = %v (err %v), want denied", name, who, code, err)
			}
		}
		if h.ops.mutations() != 0 {
			t.Errorf("%s reached the repository", who)
		}
	}
}

func TestPlatformServer_ClusterMutations_MapRepositoryErrorsAndAuditTheFailure(t *testing.T) {
	tests := map[string]struct {
		err  error
		want connect.Code
	}{
		"unknown cluster": {projectrepo.ErrNotFound, connect.CodeNotFound},
		"transition":      {projectrepo.ErrClusterTransition, connect.CodeFailedPrecondition},
		"not verified":    {projectrepo.ErrClusterNotVerified, connect.CodeFailedPrecondition},
		"stale digest":    {projectrepo.ErrStaleFingerprint, connect.CodeFailedPrecondition},
		"bad lines":       {projectrepo.ErrInvalidClusterLimits, connect.CodeInvalidArgument},
		"concurrent":      {projectrepo.ErrClusterChanged, connect.CodeAborted},
		"anything else":   {errors.New("boom"), connect.CodeInternal},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := newClusterOpsHarness(t, &fakeClusterOperator{err: tt.err})
			for rpc, call := range clusterMutations(t, h.server) {
				_, err := call("w1", operatorHeaders())

				if connect.CodeOf(err) != tt.want {
					t.Errorf("%s: code = %v, want %v", rpc, connect.CodeOf(err), tt.want)
				}
				if tt.want == connect.CodeInternal && strings.Contains(err.Error(), "boom") {
					t.Errorf("%s: internal detail reached the caller: %v", rpc, err)
				}
			}
			for _, e := range h.audit.Events {
				if e.Outcome != auditlog.OutcomeError {
					t.Errorf("event %s outcome = %v, want error", e.Action, e.Outcome)
				}
			}
			if len(h.audit.Events) != 3 {
				t.Errorf("audit events = %d, want 3", len(h.audit.Events))
			}
		})
	}
}

func TestPlatformServer_ClusterMutations_RejectBadRequestsBeforeTheRepository(t *testing.T) {
	h := newClusterOpsHarness(t, &fakeClusterOperator{})
	ctx := context.Background()

	for name, call := range clusterMutations(t, h.server) {
		for _, id := range []string{"", "Not A Cluster"} {
			if _, err := call(id, operatorHeaders()); connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("%s(%q): code = %v, want invalid_argument", name, id, connect.CodeOf(err))
			}
		}
	}
	_, stateErr := h.server.SetClusterState(connecttest.WithRequest(t, ctx, withHeaders(&projectv1.SetClusterStateRequest{ClusterId: "w1", State: "PAUSED"}, operatorHeaders())))
	_, noLines := h.server.UpdateClusterLimits(connecttest.WithRequest(t, ctx, withHeaders(&projectv1.UpdateClusterLimitsRequest{ClusterId: "w1"}, operatorHeaders())))
	_, otherField := h.server.UpdateClusterLimits(connecttest.WithRequest(t, ctx, withHeaders(&projectv1.UpdateClusterLimitsRequest{
		ClusterId: "w1", Resource: &projectv1.ClusterInfo{State: "ACTIVE"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"state"}}}, operatorHeaders())))
	_, unknownPath := h.server.UpdateClusterLimits(connecttest.WithRequest(t, ctx, withHeaders(&projectv1.UpdateClusterLimitsRequest{
		ClusterId: "w1", Resource: &projectv1.ClusterInfo{}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"nope"}}}, operatorHeaders())))
	_, noDigest := h.server.RecordClusterVerification(connecttest.WithRequest(t, ctx, withHeaders(&projectv1.RecordClusterVerificationRequest{ClusterId: "w1"}, operatorHeaders())))

	for name, err := range map[string]error{"unknown state": stateErr, "no lines": noLines, "a field that is not a line": otherField, "unknown path": unknownPath, "no fingerprint": noDigest} {
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: code = %v, want invalid_argument", name, connect.CodeOf(err))
		}
	}
	if h.ops.mutations() != 0 {
		t.Error("a rejected request reached the repository")
	}
}

func TestPlatformServer_UpdateClusterLimits_PassesOnlyTheGivenLines(t *testing.T) {
	h := newClusterOpsHarness(t, &fakeClusterOperator{})

	// capacity_units is set in the resource but not named in the mask, so it is ignored.
	_, err := h.server.UpdateClusterLimits(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.UpdateClusterLimitsRequest{ClusterId: "w1", Resource: &projectv1.ClusterInfo{PlacementUnits: 0, CapacityUnits: 9},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"placement_units"}}}, operatorHeaders())))

	if err != nil {
		t.Fatalf("update: %v", err)
	}
	// 0 is a value (stop placing here), distinct from a line the mask leaves out.
	l := h.ops.limits[0]
	if l.PlacementUnits == nil || *l.PlacementUnits != 0 || l.CapacityUnits != nil || l.FunctionPlacement != nil || l.FunctionCapacity != nil {
		t.Fatalf("limits = %+v, want only placement 0", l)
	}
}

func TestPlatformServer_SetClusterState_NeverActivatesAnUnusedCluster(t *testing.T) {
	h := newClusterOpsHarness(t, &fakeClusterOperator{}, project.WithUnusedCluster("default"))

	_, err := h.server.SetClusterState(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.SetClusterStateRequest{ClusterId: "default", State: "ACTIVE"}, operatorHeaders())))

	if connect.CodeOf(err) != connect.CodeFailedPrecondition || h.ops.mutations() != 0 {
		t.Fatalf("code = %v, mutations = %d; want failed_precondition and no change", connect.CodeOf(err), h.ops.mutations())
	}
}

func TestPlatformServer_ListClusters_ReportsTheAcceptanceCheck(t *testing.T) {
	// Arrange: one current check, one stale one.
	at := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	current := projectrepo.Cluster{ID: "a", Arch: "amd64", State: projectrepo.ClusterStandby, VerifiedAt: at}
	current.VerifiedFingerprint = current.ConnectionFingerprint()
	stale := projectrepo.Cluster{ID: "b", Arch: "amd64", State: projectrepo.ClusterStandby, VerifiedAt: at, VerifiedFingerprint: "old"}
	never := projectrepo.Cluster{ID: "c", Arch: "amd64", State: projectrepo.ClusterStandby}
	srv := newClustersServer(t, &fakeClusterLister{clusters: []projectrepo.Cluster{current, stale, never}})

	resp, err := srv.ListClusters(connecttest.WithRequest(t, context.Background(), newListClustersRequest(operatorHeaders())))

	if err != nil {
		t.Fatalf("ListClusters: %v", err)
	}
	got := resp.GetClusters()
	if !got[0].GetVerified() || got[1].GetVerified() || got[2].GetVerified() {
		t.Errorf("verified = %v %v %v, want true false false", got[0].GetVerified(), got[1].GetVerified(), got[2].GetVerified())
	}
	if !got[1].GetVerifyTime().AsTime().Equal(at) || got[2].GetVerifyTime() != nil {
		t.Errorf("verified_at = %v, %v; want the stale record's time and none", got[1].GetVerifyTime(), got[2].GetVerifyTime())
	}
	if got[0].GetConnectionFingerprint() != current.ConnectionFingerprint() {
		t.Errorf("fingerprint = %q", got[0].GetConnectionFingerprint())
	}
}
