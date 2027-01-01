package templates_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
)

type fakeAdmin struct {
	manifestv1.UnimplementedManifestPlatformAdminServiceServer
	created *manifestv1.CreateCommonTemplateRequest
	removed string
}

func (f *fakeAdmin) ListCommonTemplates(_ context.Context, r *manifestv1.ListCommonTemplatesRequest) (*manifestv1.ListCommonTemplatesResponse, error) {
	if r.GetPageToken() == "" {
		return &manifestv1.ListCommonTemplatesResponse{Templates: []*manifestv1.Template{{TemplateId: "t1", Name: "one"}}, NextPageToken: "n"}, nil
	}
	return &manifestv1.ListCommonTemplatesResponse{Templates: []*manifestv1.Template{{TemplateId: "t2", Name: "two", Description: "needs a token\n\x1b[2Jand a Project"}}}, nil
}

func (f *fakeAdmin) CreateCommonTemplate(_ context.Context, r *manifestv1.CreateCommonTemplateRequest) (*manifestv1.Template, error) {
	f.created = r
	return &manifestv1.Template{TemplateId: "t1", Name: r.GetName()}, nil
}

func (f *fakeAdmin) DeleteCommonTemplate(_ context.Context, r *manifestv1.DeleteCommonTemplateRequest) (*manifestv1.DeleteCommonTemplateResponse, error) {
	f.removed = r.GetTemplateId()
	return &manifestv1.DeleteCommonTemplateResponse{}, nil
}

func TestList_ReadsEveryPage(t *testing.T) {
	f, out := newTestFactory(t, &fakeAdmin{})

	require.NoError(t, execCommand(t, f, out, "templates", "list"))

	assert.Contains(t, out.String(), "one")
	assert.Contains(t, out.String(), "two")
	assert.Contains(t, out.String(), "needs a token [2Jand a Project")
	assert.NotContains(t, out.String(), "\x1b")
}

func TestCreate_NeedsAConfirmation(t *testing.T) {
	admin := &fakeAdmin{}
	f, out := newTestFactory(t, admin)
	file := filepath.Join(t.TempDir(), "web.yaml")
	require.NoError(t, os.WriteFile(file, []byte("apiVersion: minerva.dev/v1\nkind: Topic\nmetadata:\n  name: ${name}\nspec: {}\n"), 0o600))
	args := []string{"templates", "create", "--name", "events", "-f", file, "--param", "name=orders"}

	require.Error(t, execCommand(t, f, out, args...), "not a terminal and no --yes")
	assert.Nil(t, admin.created)

	require.NoError(t, execCommand(t, f, out, append(args, "--yes")...))
	assert.Equal(t, "events", admin.created.GetName())
	assert.True(t, strings.Contains(admin.created.GetManifest(), "${name}"))
	assert.Equal(t, "orders", admin.created.GetParameters()[0].GetDefaultValue())
}

func TestDelete(t *testing.T) {
	admin := &fakeAdmin{}
	f, out := newTestFactory(t, admin)

	require.NoError(t, execCommand(t, f, out, "templates", "delete", "t1", "--yes"))

	assert.Equal(t, "t1", admin.removed)
}
