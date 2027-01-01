package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/connecttest"
	"github.com/lon9/minerva/pkg/etag"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

const idpSecret = "super-secret-client-value"

// fakeIdentityProviders records what the handlers pass down and returns a
// scripted row or error.
type fakeIdentityProviders struct {
	row  repo.IdentityProvider
	rows []repo.IdentityProvider
	err  error

	calls     []string
	gotInput  admin.IdentityProviderInput
	gotID     string
	gotEnable bool
}

func (f *fakeIdentityProviders) Create(_ context.Context, in admin.IdentityProviderInput) (repo.IdentityProvider, error) {
	f.calls, f.gotInput = append(f.calls, "create"), in
	return f.row, f.err
}

func (f *fakeIdentityProviders) Get(_ context.Context, id string) (repo.IdentityProvider, error) {
	f.calls, f.gotID = append(f.calls, "get"), id
	return f.row, f.err
}

func (f *fakeIdentityProviders) Update(_ context.Context, in admin.IdentityProviderInput) (repo.IdentityProvider, error) {
	f.calls, f.gotInput = append(f.calls, "update"), in
	return f.row, f.err
}

func (f *fakeIdentityProviders) SetEnabled(_ context.Context, id string, enabled bool) (repo.IdentityProvider, error) {
	f.calls, f.gotID, f.gotEnable = append(f.calls, "set_enabled"), id, enabled
	return f.row, f.err
}

func (f *fakeIdentityProviders) Delete(_ context.Context, id string) error {
	f.calls, f.gotID = append(f.calls, "delete"), id
	return f.err
}

func (f *fakeIdentityProviders) List(context.Context) ([]repo.IdentityProvider, error) {
	f.calls = append(f.calls, "list")
	return f.rows, f.err
}

func sampleIdentityProviderRow() repo.IdentityProvider {
	return repo.IdentityProvider{
		ID: "github", Type: repo.IdentityProviderTypeGitHub, DisplayName: "GitHub", ClientID: "gh", Enabled: true,
		Source: repo.IdentityProviderSourceAPI, Scopes: []string{"read:user"},
		SecretCiphertext: []byte("ciphertext"), SecretNonce: []byte("nonce"), SecretKeyID: "k1",
		CreatedAt: time.Unix(100, 0), UpdatedAt: time.Unix(200, 0),
	}
}

func sampleEtag() string { return etag.FromTime(sampleIdentityProviderRow().UpdatedAt) }

func idpServer(f *fakeIdentityProviders, rec auditlog.Recorder) *admin.PlatformServer {
	fx := newPlatformScopeFixture()
	return fx.server(admin.WithPlatformIdentityProviders(f), admin.WithPlatformAuditRecorder(rec))
}

func TestPlatformServer_CreateIdentityProviderReturnsRowWithoutSecretAndAuditsIt(t *testing.T) {
	f := &fakeIdentityProviders{row: sampleIdentityProviderRow()}
	rec := &fakeAuditRecorder{}
	s := idpServer(f, rec)

	resp, err := s.CreateIdentityProvider(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.CreateIdentityProviderRequest{
		IdentityProviderId: "github", Type: "github", DisplayName: "GitHub", ClientId: "gh", ClientSecret: idpSecret, Enabled: true,
	})))

	if err != nil {
		t.Fatalf("CreateIdentityProvider: %v", err)
	}
	if f.gotInput.ClientSecret != idpSecret || f.gotInput.ID != "github" {
		t.Fatalf("service input = %+v", f.gotInput)
	}
	got := resp
	if got.GetIdentityProviderId() != "github" || got.GetSource() != "api" || !got.GetEnabled() || got.GetCreateTime() == nil {
		t.Fatalf("response = %+v", got)
	}
	ev := requireOneAdminAuditEvent(t, rec)
	if ev.Action != "iam.identityproviders.create" || ev.ResourceType != "identity_provider" || ev.ResourceID != "github" ||
		ev.Outcome != auditlog.OutcomeSuccess || ev.ActorType != auditlog.ActorOperator {
		t.Fatalf("event = %+v", ev)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(ev.Metadata), &meta); err != nil || meta["type"] != "github" {
		t.Fatalf("metadata = %q (%v)", ev.Metadata, err)
	}
	if strings.Contains(ev.Metadata, idpSecret) {
		t.Fatalf("audit metadata leaks the secret: %q", ev.Metadata)
	}
}

func TestPlatformServer_IdentityProviderRPCsRequireOperatorAndNeverReachTheService(t *testing.T) {
	ctx := context.Background()
	calls := map[string]func(s *admin.PlatformServer) error{
		"create": func(s *admin.PlatformServer) error {
			_, err := s.CreateIdentityProvider(connecttest.WithRequest(t, ctx, withNonOperatorCallerHeaders(&iamv1.CreateIdentityProviderRequest{IdentityProviderId: "x", ClientSecret: idpSecret})))
			return err
		},
		"update": func(s *admin.PlatformServer) error {
			_, err := s.UpdateIdentityProvider(connecttest.WithRequest(t, ctx, withNonOperatorCallerHeaders(&iamv1.UpdateIdentityProviderRequest{IdentityProviderId: "x"})))
			return err
		},
		"set_enabled": func(s *admin.PlatformServer) error {
			_, err := s.SetIdentityProviderEnabled(connecttest.WithRequest(t, ctx, withNonOperatorCallerHeaders(&iamv1.SetIdentityProviderEnabledRequest{IdentityProviderId: "x"})))
			return err
		},
		"delete": func(s *admin.PlatformServer) error {
			_, err := s.DeleteIdentityProvider(connecttest.WithRequest(t, ctx, withNonOperatorCallerHeaders(&iamv1.DeleteIdentityProviderRequest{IdentityProviderId: "x"})))
			return err
		},
		"list": func(s *admin.PlatformServer) error {
			_, err := s.ListIdentityProviders(connecttest.WithRequest(t, ctx, withNonOperatorCallerHeaders(&iamv1.ListIdentityProvidersRequest{})))
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			f := &fakeIdentityProviders{}
			s := idpServer(f, &fakeAuditRecorder{})

			err := call(s)

			if connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("got %v, want PermissionDenied", err)
			}
			if len(f.calls) != 0 {
				t.Fatalf("service was reached: %v", f.calls)
			}
		})
	}
}

func TestPlatformServer_SetIdentityProviderEnabledAuditsEnableAndDisableSeparately(t *testing.T) {
	for _, tc := range []struct {
		enabled bool
		action  string
	}{{true, "iam.identityproviders.enable"}, {false, "iam.identityproviders.disable"}} {
		t.Run(tc.action, func(t *testing.T) {
			f := &fakeIdentityProviders{row: sampleIdentityProviderRow()}
			rec := &fakeAuditRecorder{}
			s := idpServer(f, rec)

			_, err := s.SetIdentityProviderEnabled(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.SetIdentityProviderEnabledRequest{IdentityProviderId: "github", Enabled: tc.enabled})))

			if err != nil {
				t.Fatal(err)
			}
			if ev := requireOneAdminAuditEvent(t, rec); ev.Action != tc.action || ev.ResourceID != "github" {
				t.Fatalf("event = %+v", ev)
			}
			if f.gotID != "github" || f.gotEnable != tc.enabled {
				t.Fatalf("service got id=%q enabled=%v", f.gotID, f.gotEnable)
			}
		})
	}
}

func TestPlatformServer_UpdateAndDeleteIdentityProviderAreAudited(t *testing.T) {
	f := &fakeIdentityProviders{row: sampleIdentityProviderRow()}
	rec := &fakeAuditRecorder{}
	s := idpServer(f, rec)

	_, updErr := s.UpdateIdentityProvider(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.UpdateIdentityProviderRequest{IdentityProviderId: "github", Resource: &iamv1.IdentityProvider{DisplayName: "GH", ClientId: "gh", ClientSecret: idpSecret, Etag: sampleEtag()}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"display_name", "client_id", "client_secret"}}})))
	_, delErr := s.DeleteIdentityProvider(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.DeleteIdentityProviderRequest{IdentityProviderId: "github"})))

	if updErr != nil || delErr != nil {
		t.Fatalf("update=%v delete=%v", updErr, delErr)
	}
	if len(rec.Events) != 2 || rec.Events[0].Action != "iam.identityproviders.update" || rec.Events[1].Action != "iam.identityproviders.delete" {
		t.Fatalf("events = %+v", rec.Events)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(rec.Events[0].Metadata), &meta); err != nil || meta["secret_changed"] != true {
		t.Fatalf("update metadata = %q (%v)", rec.Events[0].Metadata, err)
	}
	for _, ev := range rec.Events {
		if strings.Contains(ev.Metadata, idpSecret) {
			t.Fatalf("audit metadata leaks the secret: %q", ev.Metadata)
		}
	}
}

func TestPlatformServer_ListIdentityProvidersReturnsRowsWithoutSecretsOrAudit(t *testing.T) {
	f := &fakeIdentityProviders{rows: []repo.IdentityProvider{sampleIdentityProviderRow()}}
	rec := &fakeAuditRecorder{}
	s := idpServer(f, rec)

	resp, err := s.ListIdentityProviders(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.ListIdentityProvidersRequest{})))

	if err != nil {
		t.Fatal(err)
	}
	if len(resp.GetProviders()) != 1 || resp.GetProviders()[0].GetIdentityProviderId() != "github" {
		t.Fatalf("providers = %+v", resp.GetProviders())
	}
	if len(rec.Events) != 0 {
		t.Fatalf("a read must not be audited: %+v", rec.Events)
	}
}

func TestPlatformServer_IdentityProviderErrorsMapToConnectCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"invalid", admin.ErrInvalidIdentityProvider, connect.CodeInvalidArgument},
		{"last", admin.ErrLastIdentityProvider, connect.CodeFailedPrecondition},
		{"config row", repo.ErrIdentityProviderFromConfig, connect.CodeFailedPrecondition},
		{"duplicate id", repo.ErrIdentityProviderIDConflict, connect.CodeAlreadyExists},
		{"missing", repo.ErrNotFound, connect.CodeNotFound},
		{"unexpected", errors.New("database is down"), connect.CodeInternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeIdentityProviders{err: tc.err}
			rec := &fakeAuditRecorder{}
			s := idpServer(f, rec)

			_, err := s.DeleteIdentityProvider(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.DeleteIdentityProviderRequest{IdentityProviderId: "github"})))

			if connect.CodeOf(err) != tc.want {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if ev := requireOneAdminAuditEvent(t, rec); ev.Outcome == auditlog.OutcomeSuccess {
				t.Fatalf("a failed delete was audited as a success: %+v", ev)
			}
		})
	}
}

func TestPlatformServer_IdentityProviderRPCsAreUnimplementedWithoutAService(t *testing.T) {
	s := newPlatformScopeFixture().server()

	_, err := s.ListIdentityProviders(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.ListIdentityProvidersRequest{})))

	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("got %v, want Unimplemented", err)
	}
}

func TestPlatformServer_UpdateIdentityProviderKeepsTheFieldsTheMaskDoesNotName(t *testing.T) {
	f := &fakeIdentityProviders{row: sampleIdentityProviderRow()}
	s := idpServer(f, &fakeAuditRecorder{})

	_, err := s.UpdateIdentityProvider(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.UpdateIdentityProviderRequest{
		IdentityProviderId: "github",
		Resource:           &iamv1.IdentityProvider{DisplayName: "Renamed", ClientId: "ignored", Etag: sampleEtag()},
		UpdateMask:         &fieldmaskpb.FieldMask{Paths: []string{"display_name"}},
	})))

	if err != nil {
		t.Fatal(err)
	}
	got := f.gotInput
	if got.DisplayName != "Renamed" || got.ClientID != "gh" || got.ClientSecret != "" || len(got.Scopes) != 1 {
		t.Errorf("input = %+v, want only display_name changed and no secret", got)
	}
}

func TestPlatformServer_UpdateIdentityProviderRefusesAnUnchangeableField(t *testing.T) {
	for _, path := range []string{"type", "enabled", "source", "nope"} {
		t.Run(path, func(t *testing.T) {
			f := &fakeIdentityProviders{row: sampleIdentityProviderRow()}
			s := idpServer(f, &fakeAuditRecorder{})

			_, err := s.UpdateIdentityProvider(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.UpdateIdentityProviderRequest{
				IdentityProviderId: "github", Resource: &iamv1.IdentityProvider{},
				UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{path}},
			})))

			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("code = %v, want InvalidArgument (err=%v)", connect.CodeOf(err), err)
			}
			if slices.Contains(f.calls, "update") {
				t.Error("the service was updated for a refused mask")
			}
		})
	}
}

func TestPlatformServer_UpdateIdentityProviderRequiresTheCurrentEtag(t *testing.T) {
	tests := []struct {
		name string
		etag string
		want connect.Code
	}{
		{name: "omitted", want: connect.CodeInvalidArgument},
		{name: "stale", etag: "1", want: connect.CodeAborted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeIdentityProviders{row: sampleIdentityProviderRow()}
			s := idpServer(f, &fakeAuditRecorder{})

			_, err := s.UpdateIdentityProvider(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.UpdateIdentityProviderRequest{
				IdentityProviderId: "github",
				Resource:           &iamv1.IdentityProvider{DisplayName: "Renamed", Etag: tt.etag},
				UpdateMask:         &fieldmaskpb.FieldMask{Paths: []string{"display_name"}},
			})))

			if connect.CodeOf(err) != tt.want {
				t.Fatalf("code = %v (%v), want %v", connect.CodeOf(err), err, tt.want)
			}
			if slices.Contains(f.calls, "update") {
				t.Fatal("a refused update reached the store")
			}
		})
	}
}
