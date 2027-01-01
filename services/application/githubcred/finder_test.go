package githubcred

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

type fakeClusters map[string]client.Client

func (f fakeClusters) ClusterIDs() []string {
	ids := make([]string, 0, len(f))
	for id := range f {
		ids = append(ids, id)
	}
	return ids
}

func (f fakeClusters) Client(id string) (client.Client, error) {
	if c := f[id]; c != nil {
		return c, nil
	}
	return nil, errors.New("cluster down")
}

func credential(name string, installation, repository string) *paasv1beta1.GitCredential {
	return &paasv1beta1.GitCredential{
		Name: name, Namespace: "env-" + name, Labels: map[string]string{
			paasv1beta1.LabelGitHubInstallationID: installation, paasv1beta1.LabelGitHubRepositoryID: repository,
		},
		Spec: paasv1beta1.GitCredentialSpec{Type: paasv1beta1.GitCredentialGitHubApp, Host: "github.com"},
	}
}

func clusterWith(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
}

func TestFinder_byInstallationSearchesEveryCluster(t *testing.T) {
	f := NewFinder(fakeClusters{
		"a": clusterWith(t, credential("gcr-1", "7", "1"), credential("gcr-2", "8", "1")),
		"b": clusterWith(t, credential("gcr-3", "7", "2")),
	})

	got, err := f.ByInstallation(context.Background(), 7)

	require.NoError(t, err)
	names := map[string]string{}
	for _, c := range got {
		names[c.Credential.Name] = c.ClusterID
	}
	require.Equal(t, map[string]string{"gcr-1": "a", "gcr-3": "b"}, names)
}

func TestFinder_byRepositoryNarrowsToOneRepository(t *testing.T) {
	f := NewFinder(fakeClusters{"a": clusterWith(t, credential("gcr-1", "7", "1"), credential("gcr-2", "7", "2"))})

	got, err := f.ByRepository(context.Background(), 7, 2)

	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "gcr-2", got[0].Credential.Name)
}

func TestFinder_failsWhenAClusterCannotBeAsked(t *testing.T) {
	f := NewFinder(fakeClusters{"a": clusterWith(t), "down": nil})

	_, err := f.ByInstallation(context.Background(), 7)

	require.Error(t, err)
}
