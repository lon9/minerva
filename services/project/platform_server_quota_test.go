package project_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/project"
)

type fakeQuotaReserver struct {
	reserved            int
	err                 error
	calls               int
	gotProject, gotKind string
	gotDelta            int
	reconcileResult     projectrepo.ReconcileResult
	gotCounts           map[string]int
}

func (f *fakeQuotaReserver) Reconcile(_ context.Context, kind string, actual map[string]int) (projectrepo.ReconcileResult, error) {
	f.calls++
	f.gotKind, f.gotCounts = kind, actual
	return f.reconcileResult, f.err
}

func (f *fakeQuotaReserver) Reserve(_ context.Context, projectID, kind string, delta int) (int, error) {
	f.calls++
	f.gotProject, f.gotKind, f.gotDelta = projectID, kind, delta
	return f.reserved, f.err
}

func newQuotaServer(t *testing.T, r *fakeQuotaReserver) *project.PlatformServer {
	t.Helper()
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{},
		project.WithQuotaReserver(r))
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	return srv
}

func newReserveQuotaRequest(headers map[string]string, projectID, kind string, delta int32) *projectv1.ReserveQuotaRequest {
	req := &projectv1.ReserveQuotaRequest{ProjectId: projectID, Kind: kind, Delta: delta}
	for k, v := range headers {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

const quotaProjectID = "11111111-1111-1111-1111-111111111111"

func TestPlatformServer_ReserveQuota_ReturnsTheNewTotal(t *testing.T) {
	// Arrange
	reserver := &fakeQuotaReserver{reserved: 7}
	srv := newQuotaServer(t, reserver)

	// Act
	resp, err := srv.ReserveQuota(connecttest.WithRequest(t, context.Background(), newReserveQuotaRequest(trustedSystemServiceHeaders, quotaProjectID, "application", 2)))

	// Assert
	if err != nil {
		t.Fatalf("ReserveQuota: %v", err)
	}
	if resp.GetReserved() != 7 {
		t.Fatalf("reserved = %d, want 7", resp.GetReserved())
	}
	if reserver.gotProject != quotaProjectID || reserver.gotKind != "application" || reserver.gotDelta != 2 {
		t.Fatalf("reserver got (%q, %q, %d)", reserver.gotProject, reserver.gotKind, reserver.gotDelta)
	}
}

func TestPlatformServer_ReserveQuota_MapsRepositoryErrorsToStatusCodes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"cluster full", projectrepo.ErrClusterFull, connect.CodeResourceExhausted},
		{"project not active", projectrepo.ErrInvalidState, connect.CodeFailedPrecondition},
		{"unknown project", projectrepo.ErrNotFound, connect.CodeNotFound},
		{"unknown kind", projectrepo.ErrUnknownQuotaKind, connect.CodeInvalidArgument},
		{"other", errors.New("db down"), connect.CodeInternal},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			srv := newQuotaServer(t, &fakeQuotaReserver{err: tc.err})

			// Act
			_, err := srv.ReserveQuota(connecttest.WithRequest(t, context.Background(), newReserveQuotaRequest(trustedSystemServiceHeaders, quotaProjectID, "application", 1)))

			// Assert
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("code = %v, want %v (err: %v)", connect.CodeOf(err), tc.want, err)
			}
		})
	}
}

func TestPlatformServer_ReserveQuota_RejectsMalformedRequestsWithoutReserving(t *testing.T) {
	tests := []struct {
		name      string
		projectID string
		kind      string
		delta     int32
	}{
		{"zero delta", quotaProjectID, "application", 0},
		{"malformed project id", "not-a-uuid", "application", 1},
		{"empty kind", quotaProjectID, "", 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			reserver := &fakeQuotaReserver{}
			srv := newQuotaServer(t, reserver)

			// Act
			_, err := srv.ReserveQuota(connecttest.WithRequest(t, context.Background(), newReserveQuotaRequest(trustedSystemServiceHeaders, tc.projectID, tc.kind, tc.delta)))

			// Assert
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("code = %v, want InvalidArgument (err: %v)", connect.CodeOf(err), err)
			}
			if reserver.calls != 0 {
				t.Fatal("reserver was called for a malformed request")
			}
		})
	}
}

func TestPlatformServer_ReserveQuota_DeniesEveryCallerButATrustedSystemService(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		want    connect.Code
	}{
		{"operator", map[string]string{
			forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "operator-1",
			forwardauth.HeaderPrincipalOperator: "true",
		}, connect.CodePermissionDenied},
		{"tenant service account", map[string]string{
			forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "tenant-sa",
		}, connect.CodePermissionDenied},
		{"no principal headers", map[string]string{}, connect.CodeUnauthenticated},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			reserver := &fakeQuotaReserver{}
			srv := newQuotaServer(t, reserver)

			// Act
			_, err := srv.ReserveQuota(connecttest.WithRequest(t, context.Background(), newReserveQuotaRequest(tc.headers, quotaProjectID, "application", 1)))

			// Assert
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("code = %v, want %v (err: %v)", connect.CodeOf(err), tc.want, err)
			}
			if reserver.calls != 0 {
				t.Fatal("reserver was called for a denied caller")
			}
		})
	}
}

func TestPlatformServer_ReserveQuota_IsUnimplementedWithoutAReserver(t *testing.T) {
	// Arrange
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}

	// Act
	_, err = srv.ReserveQuota(connecttest.WithRequest(t, context.Background(), newReserveQuotaRequest(trustedSystemServiceHeaders, quotaProjectID, "application", 1)))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want Unimplemented", connect.CodeOf(err))
	}
}

func newReconcileQuotaRequest(headers map[string]string, kind string, counts map[string]int32) *projectv1.ReconcileQuotaRequest {
	msg := &projectv1.ReconcileQuotaRequest{Kind: kind}
	for id, n := range counts {
		msg.Counts = append(msg.Counts, &projectv1.ProjectQuotaCount{ProjectId: id, Count: n})
	}
	req := msg
	for k, v := range headers {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

func TestPlatformServer_ReconcileQuota_PassesTheCountsAndReportsWhatWasCorrected(t *testing.T) {
	// Arrange
	reserver := &fakeQuotaReserver{reconcileResult: projectrepo.ReconcileResult{Drifted: 2, Corrected: 1}}
	srv := newQuotaServer(t, reserver)

	// Act
	resp, err := srv.ReconcileQuota(connecttest.WithRequest(t, context.Background(), newReconcileQuotaRequest(trustedSystemServiceHeaders, "function", map[string]int32{quotaProjectID: 3})))

	// Assert
	if err != nil {
		t.Fatalf("ReconcileQuota: %v", err)
	}
	if resp.GetDrifted() != 2 || resp.GetCorrected() != 1 {
		t.Fatalf("response = %v, want drifted 2 corrected 1", resp)
	}
	if reserver.gotKind != "function" || reserver.gotCounts[quotaProjectID] != 3 {
		t.Fatalf("reconciler got (%q, %v)", reserver.gotKind, reserver.gotCounts)
	}
}

func TestPlatformServer_ReconcileQuota_RejectsBadInputAndUntrustedCallers(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		kind    string
		counts  map[string]int32
		want    connect.Code
	}{
		{"not a trusted service", map[string]string{forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "x-sa"}, "function", nil, connect.CodePermissionDenied},
		{"no kind", trustedSystemServiceHeaders, "", nil, connect.CodeInvalidArgument},
		{"bad project id", trustedSystemServiceHeaders, "function", map[string]int32{"nope": 1}, connect.CodeInvalidArgument},
		{"negative count", trustedSystemServiceHeaders, "function", map[string]int32{quotaProjectID: -1}, connect.CodeInvalidArgument},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reserver := &fakeQuotaReserver{}
			srv := newQuotaServer(t, reserver)

			_, err := srv.ReconcileQuota(connecttest.WithRequest(t, context.Background(), newReconcileQuotaRequest(tt.headers, tt.kind, tt.counts)))

			if connect.CodeOf(err) != tt.want {
				t.Fatalf("code = %v (%v), want %v", connect.CodeOf(err), err, tt.want)
			}
			if reserver.calls != 0 {
				t.Fatalf("reconciler called %d times, want 0", reserver.calls)
			}
		})
	}
}
