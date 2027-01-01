package quotareport_test

import (
	"context"
	"errors"
	"sort"
	"testing"

	"google.golang.org/grpc"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/quotareport"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type fakeClient struct {
	got *projectv1.ReconcileQuotaRequest
	err error
}

func (f *fakeClient) ReconcileQuota(_ context.Context, in *projectv1.ReconcileQuotaRequest, _ ...grpc.CallOption) (*projectv1.ReconcileQuotaResponse, error) {
	f.got = in
	return &projectv1.ReconcileQuotaResponse{Drifted: 1}, f.err
}

func counts(req *projectv1.ReconcileQuotaRequest) map[string]int32 {
	out := map[string]int32{}
	for _, c := range req.GetCounts() {
		out[c.GetProjectId()] = c.GetCount()
	}
	return out
}

func TestReporter_OnceSumsEveryClusterAndReportsTheKind(t *testing.T) {
	// Arrange: p1 has resources on both clusters (e.g. mid-move), p2 on one.
	perCluster := map[string]map[string]int{"us": {"p1": 2, "p2": 1}, "eu": {"p1": 1}}
	c := &fakeClient{}
	r := &quotareport.Reporter{Kind: "function", ClusterIDs: kubeclient.StaticClusters("us", "eu"), Client: c,
		Count: func(ctx context.Context) (map[string]int, error) {
			id, _ := kubeclient.ClusterFromContext(ctx)
			return perCluster[id], nil
		}}

	// Act
	resp, err := r.Once(context.Background())

	// Assert
	if err != nil || resp.GetDrifted() != 1 {
		t.Fatalf("Once = %v, %v", resp, err)
	}
	if c.got.GetKind() != "function" || counts(c.got)["p1"] != 3 || counts(c.got)["p2"] != 1 || len(c.got.GetCounts()) != 2 {
		t.Fatalf("reported %v (kind %q)", c.got, c.got.GetKind())
	}
}

func TestReporter_OnceDoesNotReportWhenAnyClusterCannotBeRead(t *testing.T) {
	// Arrange: a partial count would shrink the unreadable cluster's Projects to zero.
	c := &fakeClient{}
	r := &quotareport.Reporter{Kind: "application", ClusterIDs: kubeclient.StaticClusters("us", "eu"), Client: c,
		Count: func(ctx context.Context) (map[string]int, error) {
			if id, _ := kubeclient.ClusterFromContext(ctx); id == "eu" {
				return nil, errors.New("apiserver down")
			}
			return map[string]int{"p1": 1}, nil
		}}

	// Act
	_, err := r.Once(context.Background())

	// Assert
	if err == nil {
		t.Fatal("Once succeeded despite an unreadable cluster")
	}
	if c.got != nil {
		t.Fatalf("reported %v, want nothing", c.got)
	}
}

func TestReporter_OnceWithoutClustersCountsTheDefaultCluster(t *testing.T) {
	c := &fakeClient{}
	r := &quotareport.Reporter{Kind: "database", Client: c,
		Count: func(context.Context) (map[string]int, error) { return map[string]int{"p1": 2, "p0": 0}, nil }}

	if _, err := r.Once(context.Background()); err != nil {
		t.Fatalf("Once: %v", err)
	}

	if got := counts(c.got); len(got) != 1 || got["p1"] != 2 {
		t.Fatalf("reported %v, want only p1=2 (zero counts are omitted)", got)
	}
}

func TestCountByProject_CountsPerProjectLabelAndSkipsUnlabelled(t *testing.T) {
	// Arrange
	scheme := runtime.NewScheme()
	if err := paasv1beta1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	app := func(name, project string) *paasv1beta1.Application {
		a := &paasv1beta1.Application{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "env-x"}}
		if project != "" {
			a.Labels = map[string]string{paasv1beta1.LabelProjectID: project}
		}
		return a
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app("a", "p1"), app("b", "p1"), app("c", "p2"), app("d", "")).Build()

	// Act
	got, err := quotareport.CountByProject(context.Background(), c, &paasv1beta1.ApplicationList{})

	// Assert
	if err != nil {
		t.Fatalf("CountByProject: %v", err)
	}
	keys := make([]string, 0, len(got))
	for k := range got {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) != 2 || got["p1"] != 2 || got["p2"] != 1 {
		t.Fatalf("counts = %v", got)
	}
}

func TestReporter_OnceCountsAClusterAddedAfterTheReporterWasBuilt(t *testing.T) {
	// Arrange: the cluster list changes between two reports.
	perCluster := map[string]map[string]int{"us": {"p1": 1}, "eu": {"p1": 2}}
	ids := []string{"us"}
	c := &fakeClient{}
	r := &quotareport.Reporter{Kind: "function", ClusterIDs: func() []string { return ids }, Client: c,
		Count: func(ctx context.Context) (map[string]int, error) {
			id, _ := kubeclient.ClusterFromContext(ctx)
			return perCluster[id], nil
		}}
	if _, err := r.Once(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Act
	ids = []string{"us", "eu"}
	_, err := r.Once(context.Background())

	// Assert
	if err != nil || counts(c.got)["p1"] != 3 {
		t.Fatalf("second report = %v, %v; want p1 summed over both clusters", counts(c.got), err)
	}
}
