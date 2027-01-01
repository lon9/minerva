package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

// platformAuditFixture holds the collaborators behind an audited
// PlatformServer, so a test can make one of them fail.
type platformAuditFixture struct {
	requests *fakeAccessRequestService
	bindings *fakePlatformRoleBindingCreator
	catalog  *fakeCatalogService
}

func newPlatformAuditFixture() *platformAuditFixture {
	pending := repo.ProjectAccessRequest{
		ID: "ar-1", ProjectID: auditProjectID,
		RequesterPrincipalType: rbac.PrincipalUser, RequesterPrincipalID: "operator-1",
		RequestedRoleID: "role-viewer", Status: repo.ProjectAccessRequestStatusPending,
	}
	return &platformAuditFixture{
		requests: &fakeAccessRequestService{createResult: pending, withdrawResult: pending},
		bindings: &fakePlatformRoleBindingCreator{createID: "binding-1"},
		catalog: &fakeCatalogService{getRoleByNameResult: repo.Role{
			ID: "admin-role-1", Type: "basic", Name: "strategos", Permissions: rbac.NewPermissionSet().WithBit(0),
		}},
	}
}

func (f *platformAuditFixture) server(opts ...admin.PlatformServerOption) *admin.PlatformServer {
	return admin.NewPlatformServer(f.catalog, rolePermissionCatalog(), &fakePlatformAccounts{}, nil,
		platformTestPlaceholderProjectID, f.requests, &fakePlatformOperatorGuard{}, &fakePlatformTrustedSystemServices{}, f.bindings, &fakePlatformServiceGroups{},
		opts...)
}

func (f *platformAuditFixture) auditedServer(rec auditlog.Recorder) *admin.PlatformServer {
	return f.server(admin.WithPlatformAuditRecorder(rec))
}

// platformAuditCase is one audited IamPlatformAdminService RPC.
type platformAuditCase struct {
	name string
	// call makes the RPC as a caller its guard accepts, or (refused) as one it
	// rejects: a user who is not an Operator, or a service account that is not a
	// trusted system service.
	call func(s *admin.PlatformServer, refused bool) error
	// fail makes the operation itself fail once the guard has passed.
	fail func(f *platformAuditFixture, err error)

	action       string
	resourceType string
	// metadata is what a success or an operation failure records; refusedMetadata
	// what a refused call records. Both are compared as JSON, or as "".
	metadata        string
	refusedMetadata string
	resourceID      string
	// actorType/actorID is who the allowed caller is.
	actorType auditlog.ActorType
	actorID   string
	// recordsOnlyOnSuccess is set when the project is known only from the result
	// of the operation, so a refused or failed call has none to scope an event to.
	recordsOnlyOnSuccess bool
}

func platformAuditCases(t testing.TB) []platformAuditCase {
	alice := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "alice"}
	return []platformAuditCase{
		{
			name: "CreateAccessRequest",
			call: func(s *admin.PlatformServer, refused bool) error {
				req := &iamv1.CreateAccessRequestRequest{ProjectId: auditProjectID, RequestedRoleId: "role-viewer", Reason: "investigating INC-42"}
				if refused {
					withNonOperatorCallerHeaders(req)
				} else {
					withOperatorCallerHeaders(req)
				}
				_, err := s.CreateAccessRequest(connecttest.WithRequest(t, context.Background(), req))
				return err
			},
			fail:         func(f *platformAuditFixture, err error) { f.requests.err = err },
			action:       "iam.accessrequests.create",
			resourceType: "access_request",
			metadata:     `{"requester_type":"user","requester_id":"operator-1","requested_role_id":"role-viewer"}`,
			resourceID:   "ar-1",
			actorType:    auditlog.ActorOperator,
			actorID:      "operator-1",
		},
		{
			name: "WithdrawAccessRequest",
			call: func(s *admin.PlatformServer, refused bool) error {
				req := &iamv1.WithdrawAccessRequestRequest{AccessRequestId: "ar-1"}
				if refused {
					withNonOperatorCallerHeaders(req)
				} else {
					withOperatorCallerHeaders(req)
				}
				_, err := s.WithdrawAccessRequest(connecttest.WithRequest(t, context.Background(), req))
				return err
			},
			fail:                 func(f *platformAuditFixture, err error) { f.requests.err = err },
			action:               "iam.accessrequests.withdraw",
			resourceType:         "access_request",
			metadata:             `{"requester_type":"user","requester_id":"operator-1","requested_role_id":"role-viewer"}`,
			resourceID:           "ar-1",
			actorType:            auditlog.ActorOperator,
			actorID:              "operator-1",
			recordsOnlyOnSuccess: true,
		},
		{
			name: "GrantProjectAdminRole",
			call: func(s *admin.PlatformServer, refused bool) error {
				req := &iamv1.GrantProjectAdminRoleRequest{ProjectId: auditProjectID, Principal: alice}
				if refused {
					withServiceAccountCallerHeaders(req, "trusted-sa-1")
				} else {
					withTrustedServiceCallerHeaders(req, "trusted-sa-1")
				}
				_, err := s.GrantProjectAdminRole(connecttest.WithRequest(t, context.Background(), req))
				return err
			},
			fail:            func(f *platformAuditFixture, err error) { f.bindings.err = err },
			action:          "iam.rolebindings.create",
			resourceType:    "role_binding",
			metadata:        `{"principal_type":"user","principal_id":"alice","role_id":"admin-role-1"}`,
			refusedMetadata: `{"principal_type":"user","principal_id":"alice"}`,
			resourceID:      "binding-1",
			actorType:       auditlog.ActorServiceAccount,
			actorID:         "trusted-sa-1",
		},
	}
}

func assertPlatformAuditEvent(t *testing.T, tc platformAuditCase, got auditlog.Event, outcome auditlog.Outcome, resourceID, wantMetadata string) {
	t.Helper()
	want := auditlog.Event{
		ProjectID:    auditProjectID,
		ActorType:    tc.actorType,
		ActorID:      tc.actorID,
		Action:       tc.action,
		ResourceType: tc.resourceType,
		ResourceID:   resourceID,
		Outcome:      outcome,
	}
	gotMeta := got.Metadata
	got.Metadata = ""
	if got != want {
		t.Errorf("event = %+v, want %+v", got, want)
	}
	if wantMetadata == "" {
		if gotMeta != "" {
			t.Errorf("metadata = %q, want none", gotMeta)
		}
		return
	}
	var gotJSON, wantJSON map[string]any
	if err := json.Unmarshal([]byte(gotMeta), &gotJSON); err != nil {
		t.Fatalf("metadata %q is not valid JSON: %v", gotMeta, err)
	}
	if err := json.Unmarshal([]byte(wantMetadata), &wantJSON); err != nil {
		t.Fatalf("bad test metadata %q: %v", wantMetadata, err)
	}
	if !reflect.DeepEqual(gotJSON, wantJSON) {
		t.Errorf("metadata = %s, want %s", gotMeta, wantMetadata)
	}
}

func TestPlatformServer_AuditedRPCs_RecordASuccessEventScopedToTheProject(t *testing.T) {
	for _, tc := range platformAuditCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			s := newPlatformAuditFixture().auditedServer(rec)

			// Act
			err := tc.call(s, false)

			// Assert
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			assertPlatformAuditEvent(t, tc, requireOneAdminAuditEvent(t, rec), auditlog.OutcomeSuccess, tc.resourceID, tc.metadata)
		})
	}
}

func TestPlatformServer_AuditedRPCs_RecordADeniedEventWhenTheCallerIsRefused(t *testing.T) {
	for _, tc := range platformAuditCases(t) {
		if tc.recordsOnlyOnSuccess {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			s := newPlatformAuditFixture().auditedServer(rec)
			// The refused caller is the same principal as the allowed one, without the
			// claim that makes the RPC available to it.
			refused := tc
			if tc.actorType == auditlog.ActorOperator {
				refused.actorType = auditlog.ActorUser
			}

			// Act
			err := tc.call(s, true)

			// Assert
			if connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("%s error = %v, want PermissionDenied", tc.name, err)
			}
			assertPlatformAuditEvent(t, refused, requireOneAdminAuditEvent(t, rec), auditlog.OutcomeDenied, "", tc.refusedMetadata)
		})
	}
}

func TestPlatformServer_AuditedRPCs_RecordAnErrorEventWhenTheOperationFails(t *testing.T) {
	for _, tc := range platformAuditCases(t) {
		if tc.recordsOnlyOnSuccess {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			f := newPlatformAuditFixture()
			tc.fail(f, errors.New("database is down"))
			s := f.auditedServer(rec)

			// Act
			err := tc.call(s, false)

			// Assert
			if err == nil {
				t.Fatalf("%s succeeded, want the operation's error", tc.name)
			}
			assertPlatformAuditEvent(t, tc, requireOneAdminAuditEvent(t, rec), auditlog.OutcomeError, "", tc.metadata)
		})
	}
}

func TestPlatformServer_AuditedRPCs_RecordNothingWhenTheProjectIsOnlyKnownFromASuccess(t *testing.T) {
	// Arrange: WithdrawAccessRequest names a request, not a project; the project
	// comes from the request that was withdrawn. A call that withdrew nothing has
	// none to scope an event to.
	for _, tc := range platformAuditCases(t) {
		if !tc.recordsOnlyOnSuccess {
			continue
		}
		scenarios := map[string]struct {
			fails   bool
			refused bool
		}{
			"operation fails":   {fails: true},
			"caller is refused": {refused: true},
		}
		for name, sc := range scenarios {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				rec := &fakeAuditRecorder{}
				f := newPlatformAuditFixture()
				if sc.fails {
					tc.fail(f, errors.New("database is down"))
				}
				s := f.auditedServer(rec)

				// Act
				err := tc.call(s, sc.refused)

				// Assert
				if err == nil {
					t.Fatalf("%s succeeded, want an error", tc.name)
				}
				if len(rec.Events) != 0 {
					t.Errorf("recorded %+v, want nothing", rec.Events)
				}
			})
		}
	}
}

func TestPlatformServer_AuditedRPCs_RecordNothingWhenTheCallerIsUnknown(t *testing.T) {
	// Arrange: no ForwardAuth headers - the request was refused before it reached
	// the operation, and an event needs an actor.
	rec := &fakeAuditRecorder{}
	s := newPlatformAuditFixture().auditedServer(rec)
	calls := map[string]func() error{
		"CreateAccessRequest": func() error {
			_, err := s.CreateAccessRequest(connecttest.WithRequest(t, context.Background(), &iamv1.CreateAccessRequestRequest{ProjectId: auditProjectID}))
			return err
		},
		"GrantRoleToServiceGroup": func() error {
			_, err := s.GrantRoleToServiceGroup(connecttest.WithRequest(t, context.Background(), &iamv1.GrantRoleToServiceGroupRequest{ProjectId: auditProjectID, RoleName: "roles/x"}))
			return err
		},
		"GrantProjectAdminRole": func() error {
			_, err := s.GrantProjectAdminRole(connecttest.WithRequest(t, context.Background(), &iamv1.GrantProjectAdminRoleRequest{ProjectId: auditProjectID}))
			return err
		},
	}

	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			// Act
			err := call()

			// Assert
			if connect.CodeOf(err) != connect.CodeUnauthenticated {
				t.Fatalf("%s error = %v, want Unauthenticated", name, err)
			}
			if len(rec.Events) != 0 {
				t.Errorf("recorded %+v, want nothing", rec.Events)
			}
		})
	}
}

func TestPlatformServer_AuditedRPCs_DoNotRecordARefusedCallersProjectIDUnlessItIsARealOne(t *testing.T) {
	// Arrange: the project_id is the caller's to choose, and a refused caller could
	// otherwise write events under any scope it likes.
	rec := &fakeAuditRecorder{}
	s := newPlatformAuditFixture().auditedServer(rec)
	calls := map[string]func() error{
		"CreateAccessRequest": func() error {
			_, err := s.CreateAccessRequest(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.CreateAccessRequestRequest{ProjectId: "anything-i-like"})))
			return err
		},
		"GrantRoleToServiceGroup": func() error {
			_, err := s.GrantRoleToServiceGroup(connecttest.WithRequest(t, context.Background(), withServiceAccountCallerHeaders(&iamv1.GrantRoleToServiceGroupRequest{ProjectId: "anything-i-like", RoleName: "roles/x"}, "sa-9")))
			return err
		},
		"GrantProjectAdminRole": func() error {
			_, err := s.GrantProjectAdminRole(connecttest.WithRequest(t, context.Background(), withServiceAccountCallerHeaders(&iamv1.GrantProjectAdminRoleRequest{ProjectId: "anything-i-like"}, "sa-9")))
			return err
		},
	}

	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			// Act
			err := call()

			// Assert
			if connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("%s error = %v, want PermissionDenied", name, err)
			}
			if len(rec.Events) != 0 {
				t.Errorf("recorded %+v, want nothing under a project_id that is not a UUID", rec.Events)
			}
		})
	}
}

func TestPlatformServer_GrantProjectAdminRole_RecordsAnErrorWhenTheAdminRoleIsNotSeeded(t *testing.T) {
	// Arrange: a fail-closed refusal that is neither the caller's fault nor a
	// denial; the trail must say the grant did not happen.
	rec := &fakeAuditRecorder{}
	f := newPlatformAuditFixture()
	f.catalog.getRoleByNameResult = repo.Role{ID: "admin-role-1", Type: "basic", Name: "strategos"}
	s := f.auditedServer(rec)

	// Act
	_, err := s.GrantProjectAdminRole(connecttest.WithRequest(t, context.Background(), withTrustedServiceCallerHeaders(&iamv1.GrantProjectAdminRoleRequest{
		ProjectId: auditProjectID,
		Principal: &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "alice"},
	}, "trusted-sa-1")))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("GrantProjectAdminRole error = %v, want FailedPrecondition", err)
	}
	got := requireOneAdminAuditEvent(t, rec)
	if got.Outcome != auditlog.OutcomeError || got.ResourceID != "" {
		t.Errorf("event = %+v, want an error event with no resource", got)
	}
}

func TestPlatformServer_GrantProjectAdminRole_RecordsAnErrorWhenTheAdminRoleCannotBeResolved(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	f := newPlatformAuditFixture()
	f.catalog.getRoleByNameErr = errors.New("database is down")
	s := f.auditedServer(rec)

	// Act
	_, err := s.GrantProjectAdminRole(connecttest.WithRequest(t, context.Background(), withTrustedServiceCallerHeaders(&iamv1.GrantProjectAdminRoleRequest{
		ProjectId: auditProjectID,
		Principal: &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "alice"},
	}, "trusted-sa-1")))

	// Assert
	if err == nil {
		t.Fatal("GrantProjectAdminRole succeeded, want the lookup's error")
	}
	got := requireOneAdminAuditEvent(t, rec)
	if got.Outcome != auditlog.OutcomeError {
		t.Errorf("Outcome = %q, want %q", got.Outcome, auditlog.OutcomeError)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(got.Metadata), &meta); err != nil {
		t.Fatalf("metadata %q is not valid JSON: %v", got.Metadata, err)
	}
	if _, ok := meta["role_id"]; ok {
		t.Errorf("metadata %s has a role_id, but no role was resolved", got.Metadata)
	}
}

func TestPlatformServer_AuditedRPCs_BoundCallerControlledValuesInMetadata(t *testing.T) {
	// Arrange: the writer refuses metadata over 16 KiB and the sender never
	// resends a refused event, so an unbounded principal or role ID would let a
	// caller make its own event vanish.
	rec := &fakeAuditRecorder{}
	s := newPlatformAuditFixture().auditedServer(rec)
	long := strings.Repeat("あ", 5000) // 15000 bytes; the cut must not split a rune
	principal := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: long}

	// Act
	_, errGrant := s.GrantProjectAdminRole(connecttest.WithRequest(t, context.Background(), withTrustedServiceCallerHeaders(&iamv1.GrantProjectAdminRoleRequest{
		ProjectId: auditProjectID, Principal: principal,
	}, "trusted-sa-1")))
	// A refused grant records the principal from the request alone, before any
	// role has been resolved.
	_, errRefused := s.GrantProjectAdminRole(connecttest.WithRequest(t, context.Background(), withServiceAccountCallerHeaders(&iamv1.GrantProjectAdminRoleRequest{
		ProjectId: auditProjectID, Principal: principal,
	}, "tenant-sa-1")))

	// Assert
	if errGrant != nil {
		t.Fatalf("GrantProjectAdminRole: %v", errGrant)
	}
	if connect.CodeOf(errRefused) != connect.CodePermissionDenied {
		t.Fatalf("refused GrantProjectAdminRole error = %v, want PermissionDenied", errRefused)
	}
	if len(rec.Events) != 2 {
		t.Fatalf("recorded %d events, want 2", len(rec.Events))
	}
	for _, e := range rec.Events {
		// Three fields cut to 256 bytes each is under 1 KiB; the writer's limit is 16.
		if len(e.Metadata) > 1<<10 {
			t.Errorf("%s metadata is %d bytes, want each caller-controlled value cut to 256 bytes (under 1 KiB in all)", e.Action, len(e.Metadata))
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(e.Metadata), &v); err != nil {
			t.Errorf("%s metadata is not valid JSON: %v", e.Action, err)
		}
	}
}

func TestPlatformServer_ReadRPCs_RecordNothing(t *testing.T) {
	// Arrange: reads are not audited (audit-log-design.md 1.1節).
	rec := &fakeAuditRecorder{}
	s := newPlatformAuditFixture().auditedServer(rec)
	ctx := context.Background()

	// Act
	_, errList := s.ListAccessRequests(connecttest.WithRequest(t, ctx, withOperatorCallerHeaders(&iamv1.ListPlatformAccessRequestsRequest{})))
	_, errWho := s.WhoAmI(connecttest.WithRequest(t, ctx, withOperatorCallerHeaders(&iamv1.WhoAmIRequest{})))
	_, errOps := s.ListOperators(connecttest.WithRequest(t, ctx, withOperatorCallerHeaders(&iamv1.ListOperatorsRequest{})))
	_, errTrusted := s.ListTrustedSystemServices(connecttest.WithRequest(t, ctx, withOperatorCallerHeaders(&iamv1.ListTrustedSystemServicesRequest{})))

	// Assert
	for name, err := range map[string]error{"ListAccessRequests": errList, "WhoAmI": errWho, "ListOperators": errOps, "ListTrustedSystemServices": errTrusted} {
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v for read-only RPCs, want nothing", rec.Events)
	}
}

func TestPlatformServer_WithoutARecorder_StillServesAuditedRPCs(t *testing.T) {
	// Arrange: no option, and a nil recorder, both mean "audit is off".
	for name, opts := range map[string][]admin.PlatformServerOption{
		"no option":    nil,
		"nil recorder": {admin.WithPlatformAuditRecorder(nil)},
	} {
		t.Run(name, func(t *testing.T) {
			s := newPlatformAuditFixture().server(opts...)

			// Act
			_, err := s.CreateAccessRequest(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.CreateAccessRequestRequest{ProjectId: auditProjectID})))

			// Assert
			if err != nil {
				t.Fatalf("CreateAccessRequest: %v", err)
			}
		})
	}
}

func TestPlatformServer_GrantRoleToServiceGroup_RecordsTheGroupAsTheGrantee(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	_, _, _, _, s := serviceGroupGrantFixture(predefinedRoleWithPermissions("role-x-id", "roles/x"), admin.WithPlatformAuditRecorder(rec))
	req := withTrustedServiceCallerHeaders(&iamv1.GrantRoleToServiceGroupRequest{ProjectId: auditProjectID, RoleName: "roles/x"}, "sa-cluster-b")

	// Act
	_, err := s.GrantRoleToServiceGroup(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("GrantRoleToServiceGroup: %v", err)
	}
	got := requireOneAdminAuditEvent(t, rec)
	want := platformAuditCase{
		action: "iam.rolebindings.create", resourceType: "role_binding",
		actorType: auditlog.ActorServiceAccount, actorID: "sa-cluster-b",
	}
	assertPlatformAuditEvent(t, want, got, auditlog.OutcomeSuccess, "binding-1",
		`{"principal_type":"group","principal_id":"group-orchestrator-controllers","role_id":"role-x-id"}`)
}

func TestPlatformServer_GrantRoleToServiceGroup_RecordsADeniedEventForAnUndeclaredRole(t *testing.T) {
	// Arrange: a trusted service reaching for a role it did not declare is the
	// event most worth having.
	rec := &fakeAuditRecorder{}
	_, _, _, _, s := serviceGroupGrantFixture(predefinedRoleWithPermissions("role-y-id", "roles/y"), admin.WithPlatformAuditRecorder(rec))
	req := withTrustedServiceCallerHeaders(&iamv1.GrantRoleToServiceGroupRequest{ProjectId: auditProjectID, RoleName: "roles/y"}, "sa-cluster-b")

	// Act
	_, err := s.GrantRoleToServiceGroup(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want PermissionDenied", err)
	}
	got := requireOneAdminAuditEvent(t, rec)
	want := platformAuditCase{
		action: "iam.rolebindings.create", resourceType: "role_binding",
		actorType: auditlog.ActorServiceAccount, actorID: "sa-cluster-b",
	}
	assertPlatformAuditEvent(t, want, got, auditlog.OutcomeDenied, "", `{"role_name":"roles/y"}`)
}
