package secret_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/managedlabel"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	"github.com/lon9/minerva/services/secret"
)

type rpcCase struct {
	name string
	key  string
	call func(*secret.Server) error
}

func allRPCs(t testing.TB) []rpcCase {
	ctx := context.Background()
	id := "sec-aaaaaaaaaa"
	return []rpcCase{
		{"CreateSecret", "secret.secrets.create", func(s *secret.Server) error {
			_, err := s.CreateSecret(connecttest.WithRequest(t, ctx, request(&secretv1.CreateSecretRequest{ProjectId: testProject, Name: "s"})))
			return err
		}},
		{"GetSecret", "secret.secrets.read", func(s *secret.Server) error {
			_, err := s.GetSecret(connecttest.WithRequest(t, ctx, request(&secretv1.GetSecretRequest{ProjectId: testProject, SecretId: id})))
			return err
		}},
		{"ListSecrets", "secret.secrets.read", func(s *secret.Server) error {
			_, err := s.ListSecrets(connecttest.WithRequest(t, ctx, request(&secretv1.ListSecretsRequest{ProjectId: testProject})))
			return err
		}},
		{"UpdateSecret", "secret.secrets.update", func(s *secret.Server) error {
			_, err := s.UpdateSecret(connecttest.WithRequest(t, ctx, request(&secretv1.UpdateSecretRequest{ProjectId: testProject, SecretId: id})))
			return err
		}},
		{"DeleteSecret", "secret.secrets.delete", func(s *secret.Server) error {
			_, err := s.DeleteSecret(connecttest.WithRequest(t, ctx, request(&secretv1.DeleteSecretRequest{ProjectId: testProject, SecretId: id})))
			return err
		}},
		{"RestoreSecret", "secret.secrets.delete", func(s *secret.Server) error {
			_, err := s.RestoreSecret(connecttest.WithRequest(t, ctx, request(&secretv1.RestoreSecretRequest{ProjectId: testProject, SecretId: id})))
			return err
		}},
		{"AddSecretVersion", "secret.versions.create", func(s *secret.Server) error {
			_, err := s.AddSecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.AddSecretVersionRequest{ProjectId: testProject, SecretId: id, Data: []byte("v")})))
			return err
		}},
		{"ListSecretVersions", "secret.secrets.read", func(s *secret.Server) error {
			_, err := s.ListSecretVersions(connecttest.WithRequest(t, ctx, request(&secretv1.ListSecretVersionsRequest{ProjectId: testProject, SecretId: id})))
			return err
		}},
		{"EnableSecretVersion", "secret.versions.update", func(s *secret.Server) error {
			_, err := s.EnableSecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.EnableSecretVersionRequest{ProjectId: testProject, SecretId: id, Version: 1})))
			return err
		}},
		{"DisableSecretVersion", "secret.versions.update", func(s *secret.Server) error {
			_, err := s.DisableSecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.DisableSecretVersionRequest{ProjectId: testProject, SecretId: id, Version: 1})))
			return err
		}},
		{"DestroySecretVersion", "secret.versions.destroy", func(s *secret.Server) error {
			_, err := s.DestroySecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.DestroySecretVersionRequest{ProjectId: testProject, SecretId: id, Version: 1})))
			return err
		}},
		{"AccessSecretVersion", "secret.versions.access", func(s *secret.Server) error {
			_, err := s.AccessSecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.AccessSecretVersionRequest{ProjectId: testProject, SecretName: "s"})))
			return err
		}},
	}
}

func TestEveryRPCIsDeniedWithoutItsPermission(t *testing.T) {
	for _, tc := range allRPCs(t) {
		t.Run(tc.name, func(t *testing.T) {
			store := newMemStore()
			authz := authztest.NewDenyAllPermissionChecker()

			err := tc.call(secret.NewServer(newService(t, store), authz))

			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Zero(t, store.calls, "storage must not be touched")
			require.Equal(t, tc.key, authz.GotPermissionKey)
			require.Equal(t, testProject, authz.GotProjectID)
		})
		t.Run(tc.name+" when IAM Authz is unreachable", func(t *testing.T) {
			store := newMemStore()
			authz := &authztest.FakePermissionChecker{Err: errors.New("iam down")}

			err := tc.call(secret.NewServer(newService(t, store), authz))

			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Zero(t, store.calls)
		})
	}
}

// The management permissions of a reader or writer must not carry the right to
// read a value (ADR-0153 Decision 5).
func TestAccessIsRefusedToACallerWithEveryManagementPermission(t *testing.T) {
	authz := authztest.NewAllowOnlyPermissionChecker(append(append([]string{}, secret.ReadPermissionKeys...), secret.WritePermissionKeys...)...)
	store := newMemStore()
	server := secret.NewServer(newService(t, store), authz)

	_, err := server.AccessSecretVersion(connecttest.WithRequest(t, context.Background(), request(&secretv1.AccessSecretVersionRequest{ProjectId: testProject, SecretName: "s"})))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, store.calls)
}

func TestDeniedAccessIsAuditedWithTheRequestedSecretAndVersion(t *testing.T) {
	rec := &auditlogtest.Recorder{}
	server := secret.NewServer(newService(t, newMemStore()), authztest.NewDenyAllPermissionChecker(), secret.WithAuditRecorder(rec))

	_, err := server.AccessSecretVersion(connecttest.WithRequest(t, context.Background(), request(&secretv1.AccessSecretVersionRequest{ProjectId: testProject, SecretName: "db-password", Version: 2})))

	require.Error(t, err)
	require.Len(t, rec.Events, 1)
	require.Equal(t, auditlog.OutcomeDenied, rec.Events[0].Outcome)
	require.Equal(t, "secret.versions.access", rec.Events[0].Action)
	require.JSONEq(t, `{"name":"db-password","version":"2"}`, rec.Events[0].Metadata)
}

type fixture struct {
	t      *testing.T
	store  *memStore
	rec    *auditlogtest.Recorder
	server *secret.Server
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store, rec := newMemStore(), &auditlogtest.Recorder{}
	return &fixture{t: t, store: store, rec: rec,
		server: secret.NewServer(newService(t, store), authztest.NewAllowAllPermissionChecker(), secret.WithAuditRecorder(rec))}
}

func (f *fixture) create(t testing.TB, name string) *secretv1.Secret {
	f.t.Helper()
	res, err := f.server.CreateSecret(connecttest.WithRequest(t, context.Background(), request(&secretv1.CreateSecretRequest{ProjectId: testProject, Name: name})))
	require.NoError(f.t, err)
	return res
}

func (f *fixture) add(t testing.TB, secretID, value string) *secretv1.SecretVersion {
	f.t.Helper()
	res, err := f.server.AddSecretVersion(connecttest.WithRequest(t, context.Background(), request(&secretv1.AddSecretVersionRequest{ProjectId: testProject, SecretId: secretID, Data: []byte(value)})))
	require.NoError(f.t, err)
	return res
}

func (f *fixture) access(t testing.TB, name string, version int32) (*secretv1.AccessSecretVersionResponse, error) {
	ctx, req := connecttest.WithRequest(t, context.Background(), request(&secretv1.AccessSecretVersionRequest{ProjectId: testProject, SecretName: name, Version: version}))
	res, err := f.server.AccessSecretVersion(ctx, req)
	if err != nil {
		return nil, err
	}
	info, ok := connect.CallInfoForServerContext(ctx)
	require.True(f.t, ok)
	require.Equal(f.t, "no-store", info.ResponseHeader().Get("Cache-Control"))
	return res, nil
}

func (f *fixture) state(t testing.TB, verb, secretID string, version int32) (secretv1.SecretVersionState, error) {
	ctx := context.Background()
	switch verb {
	case "enable":
		res, err := f.server.EnableSecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.EnableSecretVersionRequest{ProjectId: testProject, SecretId: secretID, Version: version})))
		if err != nil {
			return 0, err
		}
		return res.GetState(), nil
	case "disable":
		res, err := f.server.DisableSecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.DisableSecretVersionRequest{ProjectId: testProject, SecretId: secretID, Version: version})))
		if err != nil {
			return 0, err
		}
		return res.GetState(), nil
	default:
		res, err := f.server.DestroySecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.DestroySecretVersionRequest{ProjectId: testProject, SecretId: secretID, Version: version})))
		if err != nil {
			return 0, err
		}
		return res.GetState(), nil
	}
}

func TestVersionStateTransitions(t *testing.T) {
	const (
		enabled   = secretv1.SecretVersionState_SECRET_VERSION_STATE_ENABLED
		disabled  = secretv1.SecretVersionState_SECRET_VERSION_STATE_DISABLED
		destroyed = secretv1.SecretVersionState_SECRET_VERSION_STATE_DESTROYED
	)
	cases := []struct {
		name  string
		steps []string
		want  secretv1.SecretVersionState
		code  connect.Code
	}{
		{name: "disable", steps: []string{"disable"}, want: disabled},
		{name: "disable twice", steps: []string{"disable", "disable"}, want: disabled},
		{name: "enable an enabled one", steps: []string{"enable"}, want: enabled},
		{name: "disable then enable", steps: []string{"disable", "enable"}, want: enabled},
		{name: "destroy an enabled one", steps: []string{"destroy"}, want: destroyed},
		{name: "destroy a disabled one", steps: []string{"disable", "destroy"}, want: destroyed},
		{name: "destroy twice", steps: []string{"destroy", "destroy"}, want: destroyed},
		{name: "enable a destroyed one", steps: []string{"destroy", "enable"}, code: connect.CodeFailedPrecondition},
		{name: "disable a destroyed one", steps: []string{"destroy", "disable"}, code: connect.CodeFailedPrecondition},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			s := f.create(t, "s")
			f.add(t, s.GetSecretId(), "v")

			var got secretv1.SecretVersionState
			var err error
			for _, step := range tc.steps {
				got, err = f.state(t, step, s.GetSecretId(), 1)
			}

			if tc.code != 0 {
				require.Equal(t, tc.code, connect.CodeOf(err))
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestAccessResolvesLatestAndRefusesUnreadableVersions(t *testing.T) {
	f := newFixture(t)
	s := f.create(t, "s")

	_, err := f.access(t, "s", 0)
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err), "no version yet")

	f.add(t, s.GetSecretId(), "one")
	f.add(t, s.GetSecretId(), "two")
	got, err := f.access(t, "s", 0)
	require.NoError(t, err)
	require.Equal(t, "two", string(got.GetData()))
	require.EqualValues(t, 2, got.GetVersion())
	require.Equal(t, s.GetSecretId(), got.GetSecretId())

	_, err = f.state(t, "disable", s.GetSecretId(), 2)
	require.NoError(t, err)
	got, err = f.access(t, "s", 0)
	require.NoError(t, err)
	require.Equal(t, "one", string(got.GetData()), "latest falls back to the previous version")

	_, err = f.access(t, "s", 2)
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err), "explicit disabled version")
	_, err = f.state(t, "destroy", s.GetSecretId(), 1)
	require.NoError(t, err)
	_, err = f.access(t, "s", 1)
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err), "explicit destroyed version")
	_, err = f.access(t, "s", 0)
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err), "nothing enabled")
	_, err = f.access(t, "s", 9)
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = f.access(t, "missing", 0)
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
}

func TestDeletedSecretCannotBeReadOrWrittenUntilRestored(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	s := f.create(t, "s")
	f.add(t, s.GetSecretId(), "v")

	deleted, err := f.server.DeleteSecret(connecttest.WithRequest(t, ctx, request(&secretv1.DeleteSecretRequest{ProjectId: testProject, SecretId: s.GetSecretId()})))
	require.NoError(t, err)
	require.NotNil(t, deleted.GetSecret().GetDeleteTime())
	require.Equal(t, testLimits().DeleteGrace, deleted.GetSecret().GetPurgeTime().AsTime().Sub(deleted.GetSecret().GetDeleteTime().AsTime()))

	_, err = f.access(t, "s", 0)
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = f.server.AddSecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.AddSecretVersionRequest{ProjectId: testProject, SecretId: s.GetSecretId(), Data: []byte("v")})))
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	list, err := f.server.ListSecrets(connecttest.WithRequest(t, ctx, request(&secretv1.ListSecretsRequest{ProjectId: testProject})))
	require.NoError(t, err)
	require.Empty(t, list.GetSecrets())
	list, err = f.server.ListSecrets(connecttest.WithRequest(t, ctx, request(&secretv1.ListSecretsRequest{ProjectId: testProject, ShowDeleted: true})))
	require.NoError(t, err)
	require.Len(t, list.GetSecrets(), 1)

	_, err = f.server.RestoreSecret(connecttest.WithRequest(t, ctx, request(&secretv1.RestoreSecretRequest{ProjectId: testProject, SecretId: s.GetSecretId()})))
	require.NoError(t, err)
	_, err = f.access(t, "s", 0)
	require.NoError(t, err)
	_, err = f.server.RestoreSecret(connecttest.WithRequest(t, ctx, request(&secretv1.RestoreSecretRequest{ProjectId: testProject, SecretId: s.GetSecretId()})))
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

func TestLimits(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t) // 3 secrets, 3 versions, 16 bytes
	s := f.create(t, "s0")
	f.create(t, "s1")
	f.create(t, "s2")

	_, err := f.server.CreateSecret(connecttest.WithRequest(t, ctx, request(&secretv1.CreateSecretRequest{ProjectId: testProject, Name: "s3"})))
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
	_, err = f.server.CreateSecret(connecttest.WithRequest(t, ctx, request(&secretv1.CreateSecretRequest{ProjectId: testProject, Name: "s0"})))
	require.Equal(t, connect.CodeAlreadyExists, connect.CodeOf(err))

	for range 3 {
		f.add(t, s.GetSecretId(), "0123456789abcdef") // exactly the size limit
	}
	_, err = f.server.AddSecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.AddSecretVersionRequest{ProjectId: testProject, SecretId: s.GetSecretId(), Data: []byte("v")})))
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
}

func TestInputValidation(t *testing.T) {
	ctx := context.Background()
	long := strings.Repeat("a", 1025)
	cases := map[string]func(*secret.Server) error{
		"project_id is not a UUID": func(s *secret.Server) error {
			_, err := s.CreateSecret(connecttest.WithRequest(t, ctx, request(&secretv1.CreateSecretRequest{ProjectId: "proj", Name: "s"})))
			return err
		},
		"empty name": func(s *secret.Server) error {
			_, err := s.CreateSecret(connecttest.WithRequest(t, ctx, request(&secretv1.CreateSecretRequest{ProjectId: testProject})))
			return err
		},
		"uppercase name": func(s *secret.Server) error {
			_, err := s.CreateSecret(connecttest.WithRequest(t, ctx, request(&secretv1.CreateSecretRequest{ProjectId: testProject, Name: "DB"})))
			return err
		},
		"description too long": func(s *secret.Server) error {
			_, err := s.CreateSecret(connecttest.WithRequest(t, ctx, request(&secretv1.CreateSecretRequest{ProjectId: testProject, Name: "s", Description: long})))
			return err
		},
		"description with NUL": func(s *secret.Server) error {
			_, err := s.CreateSecret(connecttest.WithRequest(t, ctx, request(&secretv1.CreateSecretRequest{ProjectId: testProject, Name: "s", Description: "a\x00"})))
			return err
		},
		"unknown label": func(s *secret.Server) error {
			_, err := s.CreateSecret(connecttest.WithRequest(t, ctx, request(&secretv1.CreateSecretRequest{ProjectId: testProject, Name: "s", Labels: map[string]string{"env": "prod"}})))
			return err
		},
		"empty value": func(s *secret.Server) error {
			_, err := s.AddSecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.AddSecretVersionRequest{ProjectId: testProject, SecretId: "sec-aaaaaaaaaa"})))
			return err
		},
		"value too large": func(s *secret.Server) error {
			_, err := s.AddSecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.AddSecretVersionRequest{ProjectId: testProject, SecretId: "sec-aaaaaaaaaa", Data: make([]byte, 17)})))
			return err
		},
		"version zero": func(s *secret.Server) error {
			_, err := s.DisableSecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.DisableSecretVersionRequest{ProjectId: testProject, SecretId: "sec-aaaaaaaaaa"})))
			return err
		},
		"negative access version": func(s *secret.Server) error {
			_, err := s.AccessSecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.AccessSecretVersionRequest{ProjectId: testProject, SecretName: "s", Version: -1})))
			return err
		},
		"bad access name": func(s *secret.Server) error {
			_, err := s.AccessSecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.AccessSecretVersionRequest{ProjectId: testProject, SecretName: "a/b"})))
			return err
		},
		"bad page token": func(s *secret.Server) error {
			_, err := s.ListSecrets(connecttest.WithRequest(t, ctx, request(&secretv1.ListSecretsRequest{ProjectId: testProject, PageToken: "!!"})))
			return err
		},
		"bad versions page token": func(s *secret.Server) error {
			_, err := s.ListSecretVersions(connecttest.WithRequest(t, ctx, request(&secretv1.ListSecretVersionsRequest{ProjectId: testProject, SecretId: "sec-aaaaaaaaaa", PageToken: "eHg"})))
			return err
		},
	}
	for name, call := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)

			err := call(f.server)

			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), "%v", err)
			require.Empty(t, f.rec.Events)
		})
	}
}

func TestSecretIsNotReachableFromAnotherProject(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	s := f.create(t, "s")
	f.add(t, s.GetSecretId(), "v")

	_, err := f.server.GetSecret(connecttest.WithRequest(t, ctx, request(&secretv1.GetSecretRequest{ProjectId: otherProject, SecretId: s.GetSecretId()})))
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = f.server.AccessSecretVersion(connecttest.WithRequest(t, ctx, request(&secretv1.AccessSecretVersionRequest{ProjectId: otherProject, SecretName: "s"})))
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
}

func TestProjectIDIsStoredInCanonicalForm(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	upper := "AAAAAAAA-1111-4111-8111-111111111111"

	res, err := f.server.CreateSecret(connecttest.WithRequest(t, ctx, request(&secretv1.CreateSecretRequest{ProjectId: upper, Name: "s"})))

	require.NoError(t, err)
	require.Equal(t, "aaaaaaaa-1111-4111-8111-111111111111", res.GetProjectId())
}

func TestUpdateSecret(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	s := f.create(t, "s")
	update := func(res *secretv1.Secret, paths ...string) (*secretv1.Secret, error) {
		return f.server.UpdateSecret(connecttest.WithRequest(t, ctx, request(&secretv1.UpdateSecretRequest{ProjectId: testProject, SecretId: s.GetSecretId(),
			Resource: res, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths}})))
	}

	got, err := update(&secretv1.Secret{Description: "new", Labels: map[string]string{managedlabel.Key: "ci"}, Etag: s.GetEtag()}, "description")
	require.NoError(t, err)
	require.Equal(t, "new", got.GetDescription())
	require.Empty(t, got.GetLabels(), "labels were not in the mask")
	require.NotEqual(t, s.GetEtag(), got.GetEtag())

	_, err = update(&secretv1.Secret{Description: "stale", Etag: s.GetEtag()}, "description")
	require.Equal(t, connect.CodeAborted, connect.CodeOf(err))
	_, err = update(&secretv1.Secret{Description: "blind"}, "description")
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), "an update without an etag is refused")
	_, err = update(&secretv1.Secret{Description: "garbled", Etag: "not-an-etag"}, "description")
	require.Equal(t, connect.CodeAborted, connect.CodeOf(err))
	_, err = update(&secretv1.Secret{Name: "other"}, "name")
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	_, err = update(&secretv1.Secret{}, "delete_time")
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	_, err = update(&secretv1.Secret{})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestListPagination(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	s := f.create(t, "s0")
	f.create(t, "s1")
	f.create(t, "s2")
	for range 3 {
		f.add(t, s.GetSecretId(), "v")
	}

	seen := map[string]bool{}
	token, pages := "", 0
	for {
		res, err := f.server.ListSecrets(connecttest.WithRequest(t, ctx, request(&secretv1.ListSecretsRequest{ProjectId: testProject, PageSize: 2, PageToken: token})))
		require.NoError(t, err)
		for _, it := range res.GetSecrets() {
			seen[it.GetName()] = true
		}
		pages++
		if token = res.GetNextPageToken(); token == "" {
			break
		}
	}
	require.Len(t, seen, 3)
	require.Equal(t, 2, pages)

	first, err := f.server.ListSecretVersions(connecttest.WithRequest(t, ctx, request(&secretv1.ListSecretVersionsRequest{ProjectId: testProject, SecretId: s.GetSecretId(), PageSize: 2})))
	require.NoError(t, err)
	require.Len(t, first.GetVersions(), 2)
	require.EqualValues(t, 3, first.GetVersions()[0].GetVersion(), "newest first")
	rest, err := f.server.ListSecretVersions(connecttest.WithRequest(t, ctx, request(&secretv1.ListSecretVersionsRequest{ProjectId: testProject, SecretId: s.GetSecretId(), PageSize: 2, PageToken: first.GetNextPageToken()})))
	require.NoError(t, err)
	require.Len(t, rest.GetVersions(), 1)
	require.Empty(t, rest.GetNextPageToken())
}

func TestEverySuccessfulWriteAndReadIsAudited(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	s := f.create(t, "s")
	id := s.GetSecretId()
	f.add(t, id, "v")
	_, err := f.server.UpdateSecret(connecttest.WithRequest(t, ctx, request(&secretv1.UpdateSecretRequest{ProjectId: testProject, SecretId: id,
		Resource: &secretv1.Secret{Description: "d", Etag: s.GetEtag()}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"description"}}})))
	require.NoError(t, err)
	_, err = f.access(t, "s", 0)
	require.NoError(t, err)
	for _, verb := range []string{"disable", "enable", "destroy"} {
		_, err = f.state(t, verb, id, 1)
		require.NoError(t, err)
	}
	_, err = f.server.DeleteSecret(connecttest.WithRequest(t, ctx, request(&secretv1.DeleteSecretRequest{ProjectId: testProject, SecretId: id})))
	require.NoError(t, err)
	_, err = f.server.RestoreSecret(connecttest.WithRequest(t, ctx, request(&secretv1.RestoreSecretRequest{ProjectId: testProject, SecretId: id})))
	require.NoError(t, err)
	_, err = f.server.GetSecret(connecttest.WithRequest(t, ctx, request(&secretv1.GetSecretRequest{ProjectId: testProject, SecretId: id})))
	require.NoError(t, err)

	actions := make([]string, len(f.rec.Events))
	for i, e := range f.rec.Events {
		actions[i] = e.Action
		require.Equal(t, auditlog.OutcomeSuccess, e.Outcome)
		require.Equal(t, testProject, e.ProjectID)
		require.Equal(t, "secret", e.ResourceType)
		require.Equal(t, id, e.ResourceID)
		require.Equal(t, "user-1", e.ActorID)
	}
	require.Equal(t, []string{
		"secret.secrets.create", "secret.versions.create", "secret.secrets.update", "secret.versions.access",
		"secret.versions.disable", "secret.versions.enable", "secret.versions.destroy",
		"secret.secrets.delete", "secret.secrets.restore",
	}, actions)
	require.JSONEq(t, `{"name":"s","version":"1"}`, f.rec.Events[3].Metadata)
	require.JSONEq(t, `{"changed_fields":"description","name":"s"}`, f.rec.Events[2].Metadata)
}

func TestRestoreIsRefusedAfterTheGracePeriodEvenBeforeThePurgeRuns(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	s := f.create(t, "s")
	_, err := f.server.DeleteSecret(connecttest.WithRequest(t, ctx, request(&secretv1.DeleteSecretRequest{ProjectId: testProject, SecretId: s.GetSecretId()})))
	require.NoError(t, err)
	f.store.advance(testLimits().DeleteGrace + time.Minute)

	_, err = f.server.RestoreSecret(connecttest.WithRequest(t, ctx, request(&secretv1.RestoreSecretRequest{ProjectId: testProject, SecretId: s.GetSecretId()})))

	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
}

// A write that lands after Project deletion's hook, while IAM has not yet removed the
// bindings, must not leave a secret behind.
func TestNothingCanBeCreatedInADeletedProject(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.create(t, "before")
	require.NoError(t, newService(t, f.store).DeleteProject(ctx, testProject))

	_, err := f.server.CreateSecret(connecttest.WithRequest(t, ctx, request(&secretv1.CreateSecretRequest{ProjectId: testProject, Name: "after"})))

	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}
