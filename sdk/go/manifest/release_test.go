package manifest

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

const releaseImage = "registry.example.com/shop/api@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// releasingCluster adds release support to the stateful fake.
type releasingCluster struct {
	*fakeCluster
	current  *CurrentRelease
	released []string // "<application id> <image>"
}

// CurrentRelease returns current as the Release the Application points at.
func (c *releasingCluster) CurrentRelease(_ context.Context, _ Resolved, applicationID, activeReleaseID string) (*CurrentRelease, error) {
	c.calls = append(c.calls, "current "+applicationID)
	if activeReleaseID == "" {
		return nil, nil
	}
	return c.current, nil
}

func (c *releasingCluster) Release(_ context.Context, _ Resolved, applicationID string, spec ReleaseSpec) error {
	c.released = append(c.released, applicationID+" "+spec.Image)
	c.calls = append(c.calls, "release")
	return nil
}

func appWithRelease(spec ReleaseSpec) Resolved {
	r := envScoped(resolved(KindApplication, "api", &applicationv1.CreateApplicationRequest{DisplayName: "API"}, nil))
	if spec.Container == nil {
		spec.Container = containerOn(8080)
	}
	r.Release = &spec
	return r
}

func liveApp() *applicationv1.Application {
	return &applicationv1.Application{ApplicationId: "a1", Name: "api", DisplayName: "API", ActiveReleaseRef: "r1"}
}

func TestApply_Release(t *testing.T) {
	ctx := context.Background()
	want := ReleaseSpec{Image: releaseImage}

	t.Run("releases the image of a newly created application using its new id", func(t *testing.T) {
		// Arrange
		c := &releasingCluster{fakeCluster: newCluster(nil)}

		// Act
		res, err := Apply(ctx, c, c, []Resolved{appWithRelease(want)}, fastOpts)

		// Assert
		require.NoError(t, err)
		assert.Equal(t, []Status{StatusCreated}, statuses(res))
		assert.Equal(t, []string{"a-new " + releaseImage}, c.released)
	})

	t.Run("does nothing when the current release already runs the image", func(t *testing.T) {
		c := &releasingCluster{
			fakeCluster: newCluster(map[string]proto.Message{"Application/api": liveApp()}),
			current:     &CurrentRelease{Image: releaseImage},
		}

		res, err := Apply(ctx, c, c, []Resolved{appWithRelease(want)}, fastOpts)

		require.NoError(t, err)
		assert.Equal(t, []Status{StatusUnchanged}, statuses(res))
		assert.Empty(t, c.released)
	})

	t.Run("releases a different image onto an unchanged application", func(t *testing.T) {
		c := &releasingCluster{
			fakeCluster: newCluster(map[string]proto.Message{"Application/api": liveApp()}),
			current:     &CurrentRelease{Image: "registry.example.com/shop/api@sha256:" + "f"},
		}

		res, err := Apply(ctx, c, c, []Resolved{appWithRelease(want)}, fastOpts)

		require.NoError(t, err)
		assert.Equal(t, []Status{StatusUpdated}, statuses(res))
		assert.Equal(t, []string{"a1 " + releaseImage}, c.released)
	})

	t.Run("releases when the application points at no release, whatever was created", func(t *testing.T) {
		app := liveApp()
		app.ActiveReleaseRef = ""
		c := &releasingCluster{
			fakeCluster: newCluster(map[string]proto.Message{"Application/api": app}),
			current:     &CurrentRelease{Image: releaseImage}, // left unpromoted
		}

		res, err := Apply(ctx, c, c, []Resolved{appWithRelease(want)}, fastOpts)

		require.NoError(t, err)
		assert.Equal(t, []Status{StatusUpdated}, statuses(res))
		assert.Equal(t, []string{"a1 " + releaseImage}, c.released)
	})

	t.Run("a declared config reference that differs triggers a release", func(t *testing.T) {
		c := &releasingCluster{
			fakeCluster: newCluster(map[string]proto.Message{
				"Application/api":   liveApp(),
				"Config/api-config": liveNamedConfig("api-config", 2, map[string]string{"A": "b"}),
			}),
			current: &CurrentRelease{Image: releaseImage, ConfigRef: "api-config-1"},
		}

		res, err := Apply(ctx, c, c, []Resolved{appWithRelease(ReleaseSpec{Image: releaseImage, ConfigRef: "api-config"})}, fastOpts)

		require.NoError(t, err)
		assert.Equal(t, []Status{StatusUpdated}, statuses(res))
		assert.Len(t, c.released, 1)
	})

	t.Run("refuses before changing anything when auto build is enabled", func(t *testing.T) {
		app := liveApp()
		app.AutoBuild = &applicationv1.AutoBuildSettings{Enabled: true}
		c := &releasingCluster{fakeCluster: newCluster(map[string]proto.Message{"Application/api": app})}

		_, err := Apply(ctx, c, c, []Resolved{appWithRelease(want)}, fastOpts)

		require.ErrorContains(t, err, "auto build")
		assert.Empty(t, c.released)
	})

	t.Run("refuses before changing anything when the cluster cannot release", func(t *testing.T) {
		c := newCluster(nil) // implements neither ReleaseFinder nor ReleaseExecutor

		_, err := Apply(ctx, c, c, []Resolved{appWithRelease(want)}, fastOpts)

		require.ErrorContains(t, err, "release")
		assert.Empty(t, c.calls)
	})
}

func TestBuildPlan_Release(t *testing.T) {
	ctx := context.Background()
	want := ReleaseSpec{Image: releaseImage}

	t.Run("shows the image change of an existing application", func(t *testing.T) {
		c := &releasingCluster{
			fakeCluster: newCluster(map[string]proto.Message{"Application/api": liveApp()}),
			current:     &CurrentRelease{Image: "old@sha256:1"},
		}

		plan, err := BuildPlan(ctx, c, []Resolved{appWithRelease(want)}, Marking{})

		require.NoError(t, err)
		require.NotNil(t, plan.Entries[0].Release)
		assert.Equal(t, ReleaseChange{From: "old@sha256:1", To: releaseImage}, *plan.Entries[0].Release)
		assert.True(t, plan.HasChanges(), "a release alone is a change")
		var out bytes.Buffer
		require.NoError(t, plan.WriteTable(&out))
		assert.Contains(t, out.String(), releaseImage)
	})

	t.Run("a missing application is planned as a release from nothing", func(t *testing.T) {
		c := &releasingCluster{fakeCluster: newCluster(nil)}

		plan, err := BuildPlan(ctx, c, []Resolved{appWithRelease(want)}, Marking{})

		require.NoError(t, err)
		assert.Equal(t, ReleaseChange{To: releaseImage}, *plan.Entries[0].Release)
	})

	t.Run("no release change when the image is already live", func(t *testing.T) {
		c := &releasingCluster{
			fakeCluster: newCluster(map[string]proto.Message{"Application/api": liveApp()}),
			current:     &CurrentRelease{Image: releaseImage},
		}

		plan, err := BuildPlan(ctx, c, []Resolved{appWithRelease(want)}, Marking{})

		require.NoError(t, err)
		assert.Nil(t, plan.Entries[0].Release)
		assert.False(t, plan.HasChanges())
	})

	t.Run("refuses a release for an application whose auto build is enabled", func(t *testing.T) {
		app := liveApp()
		app.AutoBuild = &applicationv1.AutoBuildSettings{Enabled: true, Branch: "main"}
		c := &releasingCluster{fakeCluster: newCluster(map[string]proto.Message{"Application/api": app})}

		_, err := BuildPlan(ctx, c, []Resolved{appWithRelease(want)}, Marking{})

		require.ErrorContains(t, err, "auto build")
	})

	t.Run("allows a release when auto build is configured but disabled", func(t *testing.T) {
		app := liveApp()
		app.AutoBuild = &applicationv1.AutoBuildSettings{Enabled: false, Branch: "main"}
		c := &releasingCluster{fakeCluster: newCluster(map[string]proto.Message{"Application/api": app})}

		_, err := BuildPlan(ctx, c, []Resolved{appWithRelease(want)}, Marking{})

		require.NoError(t, err)
	})

	t.Run("fails when the finder cannot read releases", func(t *testing.T) {
		_, err := BuildPlan(ctx, newCluster(nil), []Resolved{appWithRelease(want)}, Marking{})

		require.ErrorContains(t, err, "release")
	})
}
