package application_test

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/connecttest"
	"github.com/lon9/minerva/pkg/kubeclient"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/application"
)

func environmentFakeClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	require.NoError(t, corev1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
}

func environmentCRD(id, projectID string) *paasv1beta1.Environment {
	return &paasv1beta1.Environment{
		Name:   "env-" + id,
		Labels: map[string]string{paasv1beta1.LabelProjectID: projectID},
		Spec:   paasv1beta1.EnvironmentSpec{ProjectID: projectID, EnvironmentID: id},
	}
}

func TestEnvironmentDeleter_DeletesTheEnvironmentCRD(t *testing.T) {
	// Arrange
	c := environmentFakeClient(t, environmentCRD("e1", "p1"))
	d := application.NewEnvironmentDeleter(c)

	// Act
	err := d.DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert
	require.NoError(t, err)
	err = c.Get(context.Background(), types.NamespacedName{Name: "env-e1"}, &paasv1beta1.Environment{})
	require.True(t, apierrors.IsNotFound(err))
}

func TestEnvironmentDeleter_IsIdempotentWhenCRDIsAbsent(t *testing.T) {
	d := application.NewEnvironmentDeleter(environmentFakeClient(t))

	require.NoError(t, d.DeleteEnvironment(context.Background(), "p1", "e1"))
}

func TestEnvironmentDeleter_RefusesAnotherProjectsEnvironment(t *testing.T) {
	c := environmentFakeClient(t, environmentCRD("e1", "someone-else"))
	d := application.NewEnvironmentDeleter(c)

	err := d.DeleteEnvironment(context.Background(), "p1", "e1")

	require.ErrorIs(t, err, application.ErrEnvironmentProjectMismatch)
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: "env-e1"}, &paasv1beta1.Environment{}))
}

func TestEnvironmentDeleter_RejectsEmptyIDs(t *testing.T) {
	d := application.NewEnvironmentDeleter(environmentFakeClient(t))

	require.ErrorIs(t, d.DeleteEnvironment(context.Background(), "", "e1"), application.ErrInvalidArgument)
	require.ErrorIs(t, d.DeleteEnvironment(context.Background(), "p1", ""), application.ErrInvalidArgument)
}

func TestEnvironmentDeleter_DeletesTheWebhookSecretsOfItsApplications(t *testing.T) {
	// Arrange
	secrets := &fakeWebhookSecrets{}
	c := environmentFakeClient(t, environmentCRD("e1", "p1"), applicationIn("e1", "p1", "app-aaaaaaaaaa"), applicationIn("e1", "p1", "app-bbbbbbbbbb"), applicationIn("e2", "p1", "app-cccccccccc"))
	d := application.NewEnvironmentDeleter(c, application.WithEnvironmentWebhookSecrets(secrets))

	// Act
	err := d.DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert: only e1's Applications, not e2's.
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"app-aaaaaaaaaa", "app-bbbbbbbbbb"}, secrets.deleted)
}

func TestEnvironmentDeleter_KeepsTheCRDAndFailsWhenASecretCannotBeDeleted(t *testing.T) {
	// Arrange: the secret lives outside the Namespace, so once the CRD is gone
	// nothing could find it again; the failure must be retried while the
	// Applications are still listable.
	secrets := &fakeWebhookSecrets{err: errors.New("apiserver down")}
	c := environmentFakeClient(t, environmentCRD("e1", "p1"), applicationIn("e1", "p1", "app-aaaaaaaaaa"))
	d := application.NewEnvironmentDeleter(c, application.WithEnvironmentWebhookSecrets(secrets))

	// Act
	err := d.DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert
	require.Error(t, err)
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: "env-e1"}, &paasv1beta1.Environment{}))
}

type fakeFunctionQuota struct{ calls []quotaCall }

func (f *fakeFunctionQuota) ReserveFunctions(_ context.Context, projectID string, delta int) error {
	f.calls = append(f.calls, quotaCall{projectID, delta})
	return nil
}

func functionIn(envID, name string) *paasv1beta1.Function {
	return &paasv1beta1.Function{Name: name, Namespace: paasv1beta1.NamespaceName(envID)}
}

func TestEnvironmentDeleter_ReturnsTheFunctionQuotaOfItsFunctions(t *testing.T) {
	// Arrange
	quota := &fakeFunctionQuota{}
	c := environmentFakeClient(t, environmentCRD("e1", "p1"), functionIn("e1", "fn-aaaaaaaaaa"), functionIn("e1", "fn-bbbbbbbbbb"), functionIn("e2", "fn-cccccccccc"))
	d := application.NewEnvironmentDeleter(c, application.WithEnvironmentFunctionQuota(quota))

	// Act
	err := d.DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert: only e1's two Functions are returned, in one call.
	require.NoError(t, err)
	require.Equal(t, []quotaCall{{"p1", -2}}, quota.calls)
}

func TestEnvironmentDeleter_DoesNotReturnFunctionQuotaTwiceForAnEnvironmentAlreadyBeingDeleted(t *testing.T) {
	// Arrange
	quota := &fakeFunctionQuota{}
	env := environmentCRD("e1", "p1")
	now := metav1.Now()
	env.DeletionTimestamp = &now
	env.Finalizers = []string{"paas.dev/test"}
	c := environmentFakeClient(t, env, functionIn("e1", "fn-aaaaaaaaaa"))
	d := application.NewEnvironmentDeleter(c, application.WithEnvironmentFunctionQuota(quota))

	// Act
	err := d.DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert
	require.NoError(t, err)
	require.Empty(t, quota.calls)
}

func databaseIn(envID, name string, protected bool) *paasv1beta1.Database {
	return &paasv1beta1.Database{
		Name: name, Namespace: paasv1beta1.NamespaceName(envID),
		Spec: paasv1beta1.DatabaseSpec{Name: name, DeletionProtection: protected},
	}
}

func TestEnvironmentDeleter_RefusesWhileAProtectedDatabaseRemains(t *testing.T) {
	// Arrange
	c := environmentFakeClient(t, environmentCRD("e1", "p1"), databaseIn("e1", "db-protected", true), databaseIn("e1", "db-open", false))
	d := application.NewEnvironmentDeleter(c)

	// Act
	err := d.DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert
	require.ErrorIs(t, err, application.ErrEnvironmentHasProtectedDatabase)
	require.Contains(t, err.Error(), "db-protected")
	require.NotContains(t, err.Error(), "db-open")
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: "env-e1"}, &paasv1beta1.Environment{}))
}

func TestEnvironmentDeleter_DeletesWhenNoDatabaseIsProtected(t *testing.T) {
	c := environmentFakeClient(t, environmentCRD("e1", "p1"), databaseIn("e1", "db-open", false), databaseIn("e2", "db-other", true))
	d := application.NewEnvironmentDeleter(c)

	require.NoError(t, d.DeleteEnvironment(context.Background(), "p1", "e1"))

	err := c.Get(context.Background(), types.NamespacedName{Name: "env-e1"}, &paasv1beta1.Environment{})
	require.True(t, apierrors.IsNotFound(err))
}

func TestEnvironmentDeleter_DoesNotDeleteWhenDatabasesCannotBeListed(t *testing.T) {
	// Arrange: fail closed, an unreadable protection state is not "unprotected".
	c := interceptedClient(t, interceptor.Funcs{
		List: func(ctx context.Context, cl client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if _, ok := list.(*paasv1beta1.DatabaseList); ok {
				return errors.New("forbidden")
			}
			return cl.List(ctx, list, opts...)
		},
	}, environmentCRD("e1", "p1"))
	d := application.NewEnvironmentDeleter(c)

	// Act
	err := d.DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert
	require.Error(t, err)
	require.NotErrorIs(t, err, application.ErrEnvironmentHasProtectedDatabase)
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: "env-e1"}, &paasv1beta1.Environment{}))
}

// onEnvironmentDeleted calls the operator RPC with a real deleter over clusters. The request's
// placement lookup is denied, as it is for a Project that never enabled Application, so only the
// cluster Project Service names can be what routes the delete (IMP-08, CF-33).
func onEnvironmentDeleted(t *testing.T, clusters fakeClusters, clusterID string) error {
	t.Helper()
	d := application.NewEnvironmentDeleter(kubeclient.NewRouted(clusters))
	s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, application.WithEnvironmentDeleter(d))
	denied := kubeclient.WithClusterLookup(context.Background(), func(context.Context) (string, error) {
		return "", errors.New("permission denied: project.environments.read")
	})
	_, err := s.OnEnvironmentDeleted(connecttest.WithRequest(t, denied, trustedRequest(&serviceoperatorv1.OnEnvironmentDeletedRequest{
		ProjectId: "p1", EnvironmentId: "e1", ClusterId: clusterID,
	})))
	return err
}

// unreachableClient fails every read the way a stopped cluster does.
func unreachableClient(t *testing.T) client.Client {
	t.Helper()
	return interceptedClient(t, interceptor.Funcs{
		Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
			return &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}
		},
	})
}

func TestServiceOperatorServer_OnEnvironmentDeleted_AsksOnlyTheProjectsCluster(t *testing.T) {
	// Arrange: cluster a, which does not hold the Project, is down
	b := environmentFakeClient(t, environmentCRD("e1", "p1"))

	// Act
	err := onEnvironmentDeleted(t, fakeClusters{"a": unreachableClient(t), "b": b}, "b")

	// Assert
	require.NoError(t, err)
	require.True(t, apierrors.IsNotFound(b.Get(context.Background(), types.NamespacedName{Name: "env-e1"}, &paasv1beta1.Environment{})))
}

func TestServiceOperatorServer_OnEnvironmentDeleted_AnEnvironmentWithoutACRDIsAlreadyDeleted(t *testing.T) {
	err := onEnvironmentDeleted(t, fakeClusters{"a": unreachableClient(t), "b": environmentFakeClient(t)}, "b")

	require.NoError(t, err)
}

func TestServiceOperatorServer_OnEnvironmentDeleted_IsUnavailableWhileTheProjectsClusterIsDown(t *testing.T) {
	err := onEnvironmentDeleted(t, fakeClusters{"a": environmentFakeClient(t), "b": unreachableClient(t)}, "b")

	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
}

func TestServiceOperatorServer_OnEnvironmentDeleted_FailsForAClusterItDoesNotKnow(t *testing.T) {
	err := onEnvironmentDeleted(t, fakeClusters{"a": environmentFakeClient(t)}, "gone")

	require.Error(t, err)
}

func TestServiceOperatorServer_OnEnvironmentDeleted_RequiresTheCluster(t *testing.T) {
	err := onEnvironmentDeleted(t, fakeClusters{"a": environmentFakeClient(t)}, "")

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

// The same through a real client of a cluster whose apiserver does not answer: what
// controller-runtime returns, discovery included, has to stay recognisable as unreachable.
func TestServiceOperatorServer_OnEnvironmentDeleted_IsUnavailableForARealClientOfAStoppedCluster(t *testing.T) {
	// Arrange: nothing listens on the port
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := listener.Addr().String()
	require.NoError(t, listener.Close())
	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	require.NoError(t, os.WriteFile(kubeconfig, []byte("apiVersion: v1\nkind: Config\ncurrent-context: c\n"+
		"clusters:\n- name: c\n  cluster:\n    server: https://"+address+"\n"+
		"contexts:\n- name: c\n  context:\n    cluster: c\n    user: u\n"+
		"users:\n- name: u\n  user:\n    token: t\n"), 0o600))
	routed := kubeclient.NewRouted(kubeclient.NewRegistry(map[string]string{"b": kubeconfig}))
	s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{},
		application.WithEnvironmentDeleter(application.NewEnvironmentDeleter(routed)))

	// Act
	_, err = s.OnEnvironmentDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnEnvironmentDeletedRequest{
		ProjectId: "p1", EnvironmentId: "e1", ClusterId: "b",
	})))

	// Assert
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err), "err = %v", err)
}
