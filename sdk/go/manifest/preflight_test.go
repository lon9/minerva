package manifest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	releasev1 "github.com/lon9/minerva/proto/paas/release/v1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
)

func containerOn(port int32) *releasev1.Container { return &releasev1.Container{Port: port} }

func TestServicesFor(t *testing.T) {
	app := displayApp("API")
	app.Release = &ReleaseSpec{Image: releaseImage}
	cfg := envScoped(resolved(KindConfig, "c", &configv1.CreateConfigRevisionRequest{
		SecretRefs:   []*configv1.SecretRef{{Secret: "s", Version: 1}},
		DatabaseRefs: []*configv1.DatabaseRef{{DatabaseId: "db"}},
	}, nil))
	env := resolved(KindEnvironment, "prod", &projectv1.CreateEnvironmentRequest{}, nil)

	got := ServicesFor([]Resolved{env, app, cfg})

	assert.Equal(t, []string{"application", "build", "config", "database", "release", "secret"}, got)
}

// secretVersions is a Finder that also reads Secret versions.
type secretVersions struct {
	*fakeFinder
	versions map[string][]*secretv1.SecretVersion // by secret id
}

func (s *secretVersions) SecretVersions(_ context.Context, _, secretID string) ([]*secretv1.SecretVersion, error) {
	return s.versions[secretID], nil
}

func secretConfig(refs ...*configv1.SecretRef) Resolved {
	return envScoped(resolved(KindConfig, "api-config", &configv1.CreateConfigRevisionRequest{ConfigName: "api-config", SecretRefs: refs}, nil))
}

func enabledVersion(n int32) *secretv1.SecretVersion {
	return &secretv1.SecretVersion{Version: n, State: secretv1.SecretVersionState_SECRET_VERSION_STATE_ENABLED}
}

func missingFor(t *testing.T, f Finder, rs ...Resolved) []MissingSecretVersion {
	t.Helper()
	plan, err := BuildPlan(context.Background(), f, rs, Marking{})
	require.NoError(t, err)
	got, err := MissingSecretVersions(context.Background(), f, plan)
	require.NoError(t, err)
	return got
}

func TestMissingSecretVersions(t *testing.T) {
	existing := func(versions ...*secretv1.SecretVersion) *secretVersions {
		return &secretVersions{
			fakeFinder: &fakeFinder{live: map[string]proto.Message{"Secret/token": &secretv1.Secret{SecretId: "s1", Name: "token"}}},
			versions:   map[string][]*secretv1.SecretVersion{"s1": versions},
		}
	}
	ref := &configv1.SecretRef{Name: "T", Secret: "token", Version: 1}

	t.Run("a declared Secret that does not exist yet", func(t *testing.T) {
		f := &secretVersions{fakeFinder: &fakeFinder{live: map[string]proto.Message{}}}

		got := missingFor(t, f, secretRes("d"), secretConfig(ref))

		assert.Equal(t, []MissingSecretVersion{{Secret: "token", Version: 1, Exists: false, NextVersion: 1}}, got)
	})

	t.Run("an existing Secret without any version", func(t *testing.T) {
		got := missingFor(t, existing(), secretConfig(ref))

		assert.Equal(t, []MissingSecretVersion{{Secret: "token", Version: 1, Exists: true, NextVersion: 1}}, got)
	})

	t.Run("a disabled version does not count and the next one has a new number", func(t *testing.T) {
		disabled := enabledVersion(1)
		disabled.State = secretv1.SecretVersionState_SECRET_VERSION_STATE_DISABLED

		got := missingFor(t, existing(disabled), secretConfig(ref))

		assert.Equal(t, []MissingSecretVersion{{Secret: "token", Version: 1, Exists: true, NextVersion: 2}}, got)
	})

	t.Run("nothing is missing when the referenced version is enabled", func(t *testing.T) {
		assert.Empty(t, missingFor(t, existing(enabledVersion(1)), secretConfig(ref)))
	})

	t.Run("an undeclared Secret that does not exist is reported once", func(t *testing.T) {
		f := &secretVersions{fakeFinder: &fakeFinder{live: map[string]proto.Message{}}}
		twice := secretConfig(ref, &configv1.SecretRef{Name: "U", Secret: "token", Version: 1})

		assert.Len(t, missingFor(t, f, twice), 1)
	})
}

type disabledFinder struct{ *fakeCluster }

func (disabledFinder) Find(context.Context, Resolved, map[string]string) (proto.Message, error) {
	return nil, status.Error(codes.FailedPrecondition, `service "database" is not enabled on project "p1"`)
}

func (disabledFinder) CurrentRelease(context.Context, Resolved, string, string) (*CurrentRelease, error) {
	return nil, status.Error(codes.FailedPrecondition, `service "release" is not enabled on project "p1"`)
}

func TestAbsentWhenDisabled(t *testing.T) {
	ctx := context.Background()
	f := AbsentWhenDisabled(disabledFinder{newCluster(nil)})
	db := envScoped(resolved(KindDatabase, "db", &databasev1.CreateDatabaseRequest{}, nil))

	got, err := f.Find(ctx, db, nil)
	require.NoError(t, err)
	assert.Nil(t, got)

	current, err := f.(ReleaseFinder).CurrentRelease(ctx, db, "a1", "r1")
	require.NoError(t, err)
	assert.Nil(t, current)
}

func TestBuildPlan_WebApplicationNeedsAPortToRelease(t *testing.T) {
	ctx := context.Background()
	app := func(kind applicationv1.ApplicationKind, container *releasev1.Container) []Resolved {
		r := envScoped(resolved(KindApplication, "api", &applicationv1.CreateApplicationRequest{DisplayName: "API", Kind: kind}, nil))
		r.Release = &ReleaseSpec{Image: releaseImage, Container: container}
		return []Resolved{r}
	}
	empty := func() *releasingCluster { return &releasingCluster{fakeCluster: newCluster(nil)} }

	t.Run("a web Application without a port is refused", func(t *testing.T) {
		for _, c := range []*releasev1.Container{nil, containerOn(0), containerOn(70000)} {
			_, err := BuildPlan(ctx, empty(), app(applicationv1.ApplicationKind_APPLICATION_KIND_UNSPECIFIED, c), Marking{})
			require.ErrorContains(t, err, "release.container.port")
		}
	})

	t.Run("a worker needs none", func(t *testing.T) {
		_, err := BuildPlan(ctx, empty(), app(applicationv1.ApplicationKind_APPLICATION_KIND_WORKER, nil), Marking{})
		require.NoError(t, err)
	})

	t.Run("an existing worker needs none even when the manifest leaves kind out", func(t *testing.T) {
		live := liveApp()
		live.Kind = applicationv1.ApplicationKind_APPLICATION_KIND_WORKER
		c := &releasingCluster{fakeCluster: newCluster(map[string]proto.Message{"Application/api": live})}

		_, err := BuildPlan(ctx, c, app(applicationv1.ApplicationKind_APPLICATION_KIND_UNSPECIFIED, nil), Marking{})

		require.NoError(t, err)
	})

	t.Run("nothing is asked when the image already runs", func(t *testing.T) {
		c := &releasingCluster{
			fakeCluster: newCluster(map[string]proto.Message{"Application/api": liveApp()}),
			current:     &CurrentRelease{Image: releaseImage},
		}

		_, err := BuildPlan(ctx, c, app(applicationv1.ApplicationKind_APPLICATION_KIND_UNSPECIFIED, nil), Marking{})

		require.NoError(t, err)
	})
}
