package manifestcmd

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/sdk/go/manifest"
)

// fakeReader serves one Project "shop" with one Environment "prod", an
// Application "web", a Topic "orders", a Config and a custom domain that cannot be exported.
type fakeReader struct{}

func (fakeReader) Projects(context.Context) ([]*projectv1.Project, error) {
	return []*projectv1.Project{{ProjectId: "p1", Name: "shop"}}, nil
}

func (fakeReader) Environments(context.Context, string) ([]*projectv1.Environment, error) {
	return []*projectv1.Environment{{EnvironmentId: "e1", Name: "prod"}}, nil
}

func (fakeReader) Applications(context.Context, string, string) ([]*applicationv1.Application, error) {
	return []*applicationv1.Application{{ApplicationId: "a1", Name: "web"}}, nil
}

func (fakeReader) Functions(context.Context, string, string) ([]*functionv1.Function, error) {
	return nil, nil
}

func (fakeReader) Volumes(context.Context, string, string) ([]*applicationv1.Volume, error) {
	return nil, nil
}
func (fakeReader) Jobs(context.Context, string, string) ([]*applicationv1.Job, error) {
	return nil, nil
}

func (fakeReader) KVStores(context.Context, string, string) ([]*kvv1.KVStore, error) {
	return nil, nil
}
func (fakeReader) Databases(context.Context, string, string) ([]*databasev1.Database, error) {
	return nil, nil
}

func (fakeReader) ConfigRevisions(context.Context, string, string) ([]*configv1.ConfigRevision, error) {
	return []*configv1.ConfigRevision{{Name: "s-1", ConfigName: "s", Revision: 1, SecretRefs: []*configv1.SecretRef{{Name: "K", Secret: "k", Version: 1}}}}, nil
}

func (fakeReader) Topics(context.Context, string) ([]*pubsubv1.Topic, error) {
	return []*pubsubv1.Topic{{TopicId: "t1", Name: "orders"}}, nil
}

func (fakeReader) Subscriptions(context.Context, string, string) ([]*pubsubv1.Subscription, error) {
	return nil, nil
}

func (fakeReader) Secrets(context.Context, string) ([]*secretv1.Secret, error) {
	return nil, nil
}

func (fakeReader) Buckets(context.Context, string) ([]*storagev1.Bucket, error) {
	return nil, nil
}

func (fakeReader) CustomDomains(context.Context, string) ([]*routingv1.CustomDomain, error) {
	return []*routingv1.CustomDomain{{EnvironmentId: "e1", Hostname: "gone.example.test",
		Target: &routingv1.CustomDomain_ApplicationId{ApplicationId: "missing"}}}, nil
}

func runExport(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	f := &cmdutil.Factory{IOStreams: cmdutil.IOStreams{In: strings.NewReader(""), Out: out, ErrOut: errOut}}
	reader := func(context.Context) (manifest.LiveReader, func(), error) { return fakeReader{}, func() {}, nil }
	root := &cobra.Command{Use: "minerva", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().StringP(cmdutil.FlagOutput, "o", "", "")
	root.PersistentFlags().Bool(cmdutil.FlagVerbose, false, "")
	root.SetOut(out)
	root.SetErr(errOut)
	root.AddCommand(newExportCommand(f, reader))
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), errOut.String(), err
}

func TestExport_WritesManifestToStdoutAndWarningsToStderr(t *testing.T) {
	// Act
	out, errOut, err := runExport(t, "export", "--project", "shop")

	// Assert
	require.NoError(t, err)
	assert.Contains(t, out, "kind: Application")
	assert.Contains(t, out, "kind: Topic")
	assert.Contains(t, out, "kind: Config")
	assert.Contains(t, errOut, "gone.example.test")
	assert.NotContains(t, out, "skipped", "warnings must not corrupt the manifest on stdout")

	rs, err := manifest.Parse(strings.NewReader(out))
	require.NoError(t, err, out)
	assert.Len(t, rs, 4) // Environment, Topic, Config, Application
}

func TestExport_EnvironmentFlagLimitsTheExport(t *testing.T) {
	out, _, err := runExport(t, "export", "--project", "shop", "--environment", "prod")

	require.NoError(t, err)
	assert.Contains(t, out, "kind: Application")
	assert.NotContains(t, out, "kind: Topic")
}

func TestExport_RequiresProject(t *testing.T) {
	_, _, err := runExport(t, "export")

	require.ErrorContains(t, err, "--project")
}

func TestExport_RejectsNonYAMLOutput(t *testing.T) {
	_, _, err := runExport(t, "export", "--project", "shop", "-o", "json")

	require.Error(t, err)
}
