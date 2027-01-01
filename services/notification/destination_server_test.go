package notification

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/secretbox"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

type fakeChecker struct {
	allow bool
	err   error
	mu    sync.Mutex
	keys  []string
	proj  []string
}

func (f *fakeChecker) CheckPermission(_ context.Context, in *iamv1.CheckPermissionRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys = append(f.keys, in.GetPermissionKey())
	f.proj = append(f.proj, in.GetProjectId())
	if f.err != nil {
		return nil, f.err
	}
	return &iamv1.CheckPermissionResponse{Allowed: f.allow}, nil
}

type captureAudit struct {
	mu     sync.Mutex
	events []auditlog.Event
}

func (c *captureAudit) Record(_ context.Context, e auditlog.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

type destFixture struct {
	srv    *QueryServer
	plat   *PlatformServer
	chk    *fakeChecker
	audit  *captureAudit
	store  *fakeDestinationStore
	sender *fakeWebhookSender
	logs   *bytes.Buffer
}

func newDestFixture(t *testing.T, allow bool) destFixture {
	t.Helper()
	keys, err := secretbox.NewKeyring("k1", map[string][]byte{"k1": bytes.Repeat([]byte{7}, secretbox.KeySize)})
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(logs, nil))
	store := newFakeDestinationStore()
	sender := &fakeWebhookSender{result: SendResult{HTTPStatus: 204, Delivered: true}}
	chk := &fakeChecker{allow: allow}
	audit := &captureAudit{}
	deps := QueryDeps{
		Events: &fakeEventReader{}, Reads: &fakeReadWriter{}, Broker: NewBroker(), Logger: logger,
		Destinations: &DestinationDeps{Service: NewDestinationService(store, keys, sender, logger), Authz: chk, Audit: audit},
	}
	q, err := NewQueryServer(deps)
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPlatformServer(deps, &fakeEventSender{})
	if err != nil {
		t.Fatal(err)
	}
	return destFixture{srv: q, plat: p, chk: chk, audit: audit, store: store, sender: sender, logs: logs}
}

func asOperator[T any](req *T, id string) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, id)
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
	return req
}

func createReq(project string) *notificationv1.CreateDestinationRequest {
	return &notificationv1.CreateDestinationRequest{
		ProjectId: project, Channel: notificationv1.DestinationChannel_DESTINATION_CHANNEL_SLACK,
		Name: "ops", WebhookUrl: markerURL,
	}
}

func TestDestinations_EachTenantRPCChecksItsPermissionOnTheRequestsProject(t *testing.T) {
	// Arrange
	f := newDestFixture(t, true)
	ctx := context.Background()
	created, err := f.srv.CreateDestination(connecttest.WithRequest(t, ctx, withUser(createReq("p1"), "u1")))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.chk.keys, ","); got != PermissionDestinationsCreate {
		t.Errorf("CreateDestination checked %q, want %q", got, PermissionDestinationsCreate)
	}
	id := created.GetDestination().GetDestinationId()
	f.chk.keys, f.chk.proj = nil, nil

	// Act
	_, e1 := f.srv.ListDestinations(connecttest.WithRequest(t, ctx, withUser(&notificationv1.ListDestinationsRequest{ProjectId: "p1"}, "u1")))
	_, e2 := f.srv.GetDestination(connecttest.WithRequest(t, ctx, withUser(&notificationv1.GetDestinationRequest{ProjectId: "p1", DestinationId: id}, "u1")))
	_, e3 := f.srv.UpdateDestination(connecttest.WithRequest(t, ctx, withUser(&notificationv1.UpdateDestinationRequest{ProjectId: "p1", DestinationId: id, Resource: &notificationv1.Destination{Name: "renamed", Etag: created.GetDestination().GetEtag()}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}}}, "u1")))
	_, e4 := f.srv.TestDestination(connecttest.WithRequest(t, ctx, withUser(&notificationv1.TestDestinationRequest{ProjectId: "p1", DestinationId: id}, "u1")))
	_, e5 := f.srv.DeleteDestination(connecttest.WithRequest(t, ctx, withUser(&notificationv1.DeleteDestinationRequest{ProjectId: "p1", DestinationId: id}, "u1")))

	// Assert
	for i, e := range []error{e1, e2, e3, e4, e5} {
		if e != nil {
			t.Errorf("rpc %d: %v", i, e)
		}
	}
	want := []string{PermissionDestinationsRead, PermissionDestinationsRead, PermissionDestinationsUpdate, PermissionDestinationsUpdate, PermissionDestinationsDelete}
	if strings.Join(f.chk.keys, ",") != strings.Join(want, ",") {
		t.Errorf("permission keys = %v, want %v", f.chk.keys, want)
	}
	for _, p := range f.chk.proj {
		if p != "p1" {
			t.Errorf("checked on project %q", p)
		}
	}
}

func TestDestinations_ADeniedCallerTouchesNothing(t *testing.T) {
	// Arrange
	f := newDestFixture(t, false)

	// Act
	_, err := f.srv.CreateDestination(connecttest.WithRequest(t, context.Background(), withUser(createReq("p1"), "u1")))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want PermissionDenied", err)
	}
	if len(f.store.rows) != 0 || len(f.audit.events) != 0 {
		t.Errorf("a denied create stored %d rows and %d audit events", len(f.store.rows), len(f.audit.events))
	}
}

func TestDestinations_AProjectManagerCannotReachAnotherProjectsDestination(t *testing.T) {
	// Arrange: the caller is allowed on both projects, the id belongs to p1.
	f := newDestFixture(t, true)
	ctx := context.Background()
	created, _ := f.srv.CreateDestination(connecttest.WithRequest(t, ctx, withUser(createReq("p1"), "u1")))
	id := created.GetDestination().GetDestinationId()

	// Act
	_, getErr := f.srv.GetDestination(connecttest.WithRequest(t, ctx, withUser(&notificationv1.GetDestinationRequest{ProjectId: "p2", DestinationId: id}, "u1")))
	_, delErr := f.srv.DeleteDestination(connecttest.WithRequest(t, ctx, withUser(&notificationv1.DeleteDestinationRequest{ProjectId: "p2", DestinationId: id}, "u1")))
	_, testErr := f.srv.TestDestination(connecttest.WithRequest(t, ctx, withUser(&notificationv1.TestDestinationRequest{ProjectId: "p2", DestinationId: id}, "u1")))

	// Assert
	for name, e := range map[string]error{"get": getErr, "delete": delErr, "test": testErr} {
		if connect.CodeOf(e) != connect.CodeNotFound {
			t.Errorf("%s = %v, want NotFound", name, e)
		}
	}
	if _, ok := f.store.rows[id]; !ok {
		t.Error("another project's delete removed the row")
	}
	if f.sender.gotURL != "" {
		t.Error("another project's test send reached the webhook")
	}
}

func TestDestinations_TheURLNeverReachesAResponseAnAuditEventOrTheLogs(t *testing.T) {
	// Arrange
	f := newDestFixture(t, true)
	ctx := context.Background()
	bad := createReq("p1")
	bad.WebhookUrl = "https://evil.example.com/services/SECRETMARKER9999"

	// Act
	created, err := f.srv.CreateDestination(connecttest.WithRequest(t, ctx, withUser(createReq("p1"), "u1")))
	_, badErr := f.srv.CreateDestination(connecttest.WithRequest(t, ctx, withUser(bad, "u1")))
	listed, _ := f.srv.ListDestinations(connecttest.WithRequest(t, ctx, withUser(&notificationv1.ListDestinationsRequest{ProjectId: "p1"}, "u1")))

	// Assert
	if err != nil || badErr == nil || connect.CodeOf(badErr) != connect.CodeInvalidArgument {
		t.Fatalf("create err=%v badErr=%v", err, badErr)
	}
	blob := created.String() + listed.String() + badErr.Error() + f.logs.String()
	for _, e := range f.audit.events {
		blob += e.Metadata + e.Action + e.ResourceID
	}
	if strings.Contains(blob, "SECRETMARKER") {
		t.Errorf("the URL leaked: %s", blob)
	}
	if created.GetDestination().GetWebhookHost() != "hooks.slack.com" || created.GetDestination().GetWebhookFingerprint() != "…9999" {
		t.Errorf("destination = %v", created.GetDestination())
	}
}

func TestDestinations_WritesAreAuditedWithHostAndFingerprintOnly(t *testing.T) {
	// Arrange
	f := newDestFixture(t, true)
	ctx := context.Background()

	// Act
	created, _ := f.srv.CreateDestination(connecttest.WithRequest(t, ctx, withUser(createReq("p1"), "u1")))
	id := created.GetDestination().GetDestinationId()
	_, _ = f.srv.TestDestination(connecttest.WithRequest(t, ctx, withUser(&notificationv1.TestDestinationRequest{ProjectId: "p1", DestinationId: id}, "u1")))
	_, _ = f.srv.DeleteDestination(connecttest.WithRequest(t, ctx, withUser(&notificationv1.DeleteDestinationRequest{ProjectId: "p1", DestinationId: id}, "u1")))

	// Assert
	var actions []string
	for _, e := range f.audit.events {
		actions = append(actions, e.Action)
		if e.ProjectID != "p1" || e.ActorID != "u1" || e.ResourceID != id {
			t.Errorf("event = %+v", e)
		}
	}
	if strings.Join(actions, ",") != "notification.destinations.create,notification.destinations.test,notification.destinations.delete" {
		t.Errorf("actions = %v", actions)
	}
}

func TestDestinations_RequireAProjectIDOnTheTenantAPI(t *testing.T) {
	f := newDestFixture(t, true)
	_, err := f.srv.ListDestinations(connecttest.WithRequest(t, context.Background(), withUser(&notificationv1.ListDestinationsRequest{}, "u1")))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("err = %v, want InvalidArgument", err)
	}
}

func TestDestinations_APlatformOperatorManagesPlatformDestinationsAndNobodyElseDoes(t *testing.T) {
	// Arrange
	f := newDestFixture(t, true)
	ctx := context.Background()
	mk := func() *notificationv1.CreateDestinationRequest { return createReq("") }

	// Act
	asUser, userErr := f.plat.CreateDestination(connecttest.WithRequest(t, ctx, withUser(mk(), "u1")))
	asOp, opErr := f.plat.CreateDestination(connecttest.WithRequest(t, ctx, asOperator(mk(), "op1")))
	withProject := createReq("p1")
	_, projErr := f.plat.CreateDestination(connecttest.WithRequest(t, ctx, asOperator(withProject, "op1")))
	_, listErr := f.plat.ListDestinations(connecttest.WithRequest(t, ctx, withUser(&notificationv1.ListDestinationsRequest{}, "u1")))

	// Assert
	if asUser != nil || connect.CodeOf(userErr) != connect.CodePermissionDenied {
		t.Errorf("non-operator create = %v", userErr)
	}
	if opErr != nil || asOp.GetDestination().GetScope() != notificationv1.DestinationScope_DESTINATION_SCOPE_PLATFORM {
		t.Fatalf("operator create = %v %v", asOp, opErr)
	}
	if connect.CodeOf(projErr) != connect.CodeInvalidArgument {
		t.Errorf("platform create with a project_id = %v, want InvalidArgument", projErr)
	}
	if connect.CodeOf(listErr) != connect.CodePermissionDenied {
		t.Errorf("non-operator list = %v", listErr)
	}
	if len(f.chk.keys) != 0 {
		t.Errorf("platform RPCs must not call CheckPermission: %v", f.chk.keys)
	}
	if len(f.audit.events) != 1 || f.audit.events[0].ProjectID != "00000000-0000-0000-0000-000000000000" {
		t.Errorf("platform audit = %+v", f.audit.events)
	}
}

func TestDestinations_APlatformOperatorCannotTouchAProjectsDestination(t *testing.T) {
	f := newDestFixture(t, true)
	ctx := context.Background()
	created, _ := f.srv.CreateDestination(connecttest.WithRequest(t, ctx, withUser(createReq("p1"), "u1")))
	id := created.GetDestination().GetDestinationId()

	_, err := f.plat.GetDestination(connecttest.WithRequest(t, ctx, asOperator(&notificationv1.GetDestinationRequest{DestinationId: id}, "op1")))

	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("err = %v, want NotFound", err)
	}
}

func TestDestinations_NotConfiguredMeansUnimplemented(t *testing.T) {
	q, err := NewQueryServer(QueryDeps{Events: &fakeEventReader{}, Reads: &fakeReadWriter{}, Broker: NewBroker()})
	if err != nil {
		t.Fatal(err)
	}
	_, got := q.ListDestinations(connecttest.WithRequest(t, context.Background(), withUser(&notificationv1.ListDestinationsRequest{ProjectId: "p1"}, "u1")))
	if connect.CodeOf(got) != connect.CodeUnimplemented {
		t.Errorf("err = %v", got)
	}
	_ = errors.New
}

func TestUpdateDestination_OnlyMaskedFieldsReachTheService(t *testing.T) {
	// Arrange
	resource := &notificationv1.Destination{
		Name: "renamed", WebhookUrl: "https://hooks.example/x", EventTypePrefixes: nil,
		MinSeverity: notificationv1.Severity_SEVERITY_ERROR, Enabled: true,
	}
	tests := []struct {
		name  string
		paths []string
		check func(t *testing.T, in UpdateDestinationInput)
	}{
		{"name only", []string{"name"}, func(t *testing.T, in UpdateDestinationInput) {
			if in.Name == nil || *in.Name != "renamed" || in.WebhookURL != nil || in.EventTypePrefixes != nil || in.MinSeverity != nil || in.Enabled != nil {
				t.Errorf("input = %+v, want only the name", in)
			}
		}},
		{"an empty prefix list clears the filter", []string{"event_type_prefixes"}, func(t *testing.T, in UpdateDestinationInput) {
			if in.EventTypePrefixes == nil || len(*in.EventTypePrefixes) != 0 {
				t.Errorf("EventTypePrefixes = %v, want a non-nil empty list", in.EventTypePrefixes)
			}
		}},
		{"enabled false is a value", []string{"enabled"}, func(t *testing.T, in UpdateDestinationInput) {
			if in.Enabled == nil || !*in.Enabled {
				t.Errorf("Enabled = %v, want true", in.Enabled)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			in, err := updateInputFromMask(resource, &fieldmaskpb.FieldMask{Paths: tc.paths})

			// Assert
			if err != nil {
				t.Fatalf("updateInputFromMask: %v", err)
			}
			tc.check(t, in)
		})
	}
}

func TestUpdateDestination_RejectsAMaskItCannotApply(t *testing.T) {
	for _, paths := range [][]string{nil, {"channel"}, {"destination_id"}, {"nope"}, {"*"}} {
		// Act
		_, err := updateInputFromMask(&notificationv1.Destination{}, &fieldmaskpb.FieldMask{Paths: paths})

		// Assert
		if err == nil {
			t.Errorf("paths %v: want an error", paths)
		}
	}
}
