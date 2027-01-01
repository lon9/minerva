package templatecmd

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/clitest"
	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
)

const project = "11111111-1111-4111-8111-111111111111"

type fakeClient struct {
	manifestv1.ManifestServiceClient
	created *manifestv1.CreateTemplateRequest
	added   *manifestv1.AddTemplateVersionRequest
	removed string

	description string

	published   *manifestv1.PublishTemplateRequest
	unpublished string
}

func (f *fakeClient) PublishTemplate(_ context.Context, in *manifestv1.PublishTemplateRequest, _ ...grpc.CallOption) (*manifestv1.Template, error) {
	f.published = in
	return &manifestv1.Template{TemplateId: in.TemplateId, PublishedVersion: in.Version}, nil
}

func (f *fakeClient) UnpublishTemplate(_ context.Context, in *manifestv1.UnpublishTemplateRequest, _ ...grpc.CallOption) (*manifestv1.UnpublishTemplateResponse, error) {
	f.unpublished = in.TemplateId
	return &manifestv1.UnpublishTemplateResponse{}, nil
}

func (f *fakeClient) CreateTemplate(_ context.Context, in *manifestv1.CreateTemplateRequest, _ ...grpc.CallOption) (*manifestv1.Template, error) {
	f.created = in
	return &manifestv1.Template{TemplateId: "t1", Name: in.Name, LatestVersion: 1}, nil
}

func (f *fakeClient) AddTemplateVersion(_ context.Context, in *manifestv1.AddTemplateVersionRequest, _ ...grpc.CallOption) (*manifestv1.TemplateVersion, error) {
	f.added = in
	return &manifestv1.TemplateVersion{TemplateId: in.TemplateId, Version: 2}, nil
}

func (f *fakeClient) ListTemplates(_ context.Context, in *manifestv1.ListTemplatesRequest, _ ...grpc.CallOption) (*manifestv1.ListTemplatesResponse, error) {
	if in.PageToken == "" {
		return &manifestv1.ListTemplatesResponse{Templates: []*manifestv1.Template{{TemplateId: "t1", Name: "one", Description: f.description}}, NextPageToken: "n"}, nil
	}
	return &manifestv1.ListTemplatesResponse{Templates: []*manifestv1.Template{{TemplateId: "t2", Name: "two"}}}, nil
}

func (f *fakeClient) DeleteTemplate(_ context.Context, in *manifestv1.DeleteTemplateRequest, _ ...grpc.CallOption) (*manifestv1.DeleteTemplateResponse, error) {
	f.removed = in.TemplateId
	return &manifestv1.DeleteTemplateResponse{}, nil
}

func run(t *testing.T, c *fakeClient, stdin string, args ...string) (string, string, error) {
	t.Helper()
	f, _ := clitest.NewFactory(t, func(*grpc.Server) {})
	f.IOStreams.In = strings.NewReader(stdin)
	root := &cobra.Command{Use: "minerva", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().StringP("output", "o", "table", "")
	root.AddCommand(newCommand(f, func(context.Context) (manifestv1.ManifestServiceClient, func(), error) { return c, func() {}, nil }))
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetIn(strings.NewReader(stdin))
	root.SetArgs(append([]string{"templates"}, args...))
	err := root.Execute()
	return out.String(), errOut.String(), err
}

const exported = "apiVersion: minerva.dev/v1\nkind: Topic\nmetadata:\n  name: orders\n  project: shop\nspec: {}\n"

func TestCreate_TakesAnExportAndDropsItsProject(t *testing.T) {
	c := &fakeClient{}

	_, errOut, err := run(t, c, exported, "create", "--project", project, "--name", "events", "-f", "-",
		"--param", "app", "--param", "port:integer=8080", "--param", "on:boolean")

	require.NoError(t, err)
	assert.NotContains(t, c.created.GetManifest(), "project")
	assert.Contains(t, c.created.GetManifest(), "name: orders")
	assert.Contains(t, errOut, "metadata.project")
	p := c.created.GetParameters()
	require.Len(t, p, 3)
	assert.Equal(t, manifestv1.ParameterType_PARAMETER_TYPE_STRING, p[0].GetType())
	assert.Nil(t, p[0].DefaultValue)
	assert.Equal(t, "8080", p[1].GetDefaultValue())
	assert.Equal(t, manifestv1.ParameterType_PARAMETER_TYPE_BOOLEAN, p[2].GetType())
}

func TestCreate_RefusesABadParameter(t *testing.T) {
	_, _, err := run(t, &fakeClient{}, exported, "create", "--project", project, "--name", "x", "-f", "-", "--param", "a:float")

	assert.ErrorContains(t, err, "float")
}

func TestAddVersion(t *testing.T) {
	c := &fakeClient{}

	_, _, err := run(t, c, exported, "add-version", "t1", "--project", project, "-f", "-")

	require.NoError(t, err)
	assert.Equal(t, "t1", c.added.GetTemplateId())
}

func TestList_ReadsEveryPage(t *testing.T) {
	out, _, err := run(t, &fakeClient{}, "", "list", "--project", project)

	require.NoError(t, err)
	assert.Contains(t, out, "one")
	assert.Contains(t, out, "two")
}

func TestDelete_NeedsConfirmation(t *testing.T) {
	c := &fakeClient{}

	_, _, err := run(t, c, "", "delete", "t1", "--project", project)
	require.Error(t, err)
	assert.Empty(t, c.removed)

	_, _, err = run(t, c, "", "delete", "t1", "--project", project, "--yes")
	require.NoError(t, err)
	assert.Equal(t, "t1", c.removed)
}

func (f *fakeClient) GetTemplate(_ context.Context, in *manifestv1.GetTemplateRequest, _ ...grpc.CallOption) (*manifestv1.GetTemplateResponse, error) {
	def := "web"
	return &manifestv1.GetTemplateResponse{Template: &manifestv1.Template{Description: f.description}, Version: &manifestv1.TemplateVersion{
		Manifest: "kind: Topic\n", Version: in.GetVersion(),
		Parameters: []*manifestv1.TemplateParameter{{Name: "app", Type: manifestv1.ParameterType_PARAMETER_TYPE_STRING, DefaultValue: &def}},
	}}, nil
}

func TestGet_PrintsTheManifestAloneOnStdout(t *testing.T) {
	out, errOut, err := run(t, &fakeClient{}, "", "get", "t1", "--project", project)

	require.NoError(t, err)
	assert.Equal(t, "kind: Topic\n", out)
	assert.Contains(t, errOut, "parameter app:string=web")
}

func TestPublish_NamesTheVersionAndAsks(t *testing.T) {
	c := &fakeClient{}
	_, _, err := run(t, c, "", "publish", "t1", "--project", project, "--yes")
	require.Error(t, err, "there is no default version")
	assert.Nil(t, c.published)

	_, _, err = run(t, c, "n\n", "publish", "t1", "--project", project, "--version", "2")
	require.Error(t, err)
	assert.Nil(t, c.published)

	out, _, err := run(t, c, "", "publish", "t1", "--project", project, "--version", "2", "--yes")
	require.NoError(t, err)
	assert.Equal(t, int32(2), c.published.GetVersion())
	assert.Equal(t, project, c.published.GetProjectId())
	assert.Contains(t, out, "published version 2")
}

func TestUnpublish(t *testing.T) {
	c := &fakeClient{}

	_, _, err := run(t, c, "", "unpublish", "t1", "--project", project, "--yes")

	require.NoError(t, err)
	assert.Equal(t, "t1", c.unpublished)
}

func TestList_KeepsAMultiLineDescriptionOnOneRow(t *testing.T) {
	c := &fakeClient{description: "Needs a GitHub token.\n\n\tUse a dedicated Project."}

	out, _, err := run(t, c, "", "list", "--project", project)

	require.NoError(t, err)
	assert.Contains(t, out, "Needs a GitHub token. Use a dedicated Project.")
	assert.Len(t, strings.Split(strings.TrimSpace(out), "\n"), 3, "a header and one row per template")
}

func TestGet_PrintsTheDescriptionOnStderr(t *testing.T) {
	c := &fakeClient{description: "Needs a GitHub token.\nUse a dedicated Project."}

	out, errOut, err := run(t, c, "", "get", "t1", "--project", project)

	require.NoError(t, err)
	assert.Contains(t, errOut, "Needs a GitHub token.\nUse a dedicated Project.")
	assert.NotContains(t, out, "GitHub")
}

func TestDescription_CannotWriteTerminalEscapes(t *testing.T) {
	c := &fakeClient{description: "a\x1b[2Jb"}

	out, _, err := run(t, c, "", "list", "--project", project)
	require.NoError(t, err)
	assert.NotContains(t, out, "\x1b")

	_, errOut, err := run(t, c, "", "get", "t1", "--project", project)
	require.NoError(t, err)
	assert.NotContains(t, errOut, "\x1b")
}
