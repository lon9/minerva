package secret_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/secretrepo"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/secret"
)

func systemRequest[T any](msg *T) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "sa-project")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return req
}

func TestOperatorRPCsAreRefusedToTenants(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	s := secret.NewServiceOperatorServer(newService(t, store))

	_, err := s.OnProjectDeleted(connecttest.WithRequest(t, ctx, request(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: testProject})))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	_, err = s.OnProjectServiceEnabled(connecttest.WithRequest(t, ctx, request(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject})))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	_, err = s.DescribeCatalog(connecttest.WithRequest(t, ctx, request(&serviceoperatorv1.DescribeCatalogRequest{})))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, store.calls)
}

func TestOnProjectDeletedRemovesEverySecretAtOnceAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	for i := range 250 { // more than one batch
		id := "sec-" + string(rune('a'+i/26)) + string(rune('a'+i%26))
		store.secrets[id] = secretrepo.Secret{ID: id, ProjectID: testProject, Name: id}
	}
	store.secrets["keep"] = secretrepo.Secret{ID: "keep", ProjectID: otherProject, Name: "keep"}
	s := secret.NewServiceOperatorServer(newService(t, store))

	for range 2 {
		res, err := s.OnProjectDeleted(connecttest.WithRequest(t, ctx, systemRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: testProject})))
		require.NoError(t, err)
		require.Equal(t, serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE, res.GetStatus())
	}
	require.Len(t, store.secrets, 1)
}

func TestOnProjectDeletedReportsFailureWithoutAnRPCError(t *testing.T) {
	store := newMemStore()
	store.err = errors.New("db down")
	s := secret.NewServiceOperatorServer(newService(t, store))

	res, err := s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), systemRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: testProject})))

	require.NoError(t, err)
	require.Equal(t, serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED, res.GetStatus())
}

func TestDescribeCatalogDeclaresTheRoleAndLifecycle(t *testing.T) {
	s := secret.NewServiceOperatorServer(newService(t, newMemStore()))

	res, err := s.DescribeCatalog(connecttest.WithRequest(t, context.Background(), systemRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	require.NoError(t, err)
	require.Len(t, res.GetPermissions(), len(secret.AllPermissionKeys))
	require.Equal(t, "secret.accessor", res.GetPredefinedRoles()[0].GetName())
	require.Equal(t, serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN, res.GetLifecycle().GetEnablement())
	require.True(t, res.GetLifecycle().GetHandlesProjectDeletion())
}
