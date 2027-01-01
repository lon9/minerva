package secret_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/secret"
)

type oneUser struct{}

func (oneUser) VerifyIdentity(string) (tokenverify.Identity, error) {
	return tokenverify.Identity{Principal: rbac.Principal{ID: "user-9", Type: rbac.PrincipalUser}, ClientID: "minerva-mcp", MCP: true, Scopes: []string{"mcp:write"}}, nil
}

// onBehalf is a request as ForwardAuth and the calling service would send it.
func onBehalf(service, name string) *secretv1.AccessSecretVersionOnBehalfRequest {
	req := &secretv1.AccessSecretVersionOnBehalfRequest{ProjectId: testProject, SecretName: name}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "sa-1")
	if service != "" {
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalServiceName, service)
	}
	connecttest.Header(req).Set(caller.SubjectAuthorizationHeader, "Bearer subject-token")
	return req
}

func TestOnBehalfReadsTheValueAsTheSubject(t *testing.T) {
	f := newFixture(t)
	s := f.create(t, "s")
	f.add(t, s.GetSecretId(), "value-1")
	f.rec.Events = nil
	server := secret.NewPlatformServer(f.server, oneUser{})

	ctx, req := connecttest.WithRequest(t, context.Background(), onBehalf("config", "s"))
	got, err := server.AccessSecretVersionOnBehalf(ctx, req)

	require.NoError(t, err)
	require.Equal(t, "value-1", string(got.GetData()))
	info, ok := connect.CallInfoForServerContext(ctx)
	require.True(t, ok)
	require.Equal(t, "no-store", info.ResponseHeader().Get("Cache-Control"))
	require.Len(t, f.rec.Events, 1)
	require.Equal(t, "user-9", f.rec.Events[0].ActorID)
	require.Contains(t, f.rec.Events[0].Metadata, `"via":"config"`)
	require.Contains(t, f.rec.Events[0].Metadata, "minerva-mcp")
}

func TestOnBehalfChecksTheSubjectsPermission(t *testing.T) {
	rec := &auditlogtest.Recorder{}
	tenant := secret.NewServer(newService(t, newMemStore()), authztest.NewDenyAllPermissionChecker(), secret.WithAuditRecorder(rec))

	_, err := secret.NewPlatformServer(tenant, oneUser{}).AccessSecretVersionOnBehalf(connecttest.WithRequest(t, context.Background(), onBehalf("config", "s")))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Len(t, rec.Events, 1)
	require.Equal(t, "user-9", rec.Events[0].ActorID)
}

func TestOnBehalfRefusesEveryOtherCaller(t *testing.T) {
	for name, service := range map[string]string{"an untrusted account": "", "another trusted service": "application"} {
		t.Run(name, func(t *testing.T) {
			store := newMemStore()
			tenant := secret.NewServer(newService(t, store), authztest.NewAllowAllPermissionChecker())

			_, err := secret.NewPlatformServer(tenant, oneUser{}).AccessSecretVersionOnBehalf(connecttest.WithRequest(t, context.Background(), onBehalf(service, "s")))

			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Zero(t, store.calls)
		})
	}
}

func TestPlatformBindingPolicyClassifiesEveryRPC(t *testing.T) {
	require.NoError(t, secret.ValidatePlatformBindingPolicy())
}
