package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// auditProjectID has the shape of a real projects.id (a UUID). IAM Admin only
// audits IDs of that shape.
const auditProjectID = "3f2b8c1e-9d4a-4f6b-8a1c-2e5d7b9c0a11"

type fakeAuditRecorder = auditlogtest.Recorder

// auditStubs backs every IamAdminService collaborator with fixed records.
// Lookups (Get) always succeed with them unless getErr is set; every mutating
// call fails with opErr, so a test can make an operation fail after the
// permission check and the lookup have passed.
type auditStubs struct {
	opErr  error
	getErr error

	secret string
}

type auditGroups struct{ *auditStubs }

func (g auditGroups) Create(_ context.Context, projectID, name string) (repo.Group, error) {
	return repo.Group{ID: "group-1", ProjectID: projectID, Name: name}, g.opErr
}
func (g auditGroups) Get(context.Context, string) (repo.Group, error) {
	return repo.Group{ID: "group-1", ProjectID: auditProjectID, Name: "team"}, g.getErr
}
func (g auditGroups) List(context.Context, string, int, string) ([]repo.Group, string, error) {
	return nil, "", nil
}
func (g auditGroups) Delete(context.Context, string) error { return g.opErr }

type auditMembers struct{ *auditStubs }

func (m auditMembers) AddMember(context.Context, string, rbac.Principal) error    { return m.opErr }
func (m auditMembers) RemoveMember(context.Context, string, rbac.Principal) error { return m.opErr }
func (m auditMembers) ListMembers(context.Context, string, int, string) ([]rbac.Principal, string, error) {
	return nil, "", nil
}

type auditAccounts struct{ *auditStubs }

func (a auditAccounts) Create(_ context.Context, projectID, name string) (repo.ServiceAccount, string, string, error) {
	return repo.ServiceAccount{ID: "sa-1", ProjectID: projectID, Name: name}, "client-1", a.secret, a.opErr
}
func (a auditAccounts) CreateWithoutCredentials(_ context.Context, projectID, name string, _ map[string]string) (repo.ServiceAccount, error) {
	return repo.ServiceAccount{ID: "sa-1", ProjectID: projectID, Name: name}, a.opErr
}
func (a auditAccounts) Get(context.Context, string) (repo.ServiceAccount, error) {
	return repo.ServiceAccount{ID: "sa-1", ProjectID: auditProjectID, Name: "ci"}, a.getErr
}
func (a auditAccounts) List(context.Context, string, int, string) ([]repo.ServiceAccount, string, error) {
	return nil, "", nil
}
func (a auditAccounts) Delete(context.Context, string) error { return a.opErr }
func (a auditAccounts) RotateKey(context.Context, string) (string, string, error) {
	return "client-1", a.secret, a.opErr
}

type auditRoles struct{ *auditStubs }

func (r auditRoles) Create(_ context.Context, projectID, name string, keys []string, _ map[string]string) (repo.Role, error) {
	return repo.Role{ID: "role-1", Type: "custom", ProjectID: &projectID, Name: name}, r.opErr
}
func (r auditRoles) Get(context.Context, string) (repo.Role, error) {
	project := auditProjectID
	return repo.Role{ID: "role-1", Type: "custom", ProjectID: &project, Name: "deployer"}, r.getErr
}
func (r auditRoles) List(context.Context, string, int, string) ([]repo.Role, string, error) {
	return nil, "", nil
}
func (r auditRoles) Update(_ context.Context, id, name string, keys []string, _ string) (repo.Role, error) {
	project := auditProjectID
	return repo.Role{ID: id, Type: "custom", ProjectID: &project, Name: name}, r.opErr
}
func (r auditRoles) Delete(context.Context, string) error { return r.opErr }

type auditBindings struct{ *auditStubs }

func (b auditBindings) Create(context.Context, rbac.RoleBinding) (string, error) {
	return "binding-1", b.opErr
}
func (b auditBindings) Get(context.Context, string) (repo.RoleBinding, error) {
	return repo.RoleBinding{ID: "binding-1", ProjectID: auditProjectID, Principal: rbac.Principal{Type: rbac.PrincipalGroup, ID: "group-9"}, RoleID: "role-admin"}, b.getErr
}
func (b auditBindings) Delete(context.Context, string) error { return b.opErr }
func (b auditBindings) ListByPrincipal(context.Context, string, rbac.Principal) ([]rbac.RoleBinding, error) {
	return nil, nil
}
func (b auditBindings) List(context.Context, string, int, string) ([]repo.RoleBinding, string, error) {
	return nil, "", nil
}

type auditRequests struct{ *auditStubs }

func (a auditRequests) pending() repo.ProjectAccessRequest {
	return repo.ProjectAccessRequest{
		ID: "ar-1", ProjectID: auditProjectID,
		RequesterPrincipalType: rbac.PrincipalServiceAccount, RequesterPrincipalID: "sa-7",
		RequestedRoleID: "role-viewer", Status: repo.ProjectAccessRequestStatusPending,
	}
}
func (a auditRequests) Get(context.Context, string) (repo.ProjectAccessRequest, error) {
	return a.pending(), a.getErr
}
func (a auditRequests) List(context.Context, string, int, string) ([]repo.ProjectAccessRequest, string, error) {
	return nil, "", nil
}
func (a auditRequests) Approve(context.Context, string, string) (repo.ProjectAccessRequest, error) {
	return a.pending(), a.opErr
}
func (a auditRequests) Reject(context.Context, string, string) (repo.ProjectAccessRequest, error) {
	return a.pending(), a.opErr
}

func newAuditedAdminServer(stubs *auditStubs, authz *fakePermissionChecker, rec auditlog.Recorder) *admin.Server {
	return admin.NewServer(nil, auditAccounts{stubs}, auditGroups{stubs}, auditMembers{stubs}, auditRoles{stubs},
		auditBindings{stubs}, &fakePermissionCatalogReader{}, auditRequests{stubs}, authz,
		admin.WithAuditRecorder(rec))
}

func requireOneAdminAuditEvent(t *testing.T, rec *fakeAuditRecorder) auditlog.Event {
	t.Helper()
	if len(rec.Events) != 1 {
		t.Fatalf("recorded %d audit events (%+v), want exactly 1", len(rec.Events), rec.Events)
	}
	return rec.Events[0]
}

// auditCase is one audited RPC: how to call it, and the event it records.
type auditCase struct {
	name string
	call func(s *admin.Server) error
	// action, resourceType and metadata are the event's fields. metadata is
	// compared as JSON, or as the empty string.
	action       string
	resourceType string
	metadata     string
	// resourceID is the resource's ID once the operation has succeeded;
	// unrefusedResourceID is what a refused or failed call records: the ID the
	// caller named (looked up, so it is trusted) or, for a create, none.
	resourceID          string
	unrefusedResourceID string
}

func withCaller[T any](req *T) *T { return withCallerHeaders(req) }

func auditCases(t testing.TB) []auditCase {
	member := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "user-9"}
	memberMeta := `{"member_type":"user","member_id":"user-9"}`
	ctx := context.Background()
	return []auditCase{
		{
			name: "CreateServiceAccount", action: "iam.serviceaccounts.create", resourceType: "service_account",
			resourceID: "sa-1", unrefusedResourceID: "", metadata: `{"name":"ci"}`,
			call: func(s *admin.Server) error {
				_, err := s.CreateServiceAccount(connecttest.WithRequest(t, ctx, withCaller(&iamv1.CreateServiceAccountRequest{ProjectId: auditProjectID, Name: "ci"})))
				return err
			},
		},
		{
			name: "DeleteServiceAccount", action: "iam.serviceaccounts.delete", resourceType: "service_account",
			resourceID: "sa-1", unrefusedResourceID: "sa-1", metadata: `{"name":"ci"}`,
			call: func(s *admin.Server) error {
				_, err := s.DeleteServiceAccount(connecttest.WithRequest(t, ctx, withCaller(&iamv1.DeleteServiceAccountRequest{ServiceAccountId: "sa-1"})))
				return err
			},
		},
		{
			name: "RotateServiceAccountKey", action: "iam.serviceaccounts.rotateKey", resourceType: "service_account",
			resourceID: "sa-1", unrefusedResourceID: "sa-1", metadata: "",
			call: func(s *admin.Server) error {
				_, err := s.RotateServiceAccountKey(connecttest.WithRequest(t, ctx, withCaller(&iamv1.RotateServiceAccountKeyRequest{ServiceAccountId: "sa-1"})))
				return err
			},
		},
		{
			name: "CreateGroup", action: "iam.groups.create", resourceType: "group",
			resourceID: "group-1", unrefusedResourceID: "", metadata: `{"name":"team"}`,
			call: func(s *admin.Server) error {
				_, err := s.CreateGroup(connecttest.WithRequest(t, ctx, withCaller(&iamv1.CreateGroupRequest{ProjectId: auditProjectID, Name: "team"})))
				return err
			},
		},
		{
			name: "DeleteGroup", action: "iam.groups.delete", resourceType: "group",
			resourceID: "group-1", unrefusedResourceID: "group-1", metadata: `{"name":"team"}`,
			call: func(s *admin.Server) error {
				_, err := s.DeleteGroup(connecttest.WithRequest(t, ctx, withCaller(&iamv1.DeleteGroupRequest{GroupId: "group-1"})))
				return err
			},
		},
		{
			name: "AddGroupMember", action: "iam.groupmembers.create", resourceType: "group",
			resourceID: "group-1", unrefusedResourceID: "group-1", metadata: memberMeta,
			call: func(s *admin.Server) error {
				_, err := s.AddGroupMember(connecttest.WithRequest(t, ctx, withCaller(&iamv1.AddGroupMemberRequest{GroupId: "group-1", Member: member})))
				return err
			},
		},
		{
			name: "RemoveGroupMember", action: "iam.groupmembers.delete", resourceType: "group",
			resourceID: "group-1", unrefusedResourceID: "group-1", metadata: memberMeta,
			call: func(s *admin.Server) error {
				_, err := s.RemoveGroupMember(connecttest.WithRequest(t, ctx, withCaller(&iamv1.RemoveGroupMemberRequest{GroupId: "group-1", Member: member})))
				return err
			},
		},
		{
			name: "CreateCustomRole", action: "iam.roles.create", resourceType: "role",
			resourceID: "role-1", unrefusedResourceID: "", metadata: `{"name":"deployer","permission_keys":["a.b.read","a.b.write"]}`,
			call: func(s *admin.Server) error {
				_, err := s.CreateCustomRole(connecttest.WithRequest(t, ctx, withCaller(&iamv1.CreateCustomRoleRequest{ProjectId: auditProjectID, Name: "deployer", PermissionKeys: []string{"a.b.read", "a.b.write"}})))
				return err
			},
		},
		{
			name: "UpdateCustomRole", action: "iam.roles.update", resourceType: "role",
			resourceID: "role-1", unrefusedResourceID: "role-1", metadata: `{"name":"deployer","permission_keys":["a.b.read"]}`,
			call: func(s *admin.Server) error {
				_, err := s.UpdateCustomRole(connecttest.WithRequest(t, ctx, withCaller(&iamv1.UpdateCustomRoleRequest{RoleId: "role-1", Resource: &iamv1.Role{Etag: admin.RoleETag(repo.Role{Name: "deployer"}), Name: "deployer", PermissionKeys: []string{"a.b.read"}}, UpdateMask: roleFullMask})))
				return err
			},
		},
		{
			name: "DeleteCustomRole", action: "iam.roles.delete", resourceType: "role",
			resourceID: "role-1", unrefusedResourceID: "role-1", metadata: `{"name":"deployer"}`,
			call: func(s *admin.Server) error {
				_, err := s.DeleteCustomRole(connecttest.WithRequest(t, ctx, withCaller(&iamv1.DeleteCustomRoleRequest{RoleId: "role-1"})))
				return err
			},
		},
		{
			name: "CreateRoleBinding", action: "iam.rolebindings.create", resourceType: "role_binding",
			resourceID: "binding-1", unrefusedResourceID: "", metadata: `{"principal_type":"user","principal_id":"user-9","role_id":"role-admin"}`,
			call: func(s *admin.Server) error {
				_, err := s.CreateRoleBinding(connecttest.WithRequest(t, ctx, withCaller(&iamv1.CreateRoleBindingRequest{ProjectId: auditProjectID, Principal: member, RoleId: "role-admin"})))
				return err
			},
		},
		{
			name: "DeleteRoleBinding", action: "iam.rolebindings.delete", resourceType: "role_binding",
			resourceID: "binding-1", unrefusedResourceID: "binding-1", metadata: `{"principal_type":"group","principal_id":"group-9","role_id":"role-admin"}`,
			call: func(s *admin.Server) error {
				_, err := s.DeleteRoleBinding(connecttest.WithRequest(t, ctx, withCaller(&iamv1.DeleteRoleBindingRequest{RoleBindingId: "binding-1"})))
				return err
			},
		},
		{
			name: "ApproveAccessRequest", action: "iam.accessrequests.approve", resourceType: "access_request",
			resourceID: "ar-1", unrefusedResourceID: "ar-1", metadata: `{"requester_type":"service_account","requester_id":"sa-7","requested_role_id":"role-viewer"}`,
			call: func(s *admin.Server) error {
				_, err := s.ApproveAccessRequest(connecttest.WithRequest(t, ctx, withCaller(&iamv1.ApproveAccessRequestRequest{AccessRequestId: "ar-1"})))
				return err
			},
		},
		{
			name: "RejectAccessRequest", action: "iam.accessrequests.reject", resourceType: "access_request",
			resourceID: "ar-1", unrefusedResourceID: "ar-1", metadata: `{"requester_type":"service_account","requester_id":"sa-7","requested_role_id":"role-viewer"}`,
			call: func(s *admin.Server) error {
				_, err := s.RejectAccessRequest(connecttest.WithRequest(t, ctx, withCaller(&iamv1.RejectAccessRequestRequest{AccessRequestId: "ar-1"})))
				return err
			},
		},
	}
}

// assertAuditEvent checks got against the case, for the given outcome and
// resource ID.
func assertAuditEvent(t *testing.T, tc auditCase, got auditlog.Event, outcome auditlog.Outcome, resourceID string) {
	t.Helper()
	want := auditlog.Event{
		ProjectID:    auditProjectID,
		ActorType:    auditlog.ActorUser,
		ActorID:      "caller-1",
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
	if tc.metadata == "" {
		if gotMeta != "" {
			t.Errorf("metadata = %q, want none", gotMeta)
		}
		return
	}
	var gotJSON, wantJSON map[string]any
	if err := json.Unmarshal([]byte(gotMeta), &gotJSON); err != nil {
		t.Fatalf("metadata %q is not valid JSON: %v", gotMeta, err)
	}
	if err := json.Unmarshal([]byte(tc.metadata), &wantJSON); err != nil {
		t.Fatalf("bad test metadata %q: %v", tc.metadata, err)
	}
	if !reflect.DeepEqual(gotJSON, wantJSON) {
		t.Errorf("metadata = %s, want %s", gotMeta, tc.metadata)
	}
}

func TestServer_AuditedRPCs_RecordASuccessEventScopedToTheProject(t *testing.T) {
	for _, tc := range auditCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			s := newAuditedAdminServer(&auditStubs{}, newAllowAllPermissionChecker(), rec)

			// Act
			err := tc.call(s)

			// Assert
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			assertAuditEvent(t, tc, requireOneAdminAuditEvent(t, rec), auditlog.OutcomeSuccess, tc.resourceID)
		})
	}
}

func TestServer_AuditedRPCs_RecordADeniedEventWhenThePermissionIsLacking(t *testing.T) {
	for _, tc := range auditCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			s := newAuditedAdminServer(&auditStubs{}, newDenyAllPermissionChecker(), rec)

			// Act
			err := tc.call(s)

			// Assert
			if connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("%s error = %v, want PermissionDenied", tc.name, err)
			}
			assertAuditEvent(t, tc, requireOneAdminAuditEvent(t, rec), auditlog.OutcomeDenied, tc.unrefusedResourceID)
		})
	}
}

func TestServer_AuditedRPCs_RecordAnErrorEventWhenTheOperationFails(t *testing.T) {
	for _, tc := range auditCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			s := newAuditedAdminServer(&auditStubs{opErr: errors.New("database is down")}, newAllowAllPermissionChecker(), rec)

			// Act
			err := tc.call(s)

			// Assert
			if err == nil {
				t.Fatalf("%s succeeded, want the operation's error", tc.name)
			}
			assertAuditEvent(t, tc, requireOneAdminAuditEvent(t, rec), auditlog.OutcomeError, tc.unrefusedResourceID)
		})
	}
}

func TestServer_AuditedRPCs_RecordNothingWhenTheTargetDoesNotExist(t *testing.T) {
	// Arrange: a call naming a resource that is not there has no project to
	// scope an event to.
	for _, tc := range auditCases(t) {
		if tc.unrefusedResourceID == "" {
			continue // creates never look anything up
		}
		t.Run(tc.name, func(t *testing.T) {
			rec := &fakeAuditRecorder{}
			s := newAuditedAdminServer(&auditStubs{getErr: repo.ErrNotFound}, newAllowAllPermissionChecker(), rec)

			// Act
			err := tc.call(s)

			// Assert
			if connect.CodeOf(err) != connect.CodeNotFound {
				t.Fatalf("%s error = %v, want NotFound", tc.name, err)
			}
			if len(rec.Events) != 0 {
				t.Errorf("recorded %+v, want nothing", rec.Events)
			}
		})
	}
}

func TestServer_AuditedRPCs_RecordNothingWhenTheCallerIsUnknown(t *testing.T) {
	// Arrange: no ForwardAuth headers - the request was refused before it reached
	// the operation, and an event needs an actor.
	rec := &fakeAuditRecorder{}
	s := newAuditedAdminServer(&auditStubs{}, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.CreateGroup(connecttest.WithRequest(t, context.Background(), &iamv1.CreateGroupRequest{ProjectId: auditProjectID, Name: "team"}))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("CreateGroup error = %v, want Unauthenticated", err)
	}
	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v, want nothing", rec.Events)
	}
}

func TestServer_AuditedRPCs_RecordAnUnreachableAuthorizerAsAnErrorNotADenial(t *testing.T) {
	// Arrange: the RPC fails closed either way, but an outage must not read in the
	// audit trail as the caller having been refused.
	rec := &fakeAuditRecorder{}
	authz := &fakePermissionChecker{Err: errors.New("iam authz unreachable")}
	s := newAuditedAdminServer(&auditStubs{}, authz, rec)

	// Act
	_, err := s.CreateGroup(connecttest.WithRequest(t, context.Background(), withCaller(&iamv1.CreateGroupRequest{ProjectId: auditProjectID, Name: "team"})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("CreateGroup error = %v, want PermissionDenied (fail closed)", err)
	}
	if got := requireOneAdminAuditEvent(t, rec).Outcome; got != auditlog.OutcomeError {
		t.Errorf("Outcome = %q, want %q", got, auditlog.OutcomeError)
	}
}

func TestServer_AuditedRPCs_DoNotRecordARefusedCallersProjectIDUnlessItIsARealOne(t *testing.T) {
	// Arrange: the project_id of a Create is the caller's to choose, and a refused
	// caller could otherwise write events under any scope it likes.
	rec := &fakeAuditRecorder{}
	s := newAuditedAdminServer(&auditStubs{}, newDenyAllPermissionChecker(), rec)

	// Act
	_, err := s.CreateGroup(connecttest.WithRequest(t, context.Background(), withCaller(&iamv1.CreateGroupRequest{ProjectId: "anything-i-like", Name: "team"})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("CreateGroup error = %v, want PermissionDenied", err)
	}
	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v, want nothing under a project_id that is not a UUID", rec.Events)
	}
}

func TestServer_AuditedRPCs_AttributeTheCallerByPrincipalType(t *testing.T) {
	tests := []struct {
		name      string
		principal string
		operator  bool
		wantType  auditlog.ActorType
	}{
		{"user", "user", false, auditlog.ActorUser},
		{"service account", "service_account", false, auditlog.ActorServiceAccount},
		{"platform operator acting through a tenant role binding", "user", true, auditlog.ActorOperator},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			s := newAuditedAdminServer(&auditStubs{}, newAllowAllPermissionChecker(), rec)
			req := &iamv1.CreateGroupRequest{ProjectId: auditProjectID, Name: "team"}
			connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, tt.principal)
			connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "caller-9")
			if tt.operator {
				connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
			}

			// Act
			_, err := s.CreateGroup(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			if err != nil {
				t.Fatalf("CreateGroup: %v", err)
			}
			got := requireOneAdminAuditEvent(t, rec)
			if got.ActorType != tt.wantType || got.ActorID != "caller-9" {
				t.Errorf("actor = %s/%s, want %s/caller-9", got.ActorType, got.ActorID, tt.wantType)
			}
		})
	}
}

func TestServer_AuditedRPCs_NeverPutAClientSecretInAnEvent(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	s := newAuditedAdminServer(&auditStubs{secret: "TOP-SECRET-VALUE"}, newAllowAllPermissionChecker(), rec)

	// Act
	if _, err := s.CreateServiceAccount(connecttest.WithRequest(t, context.Background(), withCaller(&iamv1.CreateServiceAccountRequest{ProjectId: auditProjectID, Name: "ci"}))); err != nil {
		t.Fatalf("CreateServiceAccount: %v", err)
	}
	if _, err := s.RotateServiceAccountKey(connecttest.WithRequest(t, context.Background(), withCaller(&iamv1.RotateServiceAccountKeyRequest{ServiceAccountId: "sa-1"}))); err != nil {
		t.Fatalf("RotateServiceAccountKey: %v", err)
	}

	// Assert
	if len(rec.Events) != 2 {
		t.Fatalf("recorded %d events, want 2", len(rec.Events))
	}
	for _, e := range rec.Events {
		if b, _ := json.Marshal(e); strings.Contains(string(b), "TOP-SECRET-VALUE") {
			t.Errorf("event %s carries the client secret", b)
		}
	}
}

func TestServer_AuditedRPCs_BoundCallerControlledValuesInMetadata(t *testing.T) {
	// Arrange: the writer refuses metadata over 16 KiB and the sender never
	// resends a refused event, so an unbounded name or key list would let a caller
	// make its own event vanish.
	rec := &fakeAuditRecorder{}
	s := newAuditedAdminServer(&auditStubs{}, newAllowAllPermissionChecker(), rec)
	longName := strings.Repeat("あ", 5000) // 15000 bytes; the cut must not split a rune
	keys := make([]string, 2000)
	for i := range keys {
		keys[i] = strings.Repeat("k", 100)
	}

	// Act
	_, errGroup := s.CreateGroup(connecttest.WithRequest(t, context.Background(), withCaller(&iamv1.CreateGroupRequest{ProjectId: auditProjectID, Name: longName})))
	_, errRole := s.CreateCustomRole(connecttest.WithRequest(t, context.Background(), withCaller(&iamv1.CreateCustomRoleRequest{ProjectId: auditProjectID, Name: "deployer", PermissionKeys: keys})))

	// Assert
	if errGroup != nil || errRole != nil {
		t.Fatalf("CreateGroup: %v, CreateCustomRole: %v", errGroup, errRole)
	}
	if len(rec.Events) != 2 {
		t.Fatalf("recorded %d events, want 2", len(rec.Events))
	}
	for _, e := range rec.Events {
		if len(e.Metadata) > 12<<10 {
			t.Errorf("%s metadata is %d bytes, want it well under the writer's 16 KiB limit", e.Action, len(e.Metadata))
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(e.Metadata), &v); err != nil {
			t.Errorf("%s metadata is not valid JSON: %v", e.Action, err)
		}
	}
}

func TestServer_CreateCustomRole_BoundsTheEncodedMetadataNotJustTheRawKeys(t *testing.T) {
	// Arrange: JSON turns each of <, > and & into a 6-byte escape, so 64 keys of
	// 128 such bytes are under 9 KiB raw and about 49 KiB encoded. The writer
	// refuses over 16 KiB and the sender never resends, so a refused caller could
	// otherwise make its own event vanish.
	rec := &fakeAuditRecorder{}
	s := newAuditedAdminServer(&auditStubs{}, newDenyAllPermissionChecker(), rec)
	keys := make([]string, 64)
	for i := range keys {
		keys[i] = strings.Repeat("<", 128)
	}

	// Act
	_, err := s.CreateCustomRole(connecttest.WithRequest(t, context.Background(), withCaller(&iamv1.CreateCustomRoleRequest{ProjectId: auditProjectID, Name: "deployer", PermissionKeys: keys})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("CreateCustomRole error = %v, want PermissionDenied", err)
	}
	got := requireOneAdminAuditEvent(t, rec)
	if len(got.Metadata) > 12<<10 {
		t.Errorf("metadata is %d bytes encoded, want it well under the writer's 16 KiB limit", len(got.Metadata))
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(got.Metadata), &meta); err != nil {
		t.Fatalf("metadata is not valid JSON: %v", err)
	}
	if meta["name"] != "deployer" {
		t.Errorf("metadata %v lost the role's name", meta)
	}
}

func TestServer_AuditedRPCs_RecordAProjectIDInItsCanonicalLowercaseForm(t *testing.T) {
	// Arrange: ValidProjectID accepts either case and Postgres normalizes a uuid
	// to lowercase, so an event kept under the caller's casing would sit in a
	// scope the tenant's own (lowercase) queries never read.
	rec := &fakeAuditRecorder{}
	s := newAuditedAdminServer(&auditStubs{}, newAllowAllPermissionChecker(), rec)
	upper := strings.ToUpper(auditProjectID)

	// Act
	_, err := s.CreateGroup(connecttest.WithRequest(t, context.Background(), withCaller(&iamv1.CreateGroupRequest{ProjectId: upper, Name: "team"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	if got := requireOneAdminAuditEvent(t, rec).ProjectID; got != auditProjectID {
		t.Errorf("ProjectID = %q, want %q", got, auditProjectID)
	}
}

func TestServer_CreateCustomRole_RecordsSuccessEvenWhenBuildingTheResponseFails(t *testing.T) {
	// Arrange: the role is created before the response is built, so a failure to
	// load the permission catalog afterwards must not turn the record into an error.
	rec := &fakeAuditRecorder{}
	s := admin.NewServer(nil, nil, nil, nil, auditRoles{&auditStubs{}}, nil,
		&fakePermissionCatalogReader{err: errors.New("catalog unavailable")}, nil, newAllowAllPermissionChecker(),
		admin.WithAuditRecorder(rec))

	// Act
	_, err := s.CreateCustomRole(connecttest.WithRequest(t, context.Background(), withCaller(&iamv1.CreateCustomRoleRequest{ProjectId: auditProjectID, Name: "deployer"})))

	// Assert
	if err == nil {
		t.Fatal("CreateCustomRole succeeded, want the catalog error")
	}
	got := requireOneAdminAuditEvent(t, rec)
	if got.Outcome != auditlog.OutcomeSuccess || got.ResourceID != "role-1" {
		t.Errorf("event = %+v, want a success for role-1: the role was created", got)
	}
}

func TestServer_ReadRPCs_RecordNothing(t *testing.T) {
	// Arrange: audit-log-design.md 1.1節 records changes and security decisions,
	// not reads.
	rec := &fakeAuditRecorder{}
	s := newAuditedAdminServer(&auditStubs{}, newAllowAllPermissionChecker(), rec)
	ctx := context.Background()

	// Act
	_, _ = s.GetGroup(connecttest.WithRequest(t, ctx, withCaller(&iamv1.GetGroupRequest{GroupId: "group-1"})))
	_, _ = s.ListGroups(connecttest.WithRequest(t, ctx, withCaller(&iamv1.ListGroupsRequest{ProjectId: auditProjectID})))
	_, _ = s.ListGroupMembers(connecttest.WithRequest(t, ctx, withCaller(&iamv1.ListGroupMembersRequest{GroupId: "group-1"})))
	_, _ = s.GetServiceAccount(connecttest.WithRequest(t, ctx, withCaller(&iamv1.GetServiceAccountRequest{ServiceAccountId: "sa-1"})))
	_, _ = s.ListServiceAccounts(connecttest.WithRequest(t, ctx, withCaller(&iamv1.ListServiceAccountsRequest{ProjectId: auditProjectID})))
	_, _ = s.GetRole(connecttest.WithRequest(t, ctx, withCaller(&iamv1.GetRoleRequest{RoleId: "role-1"})))
	_, _ = s.ListRoles(connecttest.WithRequest(t, ctx, withCaller(&iamv1.ListRolesRequest{ProjectId: auditProjectID})))
	_, _ = s.ListRoleBindings(connecttest.WithRequest(t, ctx, withCaller(&iamv1.ListRoleBindingsRequest{ProjectId: auditProjectID})))
	_, _ = s.ListAccessRequests(connecttest.WithRequest(t, ctx, withCaller(&iamv1.ListAccessRequestsRequest{ProjectId: auditProjectID})))

	// Assert
	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v for read-only RPCs, want nothing", rec.Events)
	}
}

func TestServer_WithoutARecorder_StillServesAuditedRPCs(t *testing.T) {
	// Arrange: no option, and a nil recorder, both mean "audit is off".
	for name, opts := range map[string][]admin.ServerOption{
		"no option":    nil,
		"nil recorder": {admin.WithAuditRecorder(nil)},
	} {
		t.Run(name, func(t *testing.T) {
			stubs := &auditStubs{}
			s := admin.NewServer(nil, nil, auditGroups{stubs}, nil, nil, nil, nil, nil, newAllowAllPermissionChecker(), opts...)

			// Act
			_, err := s.CreateGroup(connecttest.WithRequest(t, context.Background(), withCaller(&iamv1.CreateGroupRequest{ProjectId: auditProjectID, Name: "team"})))

			// Assert
			if err != nil {
				t.Fatalf("CreateGroup: %v", err)
			}
		})
	}
}

func TestServer_AuditedRPCs_RecordTheClientTheCallersTokenWasIssuedTo(t *testing.T) {
	tests := []struct {
		name     string
		authz    func() *fakePermissionChecker
		call     func(s *admin.Server, clientID string) error
		outcome  auditlog.Outcome
		metadata string
	}{
		{
			name:  "next to the metadata an RPC already records",
			authz: newAllowAllPermissionChecker,
			call: func(s *admin.Server, clientID string) error {
				req := &iamv1.CreateGroupRequest{ProjectId: auditProjectID, Name: "team"}
				setCaller(connecttest.Header(req), clientID)
				_, err := s.CreateGroup(connecttest.WithRequest(t, context.Background(), req))
				return err
			},
			outcome:  auditlog.OutcomeSuccess,
			metadata: `{"name":"team","client_id":"mcp-client"}`,
		},
		{
			name:  "as the only metadata of an RPC that records none",
			authz: newAllowAllPermissionChecker,
			call: func(s *admin.Server, clientID string) error {
				req := &iamv1.RotateServiceAccountKeyRequest{ServiceAccountId: "sa-1"}
				setCaller(connecttest.Header(req), clientID)
				_, err := s.RotateServiceAccountKey(connecttest.WithRequest(t, context.Background(), req))
				return err
			},
			outcome:  auditlog.OutcomeSuccess,
			metadata: `{"client_id":"mcp-client"}`,
		},
		{
			name:  "on a refused call too, since which client tried it is the point",
			authz: newDenyAllPermissionChecker,
			call: func(s *admin.Server, clientID string) error {
				req := &iamv1.CreateGroupRequest{ProjectId: auditProjectID, Name: "team"}
				setCaller(connecttest.Header(req), clientID)
				_, err := s.CreateGroup(connecttest.WithRequest(t, context.Background(), req))
				return err
			},
			outcome:  auditlog.OutcomeDenied,
			metadata: `{"name":"team","client_id":"mcp-client"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			s := newAuditedAdminServer(&auditStubs{}, tt.authz(), rec)

			// Act
			_ = tt.call(s, "mcp-client")

			// Assert
			got := requireOneAdminAuditEvent(t, rec)
			if got.Outcome != tt.outcome {
				t.Errorf("outcome = %s, want %s", got.Outcome, tt.outcome)
			}
			var gotJSON, wantJSON map[string]any
			if err := json.Unmarshal([]byte(got.Metadata), &gotJSON); err != nil {
				t.Fatalf("metadata %q is not valid JSON: %v", got.Metadata, err)
			}
			_ = json.Unmarshal([]byte(tt.metadata), &wantJSON)
			if !reflect.DeepEqual(gotJSON, wantJSON) {
				t.Errorf("metadata = %s, want %s", got.Metadata, tt.metadata)
			}
		})
	}
}

func TestServer_AuditedRPCs_RecordNoClientIDWhenTheCallersTokenHasNone(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	s := newAuditedAdminServer(&auditStubs{}, newAllowAllPermissionChecker(), rec)
	req := &iamv1.CreateGroupRequest{ProjectId: auditProjectID, Name: "team"}
	setCaller(connecttest.Header(req), "")

	// Act
	_, err := s.CreateGroup(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	if got := requireOneAdminAuditEvent(t, rec).Metadata; got != `{"name":"team"}` {
		t.Errorf("metadata = %s, want the RPC's own metadata only", got)
	}
}

// setCaller sets the headers ForwardAuth would for a user's token; an empty
// clientID leaves the client header off, as for a token without a client_id.
func setCaller(h http.Header, clientID string) {
	h.Set(forwardauth.HeaderPrincipalType, "user")
	h.Set(forwardauth.HeaderPrincipalID, "caller-1")
	if clientID != "" {
		h.Set(forwardauth.HeaderPrincipalClientID, clientID)
	}
}
