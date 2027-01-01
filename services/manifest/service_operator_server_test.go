package manifest_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/connecttest"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/manifest"
)

func trusted() http.Header {
	h := http.Header{}
	h.Set(forwardauth.HeaderPrincipalID, "iam")
	h.Set(forwardauth.HeaderPrincipalType, "service_account")
	h.Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return h
}

func TestDescribeCatalog(t *testing.T) {
	srv := manifest.NewServiceOperatorServer(newStore())

	resp, err := srv.DescribeCatalog(connecttest.Context(t, trusted()), &serviceoperatorv1.DescribeCatalogRequest{})

	require.NoError(t, err)
	assert.Equal(t, serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON, resp.GetLifecycle().GetEnablement())
	assert.True(t, resp.GetLifecycle().GetHandlesProjectDeletion())
	tiers := map[string]serviceoperatorv1.PermissionTier{}
	for _, p := range resp.GetPermissions() {
		tiers[p.GetKey()] = p.GetTier()
	}
	assert.Equal(t, map[string]serviceoperatorv1.PermissionTier{
		"manifest.manifests.apply":  serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		"manifest.templates.read":   serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER,
		"manifest.templates.create": serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		"manifest.templates.delete": serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
	}, tiers)
}

func TestOnProjectServiceEnabledRefusesTenants(t *testing.T) {
	srv := manifest.NewServiceOperatorServer(newStore())
	h := trusted()
	h.Del(forwardauth.HeaderPrincipalTrustedSystemService)

	_, err := srv.OnProjectServiceEnabled(connecttest.Context(t, h), &serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject})
	_, noCaller := srv.OnProjectServiceEnabled(context.Background(), &serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject})

	assert.Error(t, err)
	assert.Error(t, noCaller)
}
