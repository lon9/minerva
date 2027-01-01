package manifest_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/guardcheck"
	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
	"github.com/lon9/minerva/proto/paas/manifest/v1/manifestv1connect"
	"github.com/lon9/minerva/services/manifest"
)

// Every ManifestPlatformAdminService RPC must reach an Operator guard (INV-07).
func TestEveryPlatformRPCReachesTheOperatorGuard(t *testing.T) {
	handler := reflect.TypeOf((*manifestv1connect.ManifestPlatformAdminServiceHandler)(nil)).Elem()

	unguarded, err := guardcheck.Unguarded(".", "PlatformAdminServer", handler, []string{"RequireOperatorFromContext"}, nil)

	if err != nil {
		t.Fatal(err)
	}
	if len(unguarded) > 0 {
		t.Fatalf("platform RPCs without an Operator guard: %v", unguarded)
	}
}

func TestPlatformBindingPolicyCoversEveryRPC(t *testing.T) {
	service := manifestv1.File_paas_manifest_v1_manifest_platform_proto.Services().ByName("ManifestPlatformAdminService")

	assert.NoError(t, manifest.PlatformBindingPolicy().Validate(caller.Procedures(service)))
}

type countingOrgs struct {
	lookups, roles int
	id             string
}

func (c *countingOrgs) OrganizationOf(context.Context, string) (string, error) {
	c.lookups++
	return c.id, nil
}

func (c *countingOrgs) Role(context.Context, string, string) (string, error) {
	c.roles++
	return "owner", nil
}

func (c *countingOrgs) Closing(context.Context, string) (bool, error) {
	return false, nil
}

func TestCacheOrganizations(t *testing.T) {
	now := time.Unix(0, 0)
	inner := &countingOrgs{id: orgA}
	cached := manifest.CacheOrganizations(inner, time.Minute, func() time.Time { return now })
	ask := func() {
		got, err := cached.OrganizationOf(context.Background(), testProject)
		assert.NoError(t, err)
		assert.Equal(t, inner.id, got)
	}

	ask()
	ask()
	assert.Equal(t, 1, inner.lookups)

	now = now.Add(2 * time.Minute)
	ask()
	assert.Equal(t, 2, inner.lookups, "an entry expires")

	t.Run("a role is always asked", func(t *testing.T) {
		for range 2 {
			_, err := cached.Role(context.Background(), orgA, "user-1")
			assert.NoError(t, err)
		}
		assert.Equal(t, 2, inner.roles)
	})

	t.Run("an answer of none is not kept", func(t *testing.T) {
		inner.id = ""
		now = now.Add(2 * time.Minute)
		ask()
		ask()
		assert.Equal(t, 4, inner.lookups)
	})
}
