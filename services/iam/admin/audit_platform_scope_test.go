package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/auditlog"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

// platformScopeFixture holds the collaborators behind the audited
// platform-scope RPCs (audit-log-design.md 1.1節: permission management and
// internal service accounts), so a test can make one of them fail.
type platformScopeFixture struct {
	operators *fakePlatformOperatorGuard
	trusted   *fakePlatformTrustedSystemServices
	accounts  *fakePlatformAccounts
}

func newPlatformScopeFixture() *platformScopeFixture {
	return &platformScopeFixture{
		operators: &fakePlatformOperatorGuard{},
		trusted:   &fakePlatformTrustedSystemServices{},
		accounts: &fakePlatformAccounts{
			createAccount: repo.ServiceAccount{
				ID: "sa-2", ProjectID: platformTestPlaceholderProjectID, Name: "audit-log-service",
				HydraClientID: new("client-def"),
			},
			createSecret:   "created-s3cr3t",
			rotateClientID: "client-def",
			rotateSecret:   "rotated-s3cr3t",
		},
	}
}

func (f *platformScopeFixture) server(opts ...admin.PlatformServerOption) *admin.PlatformServer {
	return admin.NewPlatformServer(&fakeCatalogService{}, rolePermissionCatalog(), f.accounts, nil,
		platformTestPlaceholderProjectID, &fakeAccessRequestService{}, f.operators, f.trusted, &fakePlatformRoleBindingCreator{}, &fakePlatformServiceGroups{},
		opts...)
}

func (f *platformScopeFixture) auditedServer(rec auditlog.Recorder) *admin.PlatformServer {
	return f.server(admin.WithPlatformAuditRecorder(rec))
}

// platformScopeCase is one audited platform-scope RPC. Every one of them is
// Operator-only.
type platformScopeCase struct {
	name string
	// call makes the RPC as an Operator, or (refused) as a user who is not one.
	call func(s *admin.PlatformServer, refused bool) error
	// unauthenticated makes the RPC with no ForwardAuth headers at all.
	unauthenticated func(s *admin.PlatformServer) error
	// fail makes the operation itself fail once the guard has passed.
	fail func(f *platformScopeFixture, err error)

	action       string
	resourceType string
	// resourceID is what the request names, so a refused or failed call records
	// it too. resourceIDOnSuccess, when set, is what a success records instead
	// (an operation that makes its resource).
	resourceID          string
	resourceIDOnSuccess string
	// metadata is what every outcome records; successMetadata, when set, is what
	// a success records instead. Both are compared as JSON, or as "".
	metadata        string
	successMetadata string
}

func operatorOrNot[T any](req *T, refused bool) *T {
	if refused {
		return withNonOperatorCallerHeaders(req)
	}
	return withOperatorCallerHeaders(req)
}

func platformScopeCases(t testing.TB) []platformScopeCase {
	ctx := context.Background()
	return []platformScopeCase{
		{
			name: "GrantOperator",
			call: func(s *admin.PlatformServer, refused bool) error {
				_, err := s.GrantOperator(connecttest.WithRequest(t, ctx, operatorOrNot(&iamv1.GrantOperatorRequest{UserId: "user-2"}, refused)))
				return err
			},
			unauthenticated: func(s *admin.PlatformServer) error {
				_, err := s.GrantOperator(connecttest.WithRequest(t, ctx, &iamv1.GrantOperatorRequest{UserId: "user-2"}))
				return err
			},
			fail:         func(f *platformScopeFixture, err error) { f.operators.grantErr = err },
			action:       "iam.operators.grant",
			resourceType: "operator",
			resourceID:   "user-2",
		},
		{
			name: "RevokeOperator",
			call: func(s *admin.PlatformServer, refused bool) error {
				_, err := s.RevokeOperator(connecttest.WithRequest(t, ctx, operatorOrNot(&iamv1.RevokeOperatorRequest{UserId: "user-2"}, refused)))
				return err
			},
			unauthenticated: func(s *admin.PlatformServer) error {
				_, err := s.RevokeOperator(connecttest.WithRequest(t, ctx, &iamv1.RevokeOperatorRequest{UserId: "user-2"}))
				return err
			},
			fail:         func(f *platformScopeFixture, err error) { f.operators.revokeErr = err },
			action:       "iam.operators.revoke",
			resourceType: "operator",
			resourceID:   "user-2",
		},
		{
			name: "RegisterTrustedSystemService",
			call: func(s *admin.PlatformServer, refused bool) error {
				_, err := s.RegisterTrustedSystemService(connecttest.WithRequest(t, ctx, operatorOrNot(&iamv1.RegisterTrustedSystemServiceRequest{
					ServiceAccountId: "sa-9", ServiceName: "audit", OperatorEndpoint: "http://audit-operator.internal", ServiceGroup: "audit",
				}, refused)))
				return err
			},
			unauthenticated: func(s *admin.PlatformServer) error {
				_, err := s.RegisterTrustedSystemService(connecttest.WithRequest(t, ctx, &iamv1.RegisterTrustedSystemServiceRequest{ServiceAccountId: "sa-9"}))
				return err
			},
			fail:         func(f *platformScopeFixture, err error) { f.trusted.registerErr = err },
			action:       "iam.trustedsystemservices.register",
			resourceType: "trusted_system_service",
			resourceID:   "sa-9",
			metadata:     `{"service_name":"audit","operator_endpoint":"http://audit-operator.internal","service_group":"audit"}`,
		},
		{
			name: "RevokeTrustedSystemService",
			call: func(s *admin.PlatformServer, refused bool) error {
				_, err := s.RevokeTrustedSystemService(connecttest.WithRequest(t, ctx, operatorOrNot(&iamv1.RevokeTrustedSystemServiceRequest{ServiceAccountId: "sa-9"}, refused)))
				return err
			},
			unauthenticated: func(s *admin.PlatformServer) error {
				_, err := s.RevokeTrustedSystemService(connecttest.WithRequest(t, ctx, &iamv1.RevokeTrustedSystemServiceRequest{ServiceAccountId: "sa-9"}))
				return err
			},
			fail:         func(f *platformScopeFixture, err error) { f.trusted.revokeErr = err },
			action:       "iam.trustedsystemservices.revoke",
			resourceType: "trusted_system_service",
			resourceID:   "sa-9",
		},
		{
			name: "SetOperatorNotificationRecipient",
			call: func(s *admin.PlatformServer, refused bool) error {
				_, err := s.SetOperatorNotificationRecipient(connecttest.WithRequest(t, ctx, operatorOrNot(&iamv1.SetOperatorNotificationRecipientRequest{ServiceAccountId: "sa-9", Receives: true}, refused)))
				return err
			},
			unauthenticated: func(s *admin.PlatformServer) error {
				_, err := s.SetOperatorNotificationRecipient(connecttest.WithRequest(t, ctx, &iamv1.SetOperatorNotificationRecipientRequest{ServiceAccountId: "sa-9", Receives: true}))
				return err
			},
			fail:         func(f *platformScopeFixture, err error) { f.trusted.setNotifyErr = err },
			action:       "iam.trustedsystemservices.setOperatorNotificationRecipient",
			resourceType: "trusted_system_service",
			resourceID:   "sa-9",
			metadata:     `{"receives":true}`,
		},
		{
			name: "CreateInternalServiceAccount",
			call: func(s *admin.PlatformServer, refused bool) error {
				_, err := s.CreateInternalServiceAccount(connecttest.WithRequest(t, ctx, operatorOrNot(&iamv1.CreateInternalServiceAccountRequest{Name: "audit-log-service"}, refused)))
				return err
			},
			unauthenticated: func(s *admin.PlatformServer) error {
				_, err := s.CreateInternalServiceAccount(connecttest.WithRequest(t, ctx, &iamv1.CreateInternalServiceAccountRequest{Name: "audit-log-service"}))
				return err
			},
			fail:                func(f *platformScopeFixture, err error) { f.accounts.createErr = err },
			action:              "iam.internalserviceaccounts.create",
			resourceType:        "service_account",
			resourceIDOnSuccess: "sa-2",
			metadata:            `{"name":"audit-log-service"}`,
			successMetadata:     `{"name":"audit-log-service","already_existed":false}`,
		},
		{
			name: "RotateServiceAccountSecret",
			call: func(s *admin.PlatformServer, refused bool) error {
				_, err := s.RotateServiceAccountSecret(connecttest.WithRequest(t, ctx, operatorOrNot(&iamv1.RotateServiceAccountSecretRequest{ServiceAccountId: "sa-2"}, refused)))
				return err
			},
			unauthenticated: func(s *admin.PlatformServer) error {
				_, err := s.RotateServiceAccountSecret(connecttest.WithRequest(t, ctx, &iamv1.RotateServiceAccountSecretRequest{ServiceAccountId: "sa-2"}))
				return err
			},
			fail:         func(f *platformScopeFixture, err error) { f.accounts.rotateErr = err },
			action:       "iam.internalserviceaccounts.rotateSecret",
			resourceType: "service_account",
			resourceID:   "sa-2",
		},
	}
}

func assertPlatformScopeEvent(t *testing.T, tc platformScopeCase, got auditlog.Event, actorType auditlog.ActorType, outcome auditlog.Outcome, wantMetadata string) {
	t.Helper()
	resourceID := tc.resourceID
	if outcome == auditlog.OutcomeSuccess && tc.resourceIDOnSuccess != "" {
		resourceID = tc.resourceIDOnSuccess
	}
	want := auditlog.Event{
		// The fixed internal project, never a value from the request.
		ProjectID:    platformTestPlaceholderProjectID,
		ActorType:    actorType,
		ActorID:      "operator-1",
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

func TestPlatformServer_PlatformScopeRPCs_RecordASuccessEventUnderTheInternalProject(t *testing.T) {
	for _, tc := range platformScopeCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			s := newPlatformScopeFixture().auditedServer(rec)
			wantMetadata := tc.metadata
			if tc.successMetadata != "" {
				wantMetadata = tc.successMetadata
			}

			// Act
			err := tc.call(s, false)

			// Assert
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			assertPlatformScopeEvent(t, tc, requireOneAdminAuditEvent(t, rec), auditlog.ActorOperator, auditlog.OutcomeSuccess, wantMetadata)
		})
	}
}

func TestPlatformServer_PlatformScopeRPCs_RecordADeniedEventWhenTheCallerIsNotAnOperator(t *testing.T) {
	for _, tc := range platformScopeCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			s := newPlatformScopeFixture().auditedServer(rec)

			// Act
			err := tc.call(s, true)

			// Assert
			if connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("%s error = %v, want PermissionDenied", tc.name, err)
			}
			// A user who tried to appoint an Operator, or to trust a service, is the
			// event most worth having, so the target is recorded even though nothing
			// happened.
			assertPlatformScopeEvent(t, tc, requireOneAdminAuditEvent(t, rec), auditlog.ActorUser, auditlog.OutcomeDenied, tc.metadata)
		})
	}
}

func TestPlatformServer_PlatformScopeRPCs_RecordAnErrorEventWhenTheOperationFails(t *testing.T) {
	for _, tc := range platformScopeCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			f := newPlatformScopeFixture()
			tc.fail(f, errors.New("database is down"))
			s := f.auditedServer(rec)

			// Act
			err := tc.call(s, false)

			// Assert
			if err == nil {
				t.Fatalf("%s succeeded, want the operation's error", tc.name)
			}
			assertPlatformScopeEvent(t, tc, requireOneAdminAuditEvent(t, rec), auditlog.ActorOperator, auditlog.OutcomeError, tc.metadata)
		})
	}
}

func TestPlatformServer_RevokeOperator_RecordsAnErrorWhenItWouldLeaveNoOperator(t *testing.T) {
	// Arrange: a refusal that is the operation's own rule, not the caller lacking
	// a permission; the trail says the revoke did not happen.
	rec := &fakeAuditRecorder{}
	f := newPlatformScopeFixture()
	f.operators.revokeErr = admin.ErrLastPlatformOperator
	s := f.auditedServer(rec)

	// Act
	_, err := s.RevokeOperator(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.RevokeOperatorRequest{UserId: "operator-1"})))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("RevokeOperator error = %v, want FailedPrecondition", err)
	}
	if got := requireOneAdminAuditEvent(t, rec); got.Outcome != auditlog.OutcomeError || got.Action != "iam.operators.revoke" {
		t.Errorf("event = %+v, want an error event for iam.operators.revoke", got)
	}
}

func TestPlatformServer_CreateInternalServiceAccount_RecordsWhetherItCreatedTheAccount(t *testing.T) {
	// Arrange: a re-run finds the existing account and issues no secret; the event
	// says so rather than reading as a second creation.
	rec := &fakeAuditRecorder{}
	f := newPlatformScopeFixture()
	f.accounts.listAccounts = []repo.ServiceAccount{f.accounts.createAccount}
	s := f.auditedServer(rec)

	// Act
	_, err := s.CreateInternalServiceAccount(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.CreateInternalServiceAccountRequest{Name: "audit-log-service"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateInternalServiceAccount: %v", err)
	}
	got := requireOneAdminAuditEvent(t, rec)
	var meta map[string]any
	if err := json.Unmarshal([]byte(got.Metadata), &meta); err != nil {
		t.Fatalf("metadata %q is not valid JSON: %v", got.Metadata, err)
	}
	if meta["already_existed"] != true {
		t.Errorf("metadata = %s, want already_existed true", got.Metadata)
	}
	if got.ResourceID != "sa-2" {
		t.Errorf("ResourceID = %q, want the existing account sa-2", got.ResourceID)
	}
}

func TestPlatformServer_TrustedSystemServiceRPCs_SayWhenTheRegistryChangedDespiteTheError(t *testing.T) {
	// Arrange: the registry is written before the Hydra audience is updated, so a
	// Hydra failure returns an error after the service's trust has already
	// changed. An error event alone would read as nothing having happened.
	registryChanged := fmt.Errorf("granting the audit ingest audience failed: %w", admin.ErrRegistryUpdated)
	cases := []struct {
		name         string
		call         func(s *admin.PlatformServer) error
		fail         func(f *platformScopeFixture)
		wantMetadata string
	}{
		{
			name: "RegisterTrustedSystemService",
			call: func(s *admin.PlatformServer) error {
				_, err := s.RegisterTrustedSystemService(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.RegisterTrustedSystemServiceRequest{
					ServiceAccountId: "sa-9", ServiceName: "audit", OperatorEndpoint: "http://audit-operator.internal", ServiceGroup: "audit",
				})))
				return err
			},
			fail:         func(f *platformScopeFixture) { f.trusted.registerErr = registryChanged },
			wantMetadata: `{"service_name":"audit","operator_endpoint":"http://audit-operator.internal","service_group":"audit","registry_updated":true}`,
		},
		{
			name: "RevokeTrustedSystemService",
			call: func(s *admin.PlatformServer) error {
				_, err := s.RevokeTrustedSystemService(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.RevokeTrustedSystemServiceRequest{ServiceAccountId: "sa-9"})))
				return err
			},
			fail:         func(f *platformScopeFixture) { f.trusted.revokeErr = registryChanged },
			wantMetadata: `{"registry_updated":true}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &fakeAuditRecorder{}
			f := newPlatformScopeFixture()
			tc.fail(f)
			s := f.auditedServer(rec)

			// Act
			err := tc.call(s)

			// Assert
			if err == nil {
				t.Fatalf("%s succeeded, want the Hydra failure", tc.name)
			}
			got := requireOneAdminAuditEvent(t, rec)
			if got.Outcome != auditlog.OutcomeError {
				t.Errorf("Outcome = %q, want %q: the RPC did fail", got.Outcome, auditlog.OutcomeError)
			}
			var gotJSON, wantJSON map[string]any
			if err := json.Unmarshal([]byte(got.Metadata), &gotJSON); err != nil {
				t.Fatalf("metadata %q is not valid JSON: %v", got.Metadata, err)
			}
			_ = json.Unmarshal([]byte(tc.wantMetadata), &wantJSON)
			if !reflect.DeepEqual(gotJSON, wantJSON) {
				t.Errorf("metadata = %s, want %s", got.Metadata, tc.wantMetadata)
			}
		})
	}
}

func TestPlatformServer_CreateInternalServiceAccount_RecordsAnErrorForAnEmptyName(t *testing.T) {
	// Arrange: an Operator's rejected request is still an attempt worth seeing, and
	// nothing was created.
	rec := &fakeAuditRecorder{}
	f := newPlatformScopeFixture()
	s := f.auditedServer(rec)

	// Act
	_, err := s.CreateInternalServiceAccount(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.CreateInternalServiceAccountRequest{Name: ""})))

	// Assert
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("CreateInternalServiceAccount error = %v, want InvalidArgument", err)
	}
	got := requireOneAdminAuditEvent(t, rec)
	if got.Outcome != auditlog.OutcomeError || got.ResourceID != "" || got.Action != "iam.internalserviceaccounts.create" {
		t.Errorf("event = %+v, want an error event for the create with no resource", got)
	}
}

func TestPlatformServer_PlatformScopeRPCs_NeverRecordAClientSecret(t *testing.T) {
	// Arrange: the secrets these RPCs return exist only in the response.
	rec := &fakeAuditRecorder{}
	s := newPlatformScopeFixture().auditedServer(rec)
	ctx := context.Background()

	// Act
	_, errCreate := s.CreateInternalServiceAccount(connecttest.WithRequest(t, ctx, withOperatorCallerHeaders(&iamv1.CreateInternalServiceAccountRequest{Name: "audit-log-service"})))
	_, errRotate := s.RotateServiceAccountSecret(connecttest.WithRequest(t, ctx, withOperatorCallerHeaders(&iamv1.RotateServiceAccountSecretRequest{ServiceAccountId: "sa-2"})))

	// Assert
	if errCreate != nil || errRotate != nil {
		t.Fatalf("CreateInternalServiceAccount: %v, RotateServiceAccountSecret: %v", errCreate, errRotate)
	}
	if len(rec.Events) != 2 {
		t.Fatalf("recorded %d events, want 2", len(rec.Events))
	}
	for _, e := range rec.Events {
		if all := strings.Join([]string{e.ActorID, e.Action, e.ResourceType, e.ResourceID, e.Metadata}, "|"); strings.Contains(all, "s3cr3t") {
			t.Errorf("%s event carries a client secret: %+v", e.Action, e)
		}
	}
}

func TestPlatformServer_PlatformScopeRPCs_RecordNothingWhenTheCallerIsUnknown(t *testing.T) {
	// Arrange: no ForwardAuth headers - the request was refused before it reached
	// the operation, and an event needs an actor.
	for _, tc := range platformScopeCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			rec := &fakeAuditRecorder{}
			s := newPlatformScopeFixture().auditedServer(rec)

			// Act
			err := tc.unauthenticated(s)

			// Assert
			if connect.CodeOf(err) != connect.CodeUnauthenticated {
				t.Fatalf("%s error = %v, want Unauthenticated", tc.name, err)
			}
			if len(rec.Events) != 0 {
				t.Errorf("recorded %+v, want nothing", rec.Events)
			}
		})
	}
}

func TestPlatformServer_PlatformScopeRPCs_BoundCallerControlledValues(t *testing.T) {
	// Arrange: the writer refuses metadata over 16 KiB and a resource_id over 256
	// bytes, and the sender never resends a refused event, so an unbounded value
	// would let a caller make its own event vanish. The cut must not split a rune.
	rec := &fakeAuditRecorder{}
	s := newPlatformScopeFixture().auditedServer(rec)
	long := strings.Repeat("あ", 5000) // 15000 bytes
	ctx := context.Background()

	// Act
	errs := []error{
		func() error {
			_, err := s.GrantOperator(connecttest.WithRequest(t, ctx, withOperatorCallerHeaders(&iamv1.GrantOperatorRequest{UserId: long})))
			return err
		}(),
		func() error {
			_, err := s.RegisterTrustedSystemService(connecttest.WithRequest(t, ctx, withOperatorCallerHeaders(&iamv1.RegisterTrustedSystemServiceRequest{
				ServiceAccountId: long, ServiceName: long, OperatorEndpoint: long,
			})))
			return err
		}(),
		func() error {
			_, err := s.CreateInternalServiceAccount(connecttest.WithRequest(t, ctx, withOperatorCallerHeaders(&iamv1.CreateInternalServiceAccountRequest{Name: long})))
			return err
		}(),
		func() error {
			_, err := s.RotateServiceAccountSecret(connecttest.WithRequest(t, ctx, withOperatorCallerHeaders(&iamv1.RotateServiceAccountSecretRequest{ServiceAccountId: long})))
			return err
		}(),
		func() error {
			_, err := s.RevokeOperator(connecttest.WithRequest(t, ctx, withOperatorCallerHeaders(&iamv1.RevokeOperatorRequest{UserId: long})))
			return err
		}(),
		func() error {
			_, err := s.RevokeTrustedSystemService(connecttest.WithRequest(t, ctx, withOperatorCallerHeaders(&iamv1.RevokeTrustedSystemServiceRequest{ServiceAccountId: long})))
			return err
		}(),
	}

	// Assert
	for i, err := range errs {
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if len(rec.Events) != len(errs) {
		t.Fatalf("recorded %d events, want %d", len(rec.Events), len(errs))
	}
	for _, e := range rec.Events {
		if len(e.ResourceID) > 256 {
			t.Errorf("%s ResourceID is %d bytes, want at most 256", e.Action, len(e.ResourceID))
		}
		if !utf8.ValidString(e.ResourceID) {
			t.Errorf("%s ResourceID is cut mid-rune", e.Action)
		}
		// Up to three fields cut to 256 bytes each stays under 1 KiB.
		if len(e.Metadata) > 1<<10 {
			t.Errorf("%s metadata is %d bytes, want each caller-controlled value cut to 256 bytes", e.Action, len(e.Metadata))
		}
		if e.Metadata != "" {
			var v map[string]any
			if err := json.Unmarshal([]byte(e.Metadata), &v); err != nil {
				t.Errorf("%s metadata is not valid JSON: %v", e.Action, err)
			}
		}
	}
}

func TestPlatformServer_PlatformScopeReadsAndCatalogRPCs_RecordNothing(t *testing.T) {
	// Arrange: reads and catalog registration are not audited (audit-log-design.md
	// 1.1節).
	rec := &fakeAuditRecorder{}
	s := newPlatformScopeFixture().auditedServer(rec)
	ctx := context.Background()

	// Act
	_, errList := s.ListInternalServiceAccounts(connecttest.WithRequest(t, ctx, withOperatorCallerHeaders(&iamv1.ListInternalServiceAccountsRequest{})))
	_, errGet := s.GetTrustedSystemServiceByName(connecttest.WithRequest(t, ctx, withOperatorCallerHeaders(&iamv1.GetTrustedSystemServiceByNameRequest{ServiceName: "audit"})))
	_, errPerm := s.RegisterPermission(connecttest.WithRequest(t, ctx, withOperatorCallerHeaders(&iamv1.RegisterPermissionRequest{Service: "iam", PermissionKey: "iam.x.read"})))

	// Assert
	for name, err := range map[string]error{"ListInternalServiceAccounts": errList, "GetTrustedSystemServiceByName": errGet, "RegisterPermission": errPerm} {
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v, want nothing", rec.Events)
	}
}

func TestPlatformServer_PlatformScopeRPCs_WithoutARecorder_StillServe(t *testing.T) {
	// Arrange: no option, and a nil recorder, both mean "audit is off".
	for name, opts := range map[string][]admin.PlatformServerOption{
		"no option":    nil,
		"nil recorder": {admin.WithPlatformAuditRecorder(nil)},
	} {
		t.Run(name, func(t *testing.T) {
			s := newPlatformScopeFixture().server(opts...)

			// Act
			_, err := s.GrantOperator(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.GrantOperatorRequest{UserId: "user-2"})))

			// Assert
			if err != nil {
				t.Fatalf("GrantOperator: %v", err)
			}
		})
	}
}
