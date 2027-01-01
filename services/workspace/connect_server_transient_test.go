package workspace_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/assert"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
	"github.com/lon9/minerva/services/workspace"
)

// A read that failed because the Kubernetes API server is struggling is worth
// repeating; a write is left as it was, since it may have taken effect.
func TestKubernetesStallIsUnavailableOnReadsOnly(t *testing.T) {
	stall := apierrors.NewServerTimeout(schema.GroupResource{Resource: "workspaces"}, "get", 1)
	kube := fake.NewClientBuilder().WithScheme(newScheme(t)).WithObjects(readyEnvironment()).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if _, ok := obj.(*paasv1beta1.Workspace); ok {
					return fmt.Errorf("get: %w", stall)
				}
				return c.Get(ctx, key, obj, opts...)
			},
			List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
				return stall
			},
		}).Build()
	svc := workspace.NewService(kube, directory{}, &fakeExecutor{}, workspace.WithImages(workspace.Images{Platform: []string{testImage}}))
	s := workspace.NewServer(svc, authztest.NewAllowAllPermissionChecker())
	ctx := context.Background()
	p, e := testProject, testEnvID
	cases := map[string]struct {
		want connect.Code
		call func() error
	}{
		"GetWorkspace": {connect.CodeUnavailable, func() error {
			_, err := s.GetWorkspace(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.GetWorkspaceRequest{ProjectId: p, EnvironmentId: e, WorkspaceId: wsID(1)})))
			return err
		}},
		"ListWorkspaces": {connect.CodeUnavailable, func() error {
			_, err := s.ListWorkspaces(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.ListWorkspacesRequest{ProjectId: p, EnvironmentId: e})))
			return err
		}},
		"DeleteWorkspace": {connect.CodeInternal, func() error {
			_, err := s.DeleteWorkspace(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.DeleteWorkspaceRequest{ProjectId: p, EnvironmentId: e, WorkspaceId: wsID(1)})))
			return err
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := tc.call()

			assert.Equal(t, tc.want, connect.CodeOf(err), "%v", errors.Unwrap(err))
		})
	}
}
