package verify_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"

	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
)

// installation is every service with one ready replica that reaches the
// cluster; each test breaks one thing about application-admin.
type installation struct {
	objects   map[string]runtime.Object
	reachable verify.Reachability
}

func deployment(namespace, name string, replicas int32) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Generation: 2},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
			Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{ServiceAccountName: name}},
		},
		Status: appsv1.DeploymentStatus{ObservedGeneration: 2, Replicas: replicas,
			UpdatedReplicas: replicas, ReadyReplicas: replicas},
	}
}

func readyPod(namespace, app, name string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Labels: map[string]string{"app": app}},
		Status: corev1.PodStatus{Conditions: []corev1.PodCondition{
			{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
	}
}

func healthy() *installation {
	in := &installation{objects: map[string]runtime.Object{}, reachable: verify.Reachability{}}
	for _, s := range verify.Services {
		name := s.ServiceAccount
		in.objects["deploy/"+name] = deployment(s.Namespace, name, 1)
		in.objects["pod/"+name] = readyPod(s.Namespace, name, name+"-a")
		in.reachable[verify.Pod{Namespace: s.Namespace, Name: name + "-a"}] = true
	}
	return in
}

func (in *installation) kube() kubernetes.Interface {
	var objects []runtime.Object
	for _, o := range in.objects {
		objects = append(objects, o)
	}
	return fake.NewClientset(objects...)
}

func (in *installation) app() *appsv1.Deployment {
	return in.objects["deploy/application-admin"].(*appsv1.Deployment)
}

var appPod = verify.Pod{Namespace: "application", Name: "application-admin-a"}

func check(in *installation) error {
	return verify.CheckRecognition(context.Background(), in.kube(),
		func(context.Context) (verify.Reachability, error) { return in.reachable, nil })
}

func TestCheckRecognition_EveryReplicaOfEveryServiceReaches(t *testing.T) {
	if err := check(healthy()); err != nil {
		t.Errorf("CheckRecognition = %v, want nil", err)
	}
}

func TestCheckRecognition_OneShortServiceFails(t *testing.T) {
	tests := map[string]struct {
		breakIt func(*installation)
		want    string
	}{
		"a replica without a series does not know the cluster": {func(in *installation) {
			delete(in.reachable, appPod)
		}, "application-admin-a"},
		"a replica that cannot reach it": {func(in *installation) {
			in.reachable[appPod] = false
		}, "application-admin-a"},
		"one of two replicas": {func(in *installation) {
			two := int32(2)
			d := in.app()
			d.Spec.Replicas = &two
			d.Status = appsv1.DeploymentStatus{ObservedGeneration: 2, Replicas: 2, UpdatedReplicas: 2, ReadyReplicas: 2}
			in.objects["pod/second"] = readyPod("application", "application-admin", "application-admin-b")
		}, "application-admin-b"},
		"an old replica is still there": {func(in *installation) {
			in.app().Status.Replicas = 2
		}, "rollout"},
		"the new template is not rolled out": {func(in *installation) {
			in.app().Status.UpdatedReplicas = 0
		}, "rollout"},
		"the controller has not seen the change": {func(in *installation) {
			in.app().Status.ObservedGeneration = 1
		}, "rollout"},
		"a replica is not ready": {func(in *installation) {
			in.app().Status.ReadyReplicas = 0
		}, "rollout"},
		"scaled to zero": {func(in *installation) {
			zero := int32(0)
			in.app().Spec.Replicas = &zero
			in.app().Status = appsv1.DeploymentStatus{ObservedGeneration: 2}
			delete(in.objects, "pod/application-admin")
		}, "no replica"},
		"not installed": {func(in *installation) {
			delete(in.objects, "deploy/application-admin")
		}, "no Deployment"},
		"the pod list lags behind the status": {func(in *installation) {
			delete(in.objects, "pod/application-admin")
		}, "0 ready Pod(s)"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			in := healthy()
			tt.breakIt(in)

			err := check(in)

			if err == nil {
				t.Fatal("CheckRecognition = nil, want a failure")
			}
			if !strings.Contains(err.Error(), "application/application-admin") || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to name the service and %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "release-admin") {
				t.Errorf("error also blames a healthy service: %v", err)
			}
		})
	}
}

func TestCheckRecognition_ATerminatingPodDoesNotCount(t *testing.T) {
	in := healthy()
	old := readyPod("application", "application-admin", "application-admin-old")
	now := metav1.Now()
	old.DeletionTimestamp, old.Finalizers = &now, []string{"test/hold"}
	in.objects["pod/old"] = old

	if err := check(in); err != nil {
		t.Errorf("CheckRecognition = %v, want nil", err)
	}
}

func TestCheckRecognition_NoMetricsIsAFailure(t *testing.T) {
	in := healthy()

	err := verify.CheckRecognition(context.Background(), in.kube(),
		func(context.Context) (verify.Reachability, error) { return nil, errors.New("prometheus is down") })

	if err == nil || !strings.Contains(err.Error(), "prometheus is down") {
		t.Errorf("CheckRecognition = %v", err)
	}
}

func TestWaitFor_RetriesUntilItPasses(t *testing.T) {
	calls := 0

	err := verify.WaitFor(context.Background(), time.Millisecond, func(context.Context) error {
		calls++
		if calls < 3 {
			return errors.New("not yet")
		}
		return nil
	})

	if err != nil || calls != 3 {
		t.Errorf("err = %v after %d call(s)", err, calls)
	}
}

func TestWaitFor_AtTheDeadlineReportsTheLastFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	err := verify.WaitFor(ctx, time.Millisecond, func(context.Context) error { return errors.New("still short") })

	if err == nil || !strings.Contains(err.Error(), "still short") || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
}

// The services checked must be the ones given the workload clusters' access.
func TestServices_MatchTheReleaseList(t *testing.T) {
	raw, err := os.ReadFile("../../../../deploy/dev/cluster/stack-values/kube-clusters.tsv")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[verify.Service]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		listed[verify.Service{Namespace: fields[1], ServiceAccount: fields[2]}] = true
	}
	if len(listed) != len(verify.Services) {
		t.Fatalf("the tsv lists %d services, verify checks %d", len(listed), len(verify.Services))
	}
	for _, s := range verify.Services {
		if !listed[s] {
			t.Errorf("%+v is not in the tsv", s)
		}
	}
}

// proxied answers the apiserver's Service proxy path to the Platform's
// Prometheus.
func proxied(t *testing.T, status int, body string, gotQuery *string) kubernetes.Interface {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const want = "/api/v1/namespaces/monitoring/services/http:prometheus:9090/proxy/api/v1/query"
		if r.URL.Path != want {
			http.NotFound(w, r)
			return
		}
		*gotQuery = r.URL.Query().Get("query")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestPrometheusReachability_ReadsEachPodsValueThroughTheServiceProxy(t *testing.T) {
	var query string
	kube := proxied(t, http.StatusOK, `{"status":"success","data":{"resultType":"vector","result":[
		{"metric":{"namespace":"application","pod":"a","cluster":"w3"},"value":[1,"1"]},
		{"metric":{"namespace":"build","pod":"b","cluster":"w3"},"value":[1,"0"]}]}}`, &query)

	got, err := verify.PrometheusReachability(kube, "w3")(context.Background())

	if err != nil {
		t.Fatalf("PrometheusReachability: %v", err)
	}
	a, b := verify.Pod{Namespace: "application", Name: "a"}, verify.Pod{Namespace: "build", Name: "b"}
	if len(got) != 2 || !got[a] || got[b] {
		t.Errorf("reachability = %v, want a true and b false", got)
	}
	if query != `minerva_kube_cluster_reachable{cluster="w3"}` {
		t.Errorf("query = %q", query)
	}
}

func TestPrometheusReachability_RefusedOrFailedQueriesAreErrors(t *testing.T) {
	var query string
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"query error": {http.StatusOK, `{"status":"error","error":"bad query"}`},
		"unavailable": {http.StatusServiceUnavailable, `no endpoints`},
		"not json":    {http.StatusOK, `<html>`},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := verify.PrometheusReachability(proxied(t, tc.status, tc.body, &query), "w3")(context.Background()); err == nil {
				t.Error("want an error")
			}
		})
	}
}
