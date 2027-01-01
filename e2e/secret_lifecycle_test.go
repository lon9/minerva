package e2e

import (
	"bytes"
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	secretdbtest "github.com/lon9/minerva/db/secret/dbtest"
	"github.com/lon9/minerva/db/secretrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/secretbox"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/admin"
	iamauthz "github.com/lon9/minerva/services/iam/authz"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/secret"
)

const secretE2EProject = "5ec2e700-0000-4000-8000-000000000001"

// secretHarness is Secret Service on a real Postgres, authorised by the real IAM
// Authz service over a real IAM database holding the Secret Service catalog.
type secretHarness struct {
	t        *testing.T
	server   *secret.Server
	operator *secret.ServiceOperatorServer
	pool     *pgxpool.Pool
	iamPool  *pgxpool.Pool
	catalog  *admin.CatalogService
	bindings *repo.RoleBindingRepository
	enabled  *repo.ProjectServiceEnablementRepository
	audit    *auditlogtest.Recorder
}

func newSecretHarness(t *testing.T) *secretHarness {
	t.Helper()
	ctx := t.Context()
	iamPool := dbtest.NewPostgres(t)
	permRepo, roleRepo := repo.NewPermissionRepository(iamPool), repo.NewRoleRepository(iamPool)
	bindings := repo.NewRoleBindingRepository(iamPool)
	enabled := repo.NewProjectServiceEnablementRepository(iamPool)
	trusted := repo.NewTrustedSystemServiceRepository(iamPool)
	catalog := admin.NewCatalogService(permRepo, roleRepo)
	require.NoError(t, catalog.RegisterCatalog(ctx, "secret", secret.PermissionSpecs, secret.PredefinedRoleSpecs))

	var saID, userID string
	require.NoError(t, iamPool.QueryRow(ctx, `INSERT INTO service_accounts (project_id, name) VALUES (gen_random_uuid(), 'secret-service') RETURNING id`).Scan(&saID))
	require.NoError(t, iamPool.QueryRow(ctx, `INSERT INTO users (email) VALUES ('op@example.com') RETURNING id`).Scan(&userID))
	require.NoError(t, trusted.Register(ctx, saID, userID, "secret", "secret:8131", ""))
	require.NoError(t, trusted.SetLifecycle(ctx, "secret", repo.ServiceLifecycle{Enablement: "OPT_IN"}))

	authzSvc := iamauthz.NewService(bindings, repo.NewGroupRepository(iamPool), roleRepo, permRepo,
		iamauthz.WithServiceEnablements(enabled, trusted))

	pool := secretdbtest.NewPostgres(t)
	keys, err := secretbox.NewKeyring("k1", map[string][]byte{"k1": bytes.Repeat([]byte{9}, secretbox.KeySize)})
	require.NoError(t, err)
	service := secret.NewService(secretrepo.New(pool), keys, secret.DefaultLimits)
	rec := &auditlogtest.Recorder{}
	return &secretHarness{
		t: t, pool: pool, iamPool: iamPool, catalog: catalog, bindings: bindings, enabled: enabled, audit: rec,
		server:   secret.NewServer(service, inProcessAuthz{server: iamauthz.NewGRPCServer(authzSvc)}, secret.WithAuditRecorder(rec)),
		operator: secret.NewServiceOperatorServer(service),
	}
}

func (h *secretHarness) bind(p rbac.Principal, role string) {
	h.t.Helper()
	r, err := h.catalog.GetRoleByName(h.t.Context(), role)
	require.NoError(h.t, err)
	_, err = h.bindings.Create(h.t.Context(), rbac.RoleBinding{ProjectID: secretE2EProject, Principal: p, RoleID: r.ID})
	require.NoError(h.t, err)
}

func (h *secretHarness) enable() {
	h.t.Helper()
	require.NoError(h.t, h.enabled.Apply(h.t.Context(), secretE2EProject, []string{"secret"}, 1))
}

func as[T any](p rbac.Principal, msg *T) *T {
	req := msg
	kind := "user"
	if p.Type == rbac.PrincipalServiceAccount {
		kind = "service_account"
	}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, kind)
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, p.ID)
	return req
}

func (h *secretHarness) read(t testing.TB, p rbac.Principal, name string) (string, error) {
	res, err := h.server.AccessSecretVersion(connecttest.WithRequest(t, context.Background(), as(p, &secretv1.AccessSecretVersionRequest{ProjectId: secretE2EProject, SecretName: name})))
	if err != nil {
		return "", err
	}
	return string(res.GetData()), nil
}

func (h *secretHarness) rows() (secrets, versions int) {
	h.t.Helper()
	require.NoError(h.t, h.pool.QueryRow(h.t.Context(),
		`SELECT (SELECT count(*) FROM secrets), (SELECT count(*) FROM secret_versions)`).Scan(&secrets, &versions))
	return secrets, versions
}

var (
	secretOwner    = rbac.Principal{Type: rbac.PrincipalUser, ID: "00000000-0000-4000-8000-00000000aa01"}
	secretWriter   = rbac.Principal{Type: rbac.PrincipalUser, ID: "00000000-0000-4000-8000-00000000aa02"}
	secretReader   = rbac.Principal{Type: rbac.PrincipalUser, ID: "00000000-0000-4000-8000-00000000aa03"}
	secretWorkload = rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "00000000-0000-4000-8000-00000000aa04"}
)

func TestSecretLifecycle_enableToProjectDeletion(t *testing.T) {
	ctx := t.Context()
	h := newSecretHarness(t)
	h.bind(secretOwner, "strategos")
	create := func() (*secretv1.Secret, error) {
		return h.server.CreateSecret(connecttest.WithRequest(t, ctx, as(secretOwner, &secretv1.CreateSecretRequest{ProjectId: secretE2EProject, Name: "db-password"})))
	}

	_, err := create()
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err), "OPT_IN and not enabled yet")
	h.enable()
	created, err := create()
	require.NoError(t, err)
	id := created.GetSecretId()
	add := func(value string) {
		_, err := h.server.AddSecretVersion(connecttest.WithRequest(t, ctx, as(secretOwner, &secretv1.AddSecretVersionRequest{ProjectId: secretE2EProject, SecretId: id, Data: []byte(value)})))
		require.NoError(t, err)
	}
	add("first")
	add("second")
	got, err := h.read(t, secretOwner, "db-password")
	require.NoError(t, err)
	require.Equal(t, "second", got)

	_, err = h.server.DisableSecretVersion(connecttest.WithRequest(t, ctx, as(secretOwner, &secretv1.DisableSecretVersionRequest{ProjectId: secretE2EProject, SecretId: id, Version: 2})))
	require.NoError(t, err)
	got, err = h.read(t, secretOwner, "db-password")
	require.NoError(t, err)
	require.Equal(t, "first", got, "disabling the bad version goes back one")

	_, err = h.server.DestroySecretVersion(connecttest.WithRequest(t, ctx, as(secretOwner, &secretv1.DestroySecretVersionRequest{ProjectId: secretE2EProject, SecretId: id, Version: 2})))
	require.NoError(t, err)
	_, err = h.server.DeleteSecret(connecttest.WithRequest(t, ctx, as(secretOwner, &secretv1.DeleteSecretRequest{ProjectId: secretE2EProject, SecretId: id})))
	require.NoError(t, err)
	_, err = h.read(t, secretOwner, "db-password")
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = h.server.RestoreSecret(connecttest.WithRequest(t, ctx, as(secretOwner, &secretv1.RestoreSecretRequest{ProjectId: secretE2EProject, SecretId: id})))
	require.NoError(t, err)
	got, err = h.read(t, secretOwner, "db-password")
	require.NoError(t, err)
	require.Equal(t, "first", got)

	req := &serviceoperatorv1.OnProjectDeletedRequest{ProjectId: secretE2EProject}
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "service_account")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalID, "sa-project")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	res, err := h.operator.OnProjectDeleted(connecttest.WithRequest(t, ctx, req))
	require.NoError(t, err)
	require.Equal(t, serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE, res.GetStatus())
	secrets, versions := h.rows()
	require.Zero(t, secrets)
	require.Zero(t, versions)
}

// A workload is a ServiceAccount (what a Workload Identity binding exchanges
// into). It reads only once secret.accessor is granted, and nothing else.
func TestSecretAccess_isLimitedToOwnersAndTheAccessorRole(t *testing.T) {
	ctx := t.Context()
	h := newSecretHarness(t)
	h.enable()
	h.bind(secretOwner, "strategos")
	h.bind(secretWriter, "tactician")
	h.bind(secretReader, "scout")
	created, err := h.server.CreateSecret(connecttest.WithRequest(t, ctx, as(secretWriter, &secretv1.CreateSecretRequest{ProjectId: secretE2EProject, Name: "api-key"})))
	require.NoError(t, err)
	_, err = h.server.AddSecretVersion(connecttest.WithRequest(t, ctx, as(secretWriter, &secretv1.AddSecretVersionRequest{
		ProjectId: secretE2EProject, SecretId: created.GetSecretId(), Data: []byte("v")})))
	require.NoError(t, err)
	_, err = h.server.GetSecret(connecttest.WithRequest(t, ctx, as(secretReader, &secretv1.GetSecretRequest{ProjectId: secretE2EProject, SecretId: created.GetSecretId()})))
	require.NoError(t, err)

	for name, p := range map[string]rbac.Principal{"writer": secretWriter, "reader": secretReader, "unbound workload": secretWorkload} {
		_, err := h.read(t, p, "api-key")
		require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err), name)
	}

	h.bind(secretWorkload, "secret.accessor")
	got, err := h.read(t, secretWorkload, "api-key")
	require.NoError(t, err)
	require.Equal(t, "v", got)
	_, err = h.server.ListSecrets(connecttest.WithRequest(t, ctx, as(secretWorkload, &secretv1.ListSecretsRequest{ProjectId: secretE2EProject})))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err), "the accessor role only reads values")

	var denied, succeeded bool
	for _, e := range h.audit.Events {
		if e.Action == secret.PermissionVersionsAccess && e.ActorID == secretWorkload.ID {
			denied = denied || e.Outcome == auditlog.OutcomeDenied
			succeeded = succeeded || e.Outcome == auditlog.OutcomeSuccess
		}
	}
	require.True(t, denied && succeeded, "both the refusal and the read are audited")
}
