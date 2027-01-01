package webhook

import (
	"context"
	"errors"
	"testing"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
)

const secretNamespace = "paas-system"

func newFakeKube(t *testing.T, objs ...paasv1beta1.Application) *fake.ClientBuilder {
	t.Helper()
	scheme, err := kubeclient.NewScheme()
	if err != nil {
		t.Fatal(err)
	}
	// The real API server supports a metadata.name field selector natively; the
	// fake client needs the index declared.
	b := fake.NewClientBuilder().WithScheme(scheme).WithIndex(&paasv1beta1.Application{}, "metadata.name",
		func(o client.Object) []string { return []string{o.GetName()} })
	for i := range objs {
		b = b.WithObjects(&objs[i])
	}
	return b
}

func TestSecretStoreRotateThenRead(t *testing.T) {
	store := NewSecretStore(newFakeKube(t).Build(), secretNamespace)
	ctx := context.Background()

	if _, err := store.WebhookSecret(ctx, testAppID); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("before rotate: error = %v, want ErrSecretNotFound", err)
	}
	first, err := store.Rotate(ctx, testAppID)
	if err != nil {
		t.Fatalf("Rotate() error = %v", err)
	}
	got, err := store.WebhookSecret(ctx, testAppID)
	if err != nil || string(got) != first {
		t.Fatalf("WebhookSecret() = %q, %v; want %q", got, err, first)
	}
	second, err := store.Rotate(ctx, testAppID)
	if err != nil {
		t.Fatalf("second Rotate() error = %v", err)
	}

	if second == first {
		t.Error("rotation returned the same secret")
	}
	if len(second) < 32 {
		t.Errorf("secret length = %d, want >= 32", len(second))
	}
	if got, _ := store.WebhookSecret(ctx, testAppID); string(got) != second {
		t.Error("old secret still accepted after rotation")
	}
}

func TestSecretStoreDelete(t *testing.T) {
	store := NewSecretStore(newFakeKube(t).Build(), secretNamespace)
	ctx := context.Background()
	if _, err := store.Rotate(ctx, testAppID); err != nil {
		t.Fatal(err)
	}

	if err := store.Delete(ctx, testAppID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if err := store.Delete(ctx, testAppID); err != nil {
		t.Errorf("deleting twice must be idempotent, got %v", err)
	}
	if _, err := store.WebhookSecret(ctx, testAppID); !errors.Is(err, ErrSecretNotFound) {
		t.Errorf("after delete: error = %v, want ErrSecretNotFound", err)
	}
}

type fakeClusters struct {
	clients map[string]client.Client
	errs    map[string]error
	asked   *[]string
}

func (f fakeClusters) Client(id string) (client.Client, error) {
	if f.asked != nil {
		*f.asked = append(*f.asked, id)
	}
	if err := f.errs[id]; err != nil {
		return nil, err
	}
	c, ok := f.clients[id]
	if !ok {
		return nil, kubeclient.ErrUnknownCluster
	}
	return c, nil
}

func appIn(name, ns string) paasv1beta1.Application {
	return paasv1beta1.Application{Name: name, Namespace: ns}
}

// CF-22: the endpoint is unauthenticated, so a request must cost at most one
// lookup in the one cluster its URL names.
func TestClusterApplicationsAsksOnlyTheClusterOfTheURL(t *testing.T) {
	asked := []string{}
	clusters := fakeClusters{asked: &asked, clients: map[string]client.Client{
		"us": newFakeKube(t).Build(),
		"eu": newFakeKube(t, appIn(testAppID, "env-x"), appIn("app-other", "env-y")).Build(),
	}}

	got, err := NewClusterApplications(clusters).FindApplication(context.Background(), "eu", testAppID)

	if err != nil || got.Name != testAppID || got.Namespace != "env-x" {
		t.Fatalf("got %v, %v; want the Application of env-x", got, err)
	}
	if len(asked) != 1 || asked[0] != "eu" {
		t.Errorf("clusters asked = %v, want [eu]", asked)
	}
}

func TestClusterApplicationsReportsNotFoundForAnUnknownApplicationOrCluster(t *testing.T) {
	clusters := fakeClusters{clients: map[string]client.Client{"eu": newFakeKube(t).Build()}}

	for _, clusterID := range []string{"eu", "nowhere"} {
		_, err := NewClusterApplications(clusters).FindApplication(context.Background(), clusterID, testAppID)

		if !errors.Is(err, ErrApplicationNotFound) {
			t.Errorf("cluster %s: error = %v, want ErrApplicationNotFound", clusterID, err)
		}
	}
}

func TestClusterApplicationsKeepsAnUnreachableClusterApartFromNotFound(t *testing.T) {
	clusters := fakeClusters{errs: map[string]error{"eu": errors.New("bad kubeconfig")}}

	_, err := NewClusterApplications(clusters).FindApplication(context.Background(), "eu", testAppID)

	if err == nil || errors.Is(err, ErrApplicationNotFound) {
		t.Errorf("error = %v, want a non-NotFound failure", err)
	}
}

// hangingClient never answers a List until its context ends, like a cluster
// whose API server accepts the connection and then stalls.
type hangingClient struct{ client.Client }

func (hangingClient) List(ctx context.Context, _ client.ObjectList, _ ...client.ListOption) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestClusterApplicationsBoundsAHungCluster(t *testing.T) {
	finder := NewClusterApplications(fakeClusters{clients: map[string]client.Client{"hung": hangingClient{}}})
	finder.clusterTimeout = 50 * time.Millisecond

	done := make(chan error, 1)
	go func() {
		_, err := finder.FindApplication(context.Background(), "hung", testAppID)
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil || errors.Is(err, ErrApplicationNotFound) {
			t.Errorf("error = %v, want a non-NotFound failure", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("FindApplication did not return: the hung cluster was not bounded")
	}
}
