package ai_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/sdk/go/manifest"
	"github.com/lon9/minerva/services/ai"
)

const (
	checkProject = "11111111-1111-4111-8111-111111111111"
	checkEnv     = "22222222-2222-4222-8222-222222222222"
)

type fakeLookup struct{}

func (fakeLookup) Projects(context.Context) ([]*projectv1.Project, error) {
	return []*projectv1.Project{{ProjectId: checkProject, Name: "p"}}, nil
}

func (fakeLookup) Environments(context.Context, string) ([]*projectv1.Environment, error) {
	return []*projectv1.Environment{{EnvironmentId: checkEnv, Name: "prod"}}, nil
}

// nothingLiveFinder reports every resource as absent, so every plan row is a create.
type nothingLiveFinder struct{ calls int }

func (f *nothingLiveFinder) Find(context.Context, manifest.Resolved, map[string]string) (proto.Message, error) {
	f.calls++
	return nil, nil
}

type fakeBackends struct {
	finder   *nothingLiveFinder
	override manifest.Finder
	token    string
}

func (b *fakeBackends) ForToken(_ context.Context, token string) (manifest.Lookup, manifest.Finder, func(), error) {
	b.token = token
	if b.override != nil {
		return fakeLookup{}, b.override, func() {}, nil
	}
	return fakeLookup{}, b.finder, func() {}, nil
}

const validBucketManifest = `apiVersion: minerva.dev/v1
kind: Bucket
metadata:
  name: assets
`

func newChecker() (*ai.ManifestChecker, *fakeBackends) {
	b := &fakeBackends{finder: &nothingLiveFinder{}}
	return ai.NewManifestChecker(b), b
}

func TestManifestChecker_ValidManifestYieldsPlan(t *testing.T) {
	c, b := newChecker()

	got, err := c.Check(context.Background(), "tok", checkProject, "", validBucketManifest)

	require.NoError(t, err)
	require.True(t, got.Valid, "errors: %v", got.Errors)
	require.Len(t, got.Plan, 1)
	require.Equal(t, "Bucket", got.Plan[0].GetKind())
	require.Equal(t, "assets", got.Plan[0].GetName())
	require.Equal(t, "create", got.Plan[0].GetAction())
	require.Equal(t, "tok", b.token, "reads must use the caller's token")
}

func TestManifestChecker_ParseErrorIsReportedNotReturned(t *testing.T) {
	c, b := newChecker()

	got, err := c.Check(context.Background(), "tok", checkProject, "", "kind: Nope\n")

	require.NoError(t, err)
	require.False(t, got.Valid)
	require.NotEmpty(t, got.Errors)
	require.Empty(t, got.Plan)
	require.Zero(t, b.finder.calls)
}

func TestManifestChecker_RejectsAManifestNamingAProject(t *testing.T) {
	c, b := newChecker()
	other := validBucketManifest + "  project: 33333333-3333-4333-8333-333333333333\n"

	got, err := c.Check(context.Background(), "tok", checkProject, "", other)

	require.NoError(t, err)
	require.False(t, got.Valid)
	require.Contains(t, got.Errors[0], "metadata.project")
	require.Zero(t, b.finder.calls, "no read may be made for another project")
}

func TestManifestChecker_EmptyManifestIsInvalid(t *testing.T) {
	c, _ := newChecker()

	got, err := c.Check(context.Background(), "tok", checkProject, "", "  \n")

	require.NoError(t, err)
	require.False(t, got.Valid)
}

func TestManifestChecker_DependencyCycleOrUnknownEnvironmentIsInvalid(t *testing.T) {
	c, _ := newChecker()
	m := `apiVersion: minerva.dev/v1
kind: Application
metadata:
  name: web
  environment: staging
`

	got, err := c.Check(context.Background(), "tok", checkProject, "", m)

	require.NoError(t, err)
	require.False(t, got.Valid)
	require.NotEmpty(t, got.Errors)
}

// failingFinder returns err from every Find.
type failingFinder struct{ err error }

func (f failingFinder) Find(context.Context, manifest.Resolved, map[string]string) (proto.Message, error) {
	return nil, f.err
}

func checkerWithFinder(f manifest.Finder) *ai.ManifestChecker {
	return ai.NewManifestChecker(&fakeBackends{finder: nil, override: f})
}

func TestManifestChecker_ServiceNotEnabledIsPlannedAsACreate(t *testing.T) {
	// Arrange
	disabled := status.Error(codes.FailedPrecondition, `storage: service "storage" is not enabled on project p; enable it with EnableService first`)
	c := checkerWithFinder(failingFinder{err: disabled})

	// Act
	got, err := c.Check(context.Background(), "tok", checkProject, "", validBucketManifest)

	// Assert
	require.NoError(t, err)
	require.True(t, got.Valid, "errors: %v", got.Errors)
	require.Len(t, got.Plan, 1)
	require.Equal(t, "create", got.Plan[0].GetAction())
}

func TestManifestChecker_OtherReadFailuresStillFailTheCheck(t *testing.T) {
	// Arrange
	for _, err := range []error{
		status.Error(codes.Unavailable, "storage down"),
		status.Error(codes.FailedPrecondition, "some other precondition"),
	} {
		c := checkerWithFinder(failingFinder{err: err})

		// Act
		got, checkErr := c.Check(context.Background(), "tok", checkProject, "", validBucketManifest)

		// Assert
		if checkErr == nil {
			require.False(t, got.Valid, "%v must not be treated as absent", err)
		}
	}
}

// releaseAwareFinder is a Finder that can also read releases, like the real ClientFinder.
type releaseAwareFinder struct{ nothingLiveFinder }

func (*releaseAwareFinder) CurrentRelease(context.Context, manifest.Resolved, string) (*manifest.CurrentRelease, error) {
	return nil, nil
}

func TestManifestChecker_ApplicationWithReleaseIsPlannedWhenTheFinderReadsReleases(t *testing.T) {
	// Arrange: the finder the backend hands out can read releases.
	b := &fakeBackends{override: &releaseAwareFinder{}}
	c := ai.NewManifestChecker(b)
	src := `apiVersion: minerva.dev/v1
kind: Application
metadata:
  name: web
spec:
  displayName: Web
release:
  image: registry.example.com/web@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
  container:
    port: 8080
`

	// Act
	got, err := c.Check(context.Background(), "tok", checkProject, "prod", src)

	// Assert: the wrapper around the finder must not hide ReleaseFinder.
	require.NoError(t, err)
	require.True(t, got.Valid, "errors: %v", got.Errors)
}

func TestManifestChecker_RefusesResourcesThatGrantAccess(t *testing.T) {
	c, _ := newChecker()

	got, err := c.Check(context.Background(), "tok", checkProject, "",
		"apiVersion: minerva.dev/v1\nkind: ServiceAccount\nmetadata: {name: app}\n")

	require.NoError(t, err)
	assert.False(t, got.Valid)
	assert.Contains(t, strings.Join(got.Errors, " "), "ServiceAccount")
}

func TestDescribedKindsGrantNoAccess(t *testing.T) {
	for _, d := range ai.DesignKinds() {
		assert.False(t, d.Kind.GrantsAccess(), "%s", d.Kind)
	}
}
