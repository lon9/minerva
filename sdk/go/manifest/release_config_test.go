package manifest

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
)

// configRecordingCluster records the ConfigRef each Release was started with.
type configRecordingCluster struct {
	*releasingCluster
	configRefs []string
}

func (c *configRecordingCluster) Release(ctx context.Context, res Resolved, applicationID string, spec ReleaseSpec) error {
	c.configRefs = append(c.configRefs, spec.ConfigRef)
	return c.releasingCluster.Release(ctx, res, applicationID, spec)
}

func newConfigRecordingCluster(live map[string]proto.Message, current *CurrentRelease) *configRecordingCluster {
	return &configRecordingCluster{releasingCluster: &releasingCluster{fakeCluster: newCluster(live), current: current}}
}

// namedConfig is a Config of the test Environment, declared with data.
func namedConfig(name string, data map[string]string) Resolved {
	return envScoped(resolved(KindConfig, name, &configv1.CreateConfigRevisionRequest{ConfigName: name, Data: data}, nil))
}

// liveNamedConfig is a Config whose newest revision is <name>-<revision>, holding data.
func liveNamedConfig(name string, revision int32, data map[string]string) *configv1.ConfigRevision {
	return &configv1.ConfigRevision{Name: fmt.Sprintf("%s-%d", name, revision), ConfigName: name, Revision: revision, Data: data}
}

func appReleasingConfig(configName string) Resolved {
	return appWithRelease(ReleaseSpec{Image: releaseImage, ConfigRef: configName})
}

func TestApply_ReleaseUsesTheLatestRevisionOfTheNamedConfig(t *testing.T) {
	ctx := context.Background()

	t.Run("creates the Config first and releases its new revision", func(t *testing.T) {
		// Arrange
		c := newConfigRecordingCluster(nil, nil)
		declared := []Resolved{namedConfig("api", map[string]string{"A": "b"}), appReleasingConfig("api")}

		// Act
		res, err := Apply(ctx, c, c, declared, fastOpts)

		// Assert
		require.NoError(t, err)
		assert.Equal(t, []Status{StatusCreated, StatusCreated}, statuses(res))
		assert.Equal(t, []string{"api-1"}, c.configRefs)
	})

	t.Run("an unchanged release names the same revision and is not repeated", func(t *testing.T) {
		// Arrange
		live := map[string]proto.Message{
			"Application/api": liveApp(),
			"Config/api":      liveNamedConfig("api", 3, map[string]string{"A": "b"}),
		}
		c := newConfigRecordingCluster(live, &CurrentRelease{Image: releaseImage, ConfigRef: "api-3"})

		// Act
		res, err := Apply(ctx, c, c, []Resolved{namedConfig("api", map[string]string{"A": "b"}), appReleasingConfig("api")}, fastOpts)

		// Assert
		require.NoError(t, err)
		assert.Equal(t, []Status{StatusUnchanged, StatusUnchanged}, statuses(res))
		assert.Empty(t, c.configRefs)
	})

	t.Run("a Config change releases the new revision onto an unchanged application", func(t *testing.T) {
		// Arrange
		live := map[string]proto.Message{
			"Application/api": liveApp(),
			"Config/api":      liveNamedConfig("api", 3, map[string]string{"A": "b"}),
		}
		c := newConfigRecordingCluster(live, &CurrentRelease{Image: releaseImage, ConfigRef: "api-3"})

		// Act
		res, err := Apply(ctx, c, c, []Resolved{namedConfig("api", map[string]string{"A": "c"}), appReleasingConfig("api")}, fastOpts)

		// Assert
		require.NoError(t, err)
		assert.Equal(t, []Status{StatusUpdated, StatusUpdated}, statuses(res), "the release counts as an update of the application")
		assert.Equal(t, []string{"api-4"}, c.configRefs, "the new revision is named, not the old one")
	})

	t.Run("refuses a release that names no Config of that name", func(t *testing.T) {
		c := newConfigRecordingCluster(map[string]proto.Message{"Application/api": liveApp()}, nil)

		_, err := Apply(ctx, c, c, []Resolved{appReleasingConfig("missing")}, fastOpts)

		require.ErrorContains(t, err, "no Config")
		assert.Empty(t, c.configRefs)
	})
}

func TestBuildPlan_ReleaseShowsAConfigRevisionChange(t *testing.T) {
	ctx := context.Background()

	t.Run("a Config the manifest is about to change makes the release a change", func(t *testing.T) {
		// Arrange
		live := map[string]proto.Message{
			"Application/api": liveApp(),
			"Config/api":      liveNamedConfig("api", 1, map[string]string{"A": "b"}),
		}
		c := newConfigRecordingCluster(live, &CurrentRelease{Image: releaseImage, ConfigRef: "api-1"})

		// Act
		plan, err := BuildPlan(ctx, c, []Resolved{namedConfig("api", map[string]string{"A": "c"}), appReleasingConfig("api")}, Marking{})

		// Assert
		require.NoError(t, err)
		require.NotNil(t, plan.Entries[1].Release, "apply will cut a new revision and release it")
		assert.Equal(t, ReleaseChange{From: releaseImage, To: releaseImage}, *plan.Entries[1].Release)
	})

	t.Run("an unchanged Config resolves to its latest revision: no release change", func(t *testing.T) {
		// Arrange
		live := map[string]proto.Message{
			"Application/api": liveApp(),
			"Config/api":      liveNamedConfig("api", 3, map[string]string{"A": "b"}),
		}
		c := newConfigRecordingCluster(live, &CurrentRelease{Image: releaseImage, ConfigRef: "api-3"})

		// Act
		plan, err := BuildPlan(ctx, c, []Resolved{namedConfig("api", map[string]string{"A": "b"}), appReleasingConfig("api")}, Marking{})

		// Assert
		require.NoError(t, err)
		assert.Nil(t, plan.Entries[1].Release)
	})

	t.Run("a Config that does not exist and is not declared is refused", func(t *testing.T) {
		c := newConfigRecordingCluster(map[string]proto.Message{"Application/api": liveApp()}, nil)

		_, err := BuildPlan(ctx, c, []Resolved{appReleasingConfig("missing")}, Marking{})

		require.ErrorContains(t, err, "no Config")
	})
}

func TestOrder_PutsTheConfigBeforeTheApplicationThatReleasesIt(t *testing.T) {
	// Arrange: the Application comes first in the document.
	const src = `
apiVersion: minerva.dev/v1
kind: Application
metadata: {name: api, project: shop, environment: prod}
spec: {displayName: API}
release:
  image: registry.example.com/shop/api@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
  configRef: api
---
apiVersion: minerva.dev/v1
kind: Config
metadata: {name: api, project: shop, environment: prod}
spec:
  data: {A: b}
`

	// Act
	ordered, err := Order(mustParseInternal(t, src))

	// Assert
	require.NoError(t, err)
	require.Len(t, ordered, 2)
	assert.Equal(t, KindConfig, ordered[0].Kind, "the Config comes before the Release that names it")
}
