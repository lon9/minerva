package audit

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// describeCatalogAs builds a DescribeCatalog call carrying headers, the way
// ForwardAuth would stamp them (ADR-0049).
func describeCatalogAs(headers map[string]string) *serviceoperatorv1.DescribeCatalogRequest {
	req := &serviceoperatorv1.DescribeCatalogRequest{}
	for k, v := range headers {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

var operatorHeaders = map[string]string{
	forwardauth.HeaderPrincipalType:     "user",
	forwardauth.HeaderPrincipalID:       "operator-1",
	forwardauth.HeaderPrincipalOperator: "true",
}

var trustedSystemServiceHeaders = map[string]string{
	forwardauth.HeaderPrincipalType:                 "service_account",
	forwardauth.HeaderPrincipalID:                   "iam-sa",
	forwardauth.HeaderPrincipalTrustedSystemService: "true",
}

func TestServiceOperatorServerDescribeCatalogDeclaresTheStorageRolesItGrantsItself(t *testing.T) {
	// Arrange: IAM rejects a grant of a role the service did not declare (ADR-0098).
	server := NewServiceOperatorServer(nil, &fakeArchiveLock{})

	// Act
	resp, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), describeCatalogAs(operatorHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}
	got := resp.GetLifecycle().GetGrantableRoles()
	if len(got) != 2 || got[0] != "storage.buckets.reader" || got[1] != "storage.data.writer" {
		t.Fatalf("grantable_roles = %v, want [storage.buckets.reader storage.data.writer]", got)
	}
}

func TestServiceOperatorServerDescribeCatalogReturnsThePermissionSpecs(t *testing.T) {
	// Arrange
	server := NewServiceOperatorServer(nil, &fakeArchiveLock{})

	// Act
	resp, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), describeCatalogAs(operatorHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}
	got := resp.GetPermissions()
	if len(got) != len(PermissionSpecs) {
		t.Fatalf("got %d permissions, want %d", len(got), len(PermissionSpecs))
	}
	wantTier := map[string]serviceoperatorv1.PermissionTier{
		PermissionAuditRead:             serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER,
		PermissionRetentionPolicyRead:   serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		PermissionRetentionPolicyUpdate: serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
	}
	for i, spec := range PermissionSpecs {
		if got[i].GetKey() != spec.Key {
			t.Fatalf("permissions[%d].Key = %q, want %q", i, got[i].GetKey(), spec.Key)
		}
		if got[i].GetTier() != wantTier[spec.Key] {
			t.Errorf("permissions[%d] (%s).Tier = %v, want %v", i, spec.Key, got[i].GetTier(), wantTier[spec.Key])
		}
	}
}

func TestServiceOperatorServerDescribeCatalogReturnsNoPredefinedRoles(t *testing.T) {
	// Arrange
	server := NewServiceOperatorServer(nil, &fakeArchiveLock{})

	// Act
	resp, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), describeCatalogAs(operatorHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}
	if got := resp.GetPredefinedRoles(); len(got) != 0 {
		t.Fatalf("predefined roles = %v, want none", got)
	}
}

func TestServiceOperatorServerDescribeCatalogAllowsATrustedSystemService(t *testing.T) {
	// Arrange: IAM itself calls this as a trusted system service
	// (InitializeServiceCatalog, ADR-0029).
	server := NewServiceOperatorServer(nil, &fakeArchiveLock{})

	// Act
	_, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), describeCatalogAs(trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v, want allowed for a trusted system service", err)
	}
}

func TestServiceOperatorServerDescribeCatalogDeniesCallersWithoutAPlatformStatusClaim(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		want    connect.Code
	}{
		{"plain user", map[string]string{forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1"}, connect.CodePermissionDenied},
		{"tenant service account", map[string]string{forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "tenant-sa"}, connect.CodePermissionDenied},
		{"service name without the trusted claim", map[string]string{
			forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "tenant-sa",
			forwardauth.HeaderPrincipalServiceName: "iam",
		}, connect.CodePermissionDenied},
		{"no principal headers", map[string]string{}, connect.CodeUnauthenticated},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			server := NewServiceOperatorServer(nil, &fakeArchiveLock{})

			// Act
			_, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), describeCatalogAs(tc.headers)))

			// Assert
			var connectErr *connect.Error
			if !errors.As(err, &connectErr) || connectErr.Code() != tc.want {
				t.Fatalf("err = %v, want a connect.Error with code %v", err, tc.want)
			}
		})
	}
}

func TestServiceOperatorServerOnProjectServiceEnabledIsUnimplemented(t *testing.T) {
	// Arrange: Audit Log Service has no per-project state to provision when a
	// project enables it, so the hook is deliberately not implemented.
	server := NewServiceOperatorServer(nil, &fakeArchiveLock{})

	// Act
	_, err := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), &serviceoperatorv1.OnProjectServiceEnabledRequest{}))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeUnimplemented {
		t.Fatalf("err = %v, want CodeUnimplemented", err)
	}
}

func TestServiceOperatorServerDescribeCatalogDeclaresAlwaysOnLifecycleWithHardIAMAndSoftStorage(t *testing.T) {
	// Arrange
	server := NewServiceOperatorServer(nil, &fakeArchiveLock{})

	// Act
	resp, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), describeCatalogAs(operatorHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}
	lifecycle := resp.GetLifecycle()
	if lifecycle.GetDescription() == "" {
		t.Error("the service must declare the description the Services page shows")
	}
	if lifecycle.GetEnablement() != serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON {
		t.Errorf("enablement = %v, want ENABLEMENT_ALWAYS_ON (ADR-0076)", lifecycle.GetEnablement())
	}
	got := map[string]serviceoperatorv1.ServiceDependency_Kind{}
	for _, d := range lifecycle.GetDependsOn() {
		got[d.GetServiceName()] = d.GetKind()
	}
	if len(got) != 2 || got["iam"] != serviceoperatorv1.ServiceDependency_KIND_HARD || got["storage"] != serviceoperatorv1.ServiceDependency_KIND_SOFT {
		t.Errorf("depends_on = %v, want iam=HARD and storage=SOFT (archive needs Storage only when configured)", got)
	}
}

// fakeArchiveDisabler records the projects OnProjectDeleted asked to stop
// archiving.
type fakeArchiveDisabler struct {
	disabled []string
	err      error
}

func (f *fakeArchiveDisabler) DisableArchive(_ context.Context, projectID string) error {
	f.disabled = append(f.disabled, projectID)
	return f.err
}

func onProjectDeletedAs(headers map[string]string, projectID string) *serviceoperatorv1.OnProjectDeletedRequest {
	req := &serviceoperatorv1.OnProjectDeletedRequest{ProjectId: projectID}
	for k, v := range headers {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

func TestServiceOperatorServerOnProjectDeletedDisablesArchiveAndAnswersDone(t *testing.T) {
	// Arrange
	disabler := &fakeArchiveDisabler{}
	server := NewServiceOperatorServer(disabler, &fakeArchiveLock{})

	// Act
	resp, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), onProjectDeletedAs(trustedSystemServiceHeaders, "proj-1")))

	// Assert
	if err != nil {
		t.Fatalf("OnProjectDeleted: %v", err)
	}
	if got := resp.GetStatus(); got != serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE {
		t.Fatalf("status = %v, want STATUS_DONE", got)
	}
	if len(disabler.disabled) != 1 || disabler.disabled[0] != "proj-1" {
		t.Fatalf("disabled = %v, want [proj-1]", disabler.disabled)
	}
}

func TestServiceOperatorServerOnProjectDeletedAnswersInProgressWhileAnArchiveRunHoldsTheProject(t *testing.T) {
	// Arrange: a job is mid-run for the project, so its lock is taken.
	disabler := &fakeArchiveDisabler{}
	server := NewServiceOperatorServer(disabler, &fakeArchiveLock{held: true})

	// Act
	resp, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), onProjectDeletedAs(trustedSystemServiceHeaders, "proj-1")))

	// Assert
	if err != nil {
		t.Fatalf("OnProjectDeleted: %v", err)
	}
	if got := resp.GetStatus(); got != serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS {
		t.Fatalf("status = %v, want STATUS_IN_PROGRESS so the driver polls until the run ends", got)
	}
	if len(disabler.disabled) != 1 {
		t.Fatalf("disabled = %v, want archive turned off even while a run is in flight", disabler.disabled)
	}
}

func TestServiceOperatorServerOnProjectDeletedTurnsArchiveOffBeforeLookingForARun(t *testing.T) {
	// Arrange: if the lock were probed first, a job could start between the probe and the disable.
	disabler := &fakeArchiveDisabler{}
	lock := &fakeArchiveLock{}
	var disabledWhenProbed int
	lock.onTry = func() { disabledWhenProbed = len(disabler.disabled) }
	server := NewServiceOperatorServer(disabler, lock)

	// Act
	if _, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), onProjectDeletedAs(trustedSystemServiceHeaders, "proj-1"))); err != nil {
		t.Fatalf("OnProjectDeleted: %v", err)
	}

	// Assert
	if disabledWhenProbed != 1 {
		t.Fatalf("archive had been disabled %d times when the lock was probed, want 1", disabledWhenProbed)
	}
}

func TestServiceOperatorServerOnProjectDeletedReleasesTheLockItProbed(t *testing.T) {
	// Arrange
	lock := &fakeArchiveLock{}
	server := NewServiceOperatorServer(&fakeArchiveDisabler{}, lock)

	// Act
	resp, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), onProjectDeletedAs(trustedSystemServiceHeaders, "proj-1")))

	// Assert
	if err != nil || resp.GetStatus() != serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE {
		t.Fatalf("resp = %v, err = %v, want DONE when no run holds the project", resp, err)
	}
	if lock.released != 1 {
		t.Fatalf("released = %d, want the probe's lock given back so the next archive run can take it", lock.released)
	}
}

func TestServiceOperatorServerOnProjectDeletedAnswersFailedWhenTheRunProbeFails(t *testing.T) {
	// Arrange
	server := NewServiceOperatorServer(&fakeArchiveDisabler{}, &fakeArchiveLock{err: errors.New("postgres is down")})

	// Act
	resp, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), onProjectDeletedAs(trustedSystemServiceHeaders, "proj-1")))

	// Assert
	if err != nil {
		t.Fatalf("OnProjectDeleted: %v, want STATUS_FAILED rather than an RPC error", err)
	}
	if resp.GetStatus() != serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED || resp.GetReason() == "" {
		t.Fatalf("resp = %v, want STATUS_FAILED with a reason", resp)
	}
}

func TestServiceOperatorServerOnProjectDeletedIsIdempotent(t *testing.T) {
	// Arrange
	server := NewServiceOperatorServer(&fakeArchiveDisabler{}, &fakeArchiveLock{})

	// Act
	first, err1 := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), onProjectDeletedAs(trustedSystemServiceHeaders, "proj-1")))
	second, err2 := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), onProjectDeletedAs(trustedSystemServiceHeaders, "proj-1")))

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatalf("errs = %v, %v", err1, err2)
	}
	if first.GetStatus() != serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE || second.GetStatus() != serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE {
		t.Fatalf("statuses = %v, %v, want DONE both times (a repeat doubles as the driver's poll)", first.GetStatus(), second.GetStatus())
	}
}

func TestServiceOperatorServerOnProjectDeletedAnswersFailedWithTheReasonWhenTheStoreFails(t *testing.T) {
	// Arrange
	server := NewServiceOperatorServer(&fakeArchiveDisabler{err: errors.New("postgres is down")}, &fakeArchiveLock{})

	// Act
	resp, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), onProjectDeletedAs(trustedSystemServiceHeaders, "proj-1")))

	// Assert
	if err != nil {
		t.Fatalf("OnProjectDeleted: %v, want STATUS_FAILED rather than an RPC error", err)
	}
	if resp.GetStatus() != serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED {
		t.Fatalf("status = %v, want STATUS_FAILED", resp.GetStatus())
	}
	if resp.GetReason() == "" {
		t.Fatal("reason is empty, want the failure recorded for the driver")
	}
}

func TestServiceOperatorServerOnProjectDeletedRejectsAnEmptyProjectID(t *testing.T) {
	// Arrange
	disabler := &fakeArchiveDisabler{}
	server := NewServiceOperatorServer(disabler, &fakeArchiveLock{})

	// Act
	_, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), onProjectDeletedAs(trustedSystemServiceHeaders, "")))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeInvalidArgument {
		t.Fatalf("err = %v, want CodeInvalidArgument", err)
	}
	if len(disabler.disabled) != 0 {
		t.Fatalf("disabled = %v, want nothing touched", disabler.disabled)
	}
}

func TestServiceOperatorServerOnProjectDeletedDeniesEveryoneButATrustedSystemService(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		want    connect.Code
	}{
		{"operator (retries go through Project Service)", operatorHeaders, connect.CodePermissionDenied},
		{"plain user", map[string]string{forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1"}, connect.CodePermissionDenied},
		{"tenant service account", map[string]string{forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "tenant-sa"}, connect.CodePermissionDenied},
		{"no principal headers", map[string]string{}, connect.CodeUnauthenticated},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			disabler := &fakeArchiveDisabler{}
			server := NewServiceOperatorServer(disabler, &fakeArchiveLock{})

			// Act
			_, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), onProjectDeletedAs(tc.headers, "proj-1")))

			// Assert
			var connectErr *connect.Error
			if !errors.As(err, &connectErr) || connectErr.Code() != tc.want {
				t.Fatalf("err = %v, want a connect.Error with code %v", err, tc.want)
			}
			if len(disabler.disabled) != 0 {
				t.Fatalf("disabled = %v, want nothing touched for a denied caller", disabler.disabled)
			}
		})
	}
}

func TestServiceOperatorServerDescribeCatalogDeclaresProjectDeletionHandling(t *testing.T) {
	// Arrange
	server := NewServiceOperatorServer(nil, &fakeArchiveLock{})

	// Act
	resp, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), describeCatalogAs(operatorHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}
	if !resp.GetLifecycle().GetHandlesProjectDeletion() {
		t.Error("handles_project_deletion = false, want true (ADR-0074 追記(b))")
	}
}
