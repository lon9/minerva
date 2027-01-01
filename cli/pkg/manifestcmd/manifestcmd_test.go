package manifestcmd

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/sdk/go/manifest"
)

type fakeBackend struct {
	live   map[string]proto.Message
	listed map[manifest.Kind][]proto.Message
	calls  []string
}

func (b *fakeBackend) List(_ context.Context, kind manifest.Kind, _, _ string) ([]proto.Message, error) {
	return b.listed[kind], nil
}

func (b *fakeBackend) ListWorkspaces(context.Context, string, string) ([]string, error) {
	return nil, nil
}

func (b *fakeBackend) Projects(context.Context) ([]*projectv1.Project, error) {
	return []*projectv1.Project{{ProjectId: "p1", Name: "shop"}}, nil
}

func (b *fakeBackend) Environments(context.Context, string) ([]*projectv1.Environment, error) {
	return []*projectv1.Environment{{EnvironmentId: "e1", Name: "prod"}}, nil
}

func (b *fakeBackend) Find(_ context.Context, res manifest.Resolved, _ map[string]string) (proto.Message, error) {
	return b.live[string(res.Kind)+"/"+res.Metadata.Name], nil
}

func (b *fakeBackend) Create(_ context.Context, req proto.Message) error {
	b.calls = append(b.calls, "create "+string(req.ProtoReflect().Descriptor().Name()))
	return nil
}
func (b *fakeBackend) Update(context.Context, proto.Message) error {
	b.calls = append(b.calls, "update")
	return nil
}
func (b *fakeBackend) Delete(_ context.Context, res manifest.Resolved, _ proto.Message) error {
	b.calls = append(b.calls, "delete "+string(res.Kind)+"/"+res.Metadata.Name)
	delete(b.live, string(res.Kind)+"/"+res.Metadata.Name) // apply waits for the old one to be gone
	return nil
}

const topicManifest = `apiVersion: minerva.dev/v1
kind: Topic
metadata:
  name: orders
  project: shop
spec: {}
`

const webManifest = `apiVersion: minerva.dev/v1
kind: Application
metadata:
  name: web
  project: shop
  environment: prod
spec:
  kind: APPLICATION_KIND_WEB
`

// run executes the root with args and returns stdout, stderr and the error.
func run(t *testing.T, b *fakeBackend, stdin string, args ...string) (string, string, error) {
	t.Helper()
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	f := &cmdutil.Factory{IOStreams: cmdutil.IOStreams{In: strings.NewReader(stdin), Out: out, ErrOut: errOut}}
	backend := func(context.Context) (Backend, func(), error) {
		return Backend{Lookup: b, Finder: b, Executor: b}, func() {}, nil
	}
	root := &cobra.Command{Use: "minerva", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().StringP(cmdutil.FlagOutput, "o", "", "")
	root.PersistentFlags().Bool(cmdutil.FlagVerbose, false, "")
	root.SetOut(out)
	root.SetErr(errOut)
	root.AddCommand(newPlanCommand(f, backend), newApplyCommand(f, backend))
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), errOut.String(), err
}

func writeManifest(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "m.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestPlan_ShowsCreateWithoutWriting(t *testing.T) {
	// Arrange
	b := &fakeBackend{}

	// Act
	out, _, err := run(t, b, "", "plan", "-f", writeManifest(t, topicManifest))

	// Assert
	require.NoError(t, err)
	assert.Contains(t, out, "Topic")
	assert.Contains(t, out, "orders")
	assert.Contains(t, out, "1 to create")
	assert.Empty(t, b.calls)
}

func TestPlan_JSONOutput(t *testing.T) {
	// Arrange
	b := &fakeBackend{}

	// Act
	out, _, err := run(t, b, "", "plan", "-o", "json", "-f", writeManifest(t, topicManifest))

	// Assert
	require.NoError(t, err)
	var got struct {
		Entries []struct{ Action, Kind, Name string }
	}
	require.NoError(t, json.Unmarshal([]byte(out), &got))
	require.Len(t, got.Entries, 1)
	assert.Equal(t, "create", got.Entries[0].Action)
}

func TestPlan_ReadsManifestFromStdin(t *testing.T) {
	// Arrange
	b := &fakeBackend{}

	// Act
	out, _, err := run(t, b, topicManifest, "plan", "-f", "-")

	// Assert
	require.NoError(t, err)
	assert.Contains(t, out, "orders")
}

func TestPlan_RequiresFile(t *testing.T) {
	// Act
	_, _, err := run(t, &fakeBackend{}, "", "plan")

	// Assert
	require.Error(t, err)
	assert.Contains(t, err.Error(), "-f")
}

func TestPlan_ProjectFlagOverridesMetadata(t *testing.T) {
	// Arrange
	b := &fakeBackend{}
	m := strings.Replace(topicManifest, "  project: shop\n", "  project: ghost\n", 1)

	// Act
	_, _, err := run(t, b, "", "plan", "--project", "shop", "-f", writeManifest(t, m))

	// Assert
	require.NoError(t, err)
}

func TestApply_CreatesWithYes(t *testing.T) {
	// Arrange
	b := &fakeBackend{}

	// Act
	out, _, err := run(t, b, "", "apply", "--yes", "-f", writeManifest(t, topicManifest))

	// Assert
	require.NoError(t, err)
	assert.Equal(t, []string{"create CreateTopicRequest"}, b.calls)
	assert.Contains(t, out, "created")
}

func TestApply_DeclinedConfirmationChangesNothing(t *testing.T) {
	// Arrange: a terminal-like confirmation is simulated through the seam.
	b := &fakeBackend{}
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	f := &cmdutil.Factory{IOStreams: cmdutil.IOStreams{In: strings.NewReader("n\n"), Out: out, ErrOut: errOut}}
	cmd := newApplyCommand(f, func(context.Context) (Backend, func(), error) {
		return Backend{Lookup: b, Finder: b, Executor: b}, func() {}, nil
	})
	cmd.SetOut(out)
	cmd.SetArgs([]string{"-f", writeManifest(t, topicManifest)})
	cmd.PersistentFlags().StringP(cmdutil.FlagOutput, "o", "", "")
	cmd.PersistentFlags().Bool(cmdutil.FlagVerbose, false, "")
	forceInteractive = true
	t.Cleanup(func() { forceInteractive = false })

	// Act
	err := cmd.Execute()

	// Assert
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cancel")
	assert.Empty(t, b.calls)
}

func TestApply_NothingToDoWhenUpToDate(t *testing.T) {
	// Arrange
	b := &fakeBackend{live: map[string]proto.Message{
		"Topic/orders": &pubsubv1.Topic{TopicId: "t1", Name: "orders", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}},
	}}

	// Act
	out, _, err := run(t, b, "", "apply", "--yes", "-f", writeManifest(t, topicManifest))

	// Assert
	require.NoError(t, err)
	assert.Contains(t, out, "up to date")
	assert.Empty(t, b.calls)
}

func replaceBackend() *fakeBackend {
	return &fakeBackend{live: map[string]proto.Message{
		"Application/web": &applicationv1.Application{ApplicationId: "a1", Name: "web",
			Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WORKER},
	}}
}

func TestApply_RefusesReplacementWithoutAllowReplace(t *testing.T) {
	// Arrange
	b := replaceBackend()

	// Act
	_, _, err := run(t, b, "", "apply", "--yes", "-f", writeManifest(t, webManifest))

	// Assert
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--allow-replace")
	assert.Empty(t, b.calls)
}

func TestApply_ReplacesWithAllowReplace(t *testing.T) {
	// Arrange
	b := replaceBackend()

	// Act
	out, _, err := run(t, b, "", "apply", "--yes", "--allow-replace", "-f", writeManifest(t, webManifest))

	// Assert
	require.NoError(t, err)
	assert.Equal(t, []string{"delete Application/web", "create CreateApplicationRequest"}, b.calls)
	assert.Contains(t, out, "replaced")
}

const topicSpecChange = `apiVersion: minerva.dev/v1
kind: Subscription
metadata:
  name: billing
  project: shop
refs:
  topic: orders
spec:
  startFrom: START_FROM_NEW
`

func TestApply_DataBearingReplacementNeedsTheNameRetyped(t *testing.T) {
	// Arrange
	live := map[string]proto.Message{
		"Topic/orders": &pubsubv1.Topic{TopicId: "t1", Name: "orders", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}},
		"Subscription/billing": &pubsubv1.Subscription{SubscriptionId: "s1", Name: "billing", TopicId: "t1", StartFrom: pubsubv1.StartFrom_START_FROM_ALL,
			Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}},
	}
	path := writeManifest(t, topicSpecChange)

	t.Run("wrong name cancels", func(t *testing.T) {
		b := &fakeBackend{live: live}
		_, _, err := run(t, b, "nope\n", "apply", "--yes", "--allow-replace", "-f", path)
		require.Error(t, err)
		assert.Empty(t, b.calls)
	})
	t.Run("matching name proceeds", func(t *testing.T) {
		b := &fakeBackend{live: live}
		_, _, err := run(t, b, "billing\n", "apply", "--yes", "--allow-replace", "-f", path)
		require.NoError(t, err)
		assert.NotEmpty(t, b.calls)
	})
}

func managedApp(name, manager string) *applicationv1.Application {
	return &applicationv1.Application{Name: name, Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WEB, Labels: map[string]string{manifest.ManagedByLabel: manager}}
}

func pruneBackend() *fakeBackend {
	return &fakeBackend{
		live: map[string]proto.Message{"Application/web": managedApp("web", "project-p1")},
		listed: map[manifest.Kind][]proto.Message{KindApp: {
			managedApp("web", "project-p1"), managedApp("old", "project-p1"), managedApp("theirs", "other"),
		}},
	}
}

const KindApp = manifest.KindApplication

func TestPlan_PruneListsDeletionsWithoutDeleting(t *testing.T) {
	b := pruneBackend()

	out, _, err := run(t, b, "", "plan", "--prune", "-f", writeManifest(t, webManifest))

	require.NoError(t, err)
	assert.Contains(t, out, "old")
	assert.NotContains(t, out, "theirs")
	assert.Contains(t, out, "1 to delete")
	assert.Empty(t, b.calls)
}

func TestApply_PruneDeletesMarkedUndeclaredResources(t *testing.T) {
	b := pruneBackend()

	out, _, err := run(t, b, "", "apply", "--prune", "--yes", "-f", writeManifest(t, webManifest))

	require.NoError(t, err)
	assert.Equal(t, []string{"delete Application/old"}, b.calls)
	assert.Contains(t, out, "deleted")
}

func TestApply_PruneBeyondHalfNeedsForcePrune(t *testing.T) {
	b := pruneBackend()
	b.listed[KindApp] = append(b.listed[KindApp], managedApp("old2", "project-p1"))
	path := writeManifest(t, webManifest)

	_, _, err := run(t, b, "", "apply", "--prune", "--yes", "-f", path)
	require.ErrorContains(t, err, "--force-prune")
	assert.Empty(t, b.calls)

	_, _, err = run(t, b, "", "apply", "--prune", "--force-prune", "--yes", "-f", path)
	require.NoError(t, err)
	assert.Equal(t, []string{"delete Application/old", "delete Application/old2"}, b.calls)
}

func TestApply_WithoutPruneNeverDeletes(t *testing.T) {
	b := pruneBackend()

	_, _, err := run(t, b, "", "apply", "--yes", "-f", writeManifest(t, webManifest))

	require.NoError(t, err)
	assert.Empty(t, b.calls)
}

func dataPruneBackend() *fakeBackend {
	b := pruneBackend()
	b.listed[KindApp] = []proto.Message{managedApp("web", "project-p1")}
	b.listed[manifest.KindBucket] = []proto.Message{
		&storagev1.Bucket{Name: "old-bucket", Labels: map[string]string{manifest.ManagedByLabel: "project-p1"}},
		&storagev1.Bucket{Name: "keep-bucket", Labels: map[string]string{manifest.ManagedByLabel: "project-p1"}},
	}
	return b
}

func TestApply_PruneOfDataBearingResourceNeedsItsNameTyped(t *testing.T) {
	// Arrange
	b := dataPruneBackend()
	path := writeManifest(t, webManifest+"---\n"+bucketManifest)

	// Act: --yes does not skip the name prompt
	_, _, err := run(t, b, "wrong\n", "apply", "--prune", "--force-prune", "--yes", "-f", path)

	// Assert
	require.ErrorContains(t, err, "name did not match")
	assert.Empty(t, b.calls)

	// Act
	_, _, err = run(t, b, "old-bucket\n", "apply", "--prune", "--force-prune", "--yes", "-f", path)

	// Assert
	require.NoError(t, err)
	assert.Equal(t, []string{"create CreateBucketRequest", "delete Bucket/old-bucket"}, b.calls, "the declared bucket is created, only the undeclared one is deleted")
}

const bucketManifest = `apiVersion: minerva.dev/v1
kind: Bucket
metadata:
  name: keep-bucket
  project: shop
spec: {}
`

func managedEnv(name, id, manager string) *projectv1.Environment {
	return &projectv1.Environment{Name: name, EnvironmentId: id, Labels: map[string]string{manifest.ManagedByLabel: manager}}
}

func envPruneBackend() *fakeBackend {
	b := pruneBackend()
	b.listed[KindApp] = []proto.Message{managedApp("web", "project-p1")}
	b.listed[manifest.KindEnvironment] = []proto.Message{managedEnv("prod", "e1", "project-p1"), managedEnv("staging", "e2", "project-p1")}
	return b
}

func TestApply_PruneEnvironmentsNeedsPrune(t *testing.T) {
	// Arrange
	b := envPruneBackend()

	// Act
	_, _, err := run(t, b, "", "apply", "--prune-environments", "--yes", "-f", writeManifest(t, webManifest))

	// Assert
	require.ErrorContains(t, err, "--prune-environments needs --prune")
	assert.Empty(t, b.calls)
}

func TestPlan_PruneEnvironmentsListsTheEnvironmentWithoutDeleting(t *testing.T) {
	// Arrange
	b := envPruneBackend()

	// Act
	out, _, err := run(t, b, "", "plan", "--prune", "--prune-environments", "-f", writeManifest(t, webManifest))

	// Assert
	require.NoError(t, err)
	assert.Contains(t, out, "staging")
	assert.Empty(t, b.calls)
}

func TestApply_PruneEnvironmentsNeedsItsNameTypedEvenWithYes(t *testing.T) {
	// Arrange
	b := envPruneBackend()
	path := writeManifest(t, webManifest)

	// Act
	_, _, err := run(t, b, "wrong\n", "apply", "--prune", "--prune-environments", "--force-prune", "--yes", "-f", path)

	// Assert
	require.ErrorContains(t, err, "name did not match")
	assert.Empty(t, b.calls)

	// Act
	_, _, err = run(t, b, "staging\n", "apply", "--prune", "--prune-environments", "--force-prune", "--yes", "-f", path)

	// Assert
	require.NoError(t, err)
	assert.Equal(t, []string{"delete Environment/staging"}, b.calls)
}

func TestApply_PruneWithoutEnvironmentsLeavesThemAlone(t *testing.T) {
	// Arrange
	b := envPruneBackend()

	// Act
	_, _, err := run(t, b, "", "apply", "--prune", "--yes", "-f", writeManifest(t, webManifest))

	// Assert
	require.NoError(t, err)
	assert.Empty(t, b.calls)
}
