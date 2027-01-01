package manifest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
)

func hashOf(t *testing.T, f Finder, rs []Resolved) string {
	t.Helper()
	plan, err := BuildPlan(context.Background(), f, rs, Marking{Manager: "console"})
	require.NoError(t, err)
	h, err := PlanHash(plan)
	require.NoError(t, err)
	return h
}

func displayApp(display string) Resolved {
	return envScoped(resolved(KindApplication, "api", &applicationv1.CreateApplicationRequest{DisplayName: display}, nil))
}

func secretRes(desc string) Resolved {
	return resolved(KindSecret, "token", &secretv1.CreateSecretRequest{Description: desc}, nil)
}

func TestPlanHash(t *testing.T) {
	empty := &fakeFinder{live: map[string]proto.Message{}}

	t.Run("is stable for the same input", func(t *testing.T) {
		first := hashOf(t, empty, []Resolved{displayApp("API")})
		for range 20 {
			assert.Equal(t, first, hashOf(t, empty, []Resolved{displayApp("API")}))
		}
		assert.NotEmpty(t, first)
	})

	t.Run("is stable across map iteration orders", func(t *testing.T) {
		cfg := func() []Resolved {
			data := map[string]string{}
			for _, k := range []string{"A", "B", "C", "D", "E", "F", "G", "H"} {
				data[k] = k
			}
			return []Resolved{envScoped(resolved(KindConfig, "c", &configv1.CreateConfigRevisionRequest{ConfigName: "c", Data: data}, nil))}
		}
		first := hashOf(t, empty, cfg())
		for range 20 {
			assert.Equal(t, first, hashOf(t, empty, cfg()))
		}
	})

	t.Run("differs when the manifest differs", func(t *testing.T) {
		assert.NotEqual(t, hashOf(t, empty, []Resolved{displayApp("API")}), hashOf(t, empty, []Resolved{displayApp("Other")}))
	})

	t.Run("differs when the project differs", func(t *testing.T) {
		other := displayApp("API")
		other.ProjectID = "p2"
		assert.NotEqual(t, hashOf(t, empty, []Resolved{displayApp("API")}), hashOf(t, empty, []Resolved{other}))
	})

	t.Run("differs when a live value changes under the same changed path", func(t *testing.T) {
		live := func(v string) *fakeFinder {
			return &fakeFinder{live: map[string]proto.Message{"Application/api": &applicationv1.Application{ApplicationId: "a1", Name: "api", DisplayName: v}}}
		}
		assert.NotEqual(t, hashOf(t, live("one"), []Resolved{displayApp("API")}), hashOf(t, live("two"), []Resolved{displayApp("API")}))
	})

	t.Run("does not depend on live fields that are not changing", func(t *testing.T) {
		live := func(etag string) *fakeFinder {
			return &fakeFinder{live: map[string]proto.Message{"Application/api": &applicationv1.Application{ApplicationId: "a1", Name: "api", DisplayName: "old", Etag: etag}}}
		}
		assert.Equal(t, hashOf(t, live("e1"), []Resolved{displayApp("API")}), hashOf(t, live("e2"), []Resolved{displayApp("API")}))
	})

	t.Run("does not depend on whether a declared Secret exists yet", func(t *testing.T) {
		created := &fakeFinder{live: map[string]proto.Message{"Secret/token": &secretv1.Secret{SecretId: "s1", Name: "token", Description: "d", Labels: map[string]string{ManagedByLabel: "console"}}}}
		unlabelled := &fakeFinder{live: map[string]proto.Message{"Secret/token": &secretv1.Secret{SecretId: "s1", Name: "token", Description: "d"}}}

		want := hashOf(t, empty, []Resolved{secretRes("d")})

		assert.Equal(t, want, hashOf(t, created, []Resolved{secretRes("d")}))
		assert.Equal(t, want, hashOf(t, unlabelled, []Resolved{secretRes("d")}))
	})

	t.Run("differs when an existing Secret would be updated", func(t *testing.T) {
		stale := &fakeFinder{live: map[string]proto.Message{"Secret/token": &secretv1.Secret{SecretId: "s1", Name: "token", Description: "old"}}}
		assert.NotEqual(t, hashOf(t, empty, []Resolved{secretRes("d")}), hashOf(t, stale, []Resolved{secretRes("d")}))
	})

	t.Run("does not depend on the version a referenced Secret holds", func(t *testing.T) {
		cfg := envScoped(resolved(KindConfig, "api-config", &configv1.CreateConfigRevisionRequest{
			ConfigName: "api-config", SecretRefs: []*configv1.SecretRef{{Name: "T", Secret: "token", Version: 1}},
		}, nil))
		rs := []Resolved{secretRes("d"), cfg}
		existing := &fakeFinder{live: map[string]proto.Message{"Secret/token": &secretv1.Secret{SecretId: "s1", Name: "token", Description: "d"}}}

		assert.Equal(t, hashOf(t, empty, rs), hashOf(t, existing, rs))
	})

	t.Run("differs when the released container settings differ", func(t *testing.T) {
		release := func(port int32) []Resolved {
			r := displayApp("API")
			r.Release = &ReleaseSpec{Image: releaseImage, Container: containerOn(port)}
			return []Resolved{r}
		}
		c := &releasingCluster{fakeCluster: newCluster(nil)}

		assert.NotEqual(t, hashOf(t, c, release(8080)), hashOf(t, c, release(9090)))
	})
}

func TestPlanHash_CoversTheConfigRevisionAReleaseRuns(t *testing.T) {
	// Arrange: the Config is unchanged in the plan, but it has a newer revision.
	finder := func(revision int32) Finder {
		return newConfigRecordingCluster(
			map[string]proto.Message{"Config/api": liveNamedConfig("api", revision, map[string]string{"A": "b"})},
			&CurrentRelease{Image: "registry.example/old:1", ConfigRef: "api-1"},
		)
	}
	rs := func() []Resolved { return []Resolved{appReleasingConfig("api")} }

	// Act + Assert
	assert.NotEqual(t, hashOf(t, finder(2), rs()), hashOf(t, finder(3), rs()))
}
