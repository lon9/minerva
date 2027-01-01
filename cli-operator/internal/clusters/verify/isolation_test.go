package verify_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	nodev1 "k8s.io/api/node/v1"
	extensionsfake "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/fake"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
	"github.com/lon9/minerva/pkg/clusterprobe"
)

const (
	probeImage    = "registry.example.com/minerva/cluster-verify-probe:1.0"
	platformCAPEM = "-----BEGIN CERTIFICATE-----\nplatform\n-----END CERTIFICATE-----\n"
)

// tenantCluster plays the parts of a workload cluster that the isolation check
// leans on: the orchestrator, which makes a Namespace for an Environment, and
// the kubelet with the CNI, which run the Pods.
type tenantCluster struct {
	// separateStorage is what the cluster config file says of the Platform.
	separateStorage bool
	kube            *fake.Clientset
	resources       client.Client

	// open answers whether a probe's destination is reached. The default is a
	// cluster that enforces its policies: only what should be open.
	open func(p clusterprobe.Probe) bool
	// never leaves Environments without the Ready condition.
	never bool
	// stuck keeps a deleted Environment's Namespace.
	stuck bool
	// waiting keeps Pods from starting, with this reason.
	waiting string
	// dropResult leaves the named result out of what the client Pod reports.
	dropResult string
	// onClient runs when the client Pod is created.
	onClient func()

	// clients are the client Pods and what each was asked to try, in the order
	// they were created.
	clients []clientRun
	pods    []corev1.Pod

	// build and application set the status that the build-controller and the
	// orchestrator would give. By default both succeed.
	build       func(*paasv1beta1.Build)
	application func(*paasv1beta1.Application)
	// applicationPod is the status of the Application's Pod, if it has one.
	applicationPod *corev1.PodStatus
	// keepDeployment keeps a deleted Application's Deployment.
	keepDeployment bool

	builds       []*paasv1beta1.Build
	releases     []*paasv1beta1.Release
	applications []*paasv1beta1.Application
	deleted      []string
}

type clientRun struct {
	pod    corev1.Pod
	probes []clusterprobe.Probe
}

func newTenantCluster(t *testing.T, existing ...client.Object) *tenantCluster {
	t.Helper()
	c := &tenantCluster{open: func(p clusterprobe.Probe) bool { return p.Expect == clusterprobe.ExpectOpen }}
	c.kube = fake.NewClientset(
		&nodev1.RuntimeClass{ObjectMeta: metav1.ObjectMeta{Name: "gvisor"}, Handler: "runsc"},
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "kubernetes"},
			Spec: corev1.ServiceSpec{ClusterIP: "10.96.0.1", Ports: []corev1.ServicePort{{Port: 443}}}},
		&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-1"}, Status: corev1.NodeStatus{
			Addresses: []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: "192.168.0.11"}}}},
	)
	for _, namespace := range []string{"paas-system", "build", "database", "function"} {
		if err := c.kube.Tracker().Add(&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "platform-ca"},
			Data:       map[string]string{"ca.crt": platformCAPEM}}); err != nil {
			t.Fatal(err)
		}
	}
	c.kube.PrependReactor("create", "pods", c.runPod)
	issueTokens(c.kube, clusterToken, nil)

	scheme := runtime.NewScheme()
	if err := paasv1beta1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c.resources = ctrlfake.NewClientBuilder().WithScheme(scheme).WithObjects(existing...).
		WithStatusSubresource(&paasv1beta1.Environment{}, &paasv1beta1.Build{}, &paasv1beta1.Application{}).
		WithInterceptorFuncs(interceptor.Funcs{Create: c.create, Delete: c.delete}).
		Build()
	return c
}

func (c *tenantCluster) create(ctx context.Context, w client.WithWatch, obj client.Object,
	opts ...client.CreateOption) error {
	switch o := obj.(type) {
	case *paasv1beta1.Build:
		return c.createBuild(ctx, w, o, opts...)
	case *paasv1beta1.Release:
		c.releases = append(c.releases, o.DeepCopy())
	case *paasv1beta1.Application:
		return c.createApplication(ctx, w, o, opts...)
	}
	return c.createEnvironment(ctx, w, obj, opts...)
}

func (c *tenantCluster) delete(ctx context.Context, w client.WithWatch, obj client.Object,
	opts ...client.DeleteOption) error {
	if app, ok := obj.(*paasv1beta1.Application); ok {
		return c.deleteApplication(ctx, w, app, opts...)
	}
	return c.deleteEnvironment(ctx, w, obj, opts...)
}

func (c *tenantCluster) createEnvironment(ctx context.Context, w client.WithWatch, obj client.Object,
	opts ...client.CreateOption) error {
	env, ok := obj.(*paasv1beta1.Environment)
	if !ok || c.never {
		return w.Create(ctx, obj, opts...)
	}
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: paasv1beta1.NamespaceName(env.Spec.EnvironmentID)}}
	if err := c.kube.Tracker().Add(namespace); err != nil {
		return err
	}
	if err := w.Create(ctx, obj, opts...); err != nil {
		return err
	}
	env.Status.Conditions = []metav1.Condition{{Type: paasv1beta1.ConditionNamespaceReady, Status: metav1.ConditionTrue,
		Reason: "Bootstrapped", LastTransitionTime: metav1.Now()}}
	return w.SubResource("status").Update(ctx, env)
}

func (c *tenantCluster) deleteEnvironment(ctx context.Context, w client.WithWatch, obj client.Object,
	opts ...client.DeleteOption) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The caller may name the object only.
	var env paasv1beta1.Environment
	if err := w.Get(ctx, client.ObjectKeyFromObject(obj), &env); err != nil {
		return err
	}
	if !c.stuck {
		err := c.kube.Tracker().Delete(corev1.SchemeGroupVersion.WithResource("namespaces"), "",
			paasv1beta1.NamespaceName(env.Spec.EnvironmentID))
		if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return w.Delete(ctx, obj, opts...)
}

func (c *tenantCluster) runPod(action k8stesting.Action) (bool, runtime.Object, error) {
	pod := action.(k8stesting.CreateAction).GetObject().(*corev1.Pod).DeepCopy()
	pod.Namespace = action.GetNamespace()
	c.pods = append(c.pods, *pod.DeepCopy())
	store := func() (bool, runtime.Object, error) {
		return true, pod, c.kube.Tracker().Create(action.GetResource(), pod, pod.Namespace)
	}
	switch {
	case c.waiting != "":
		pod.Status = corev1.PodStatus{Phase: corev1.PodPending, ContainerStatuses: []corev1.ContainerStatus{{
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: c.waiting}}}}}
		return store()
	case pod.Spec.Containers[0].Args[0] == "serve":
		pod.Status = corev1.PodStatus{Phase: corev1.PodRunning, PodIP: fmt.Sprintf("10.244.0.%d", len(c.pods)),
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}
		return store()
	}
	if c.onClient != nil {
		c.onClient()
	}
	message, err := c.answer(pod)
	if err != nil {
		return true, nil, err
	}
	pod.Status = corev1.PodStatus{Phase: corev1.PodSucceeded, ContainerStatuses: []corev1.ContainerStatus{{
		State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Message: message}}}}}
	return store()
}

// answer is the client Pod's termination message.
func (c *tenantCluster) answer(pod *corev1.Pod) (string, error) {
	var raw string
	for _, e := range pod.Spec.Containers[0].Env {
		if e.Name == clusterprobe.EnvProbes {
			raw = e.Value
		}
	}
	probes, err := clusterprobe.DecodeProbes(raw)
	if err != nil {
		return "", err
	}
	c.clients = append(c.clients, clientRun{pod: *pod.DeepCopy(), probes: probes})
	var results []clusterprobe.Result
	for _, p := range probes {
		if p.Name == c.dropResult {
			continue
		}
		open, got := c.open(p), "closed: i/o timeout"
		if open {
			got = "open"
		}
		results = append(results, clusterprobe.Result{Name: p.Name, Pass: open == (p.Expect == clusterprobe.ExpectOpen), Got: got})
	}
	message, err := clusterprobe.EncodeResults(results)
	return string(message), err
}

// run verifies the cluster as the joined w3. Only the checks up to the issuer
// are given what they need; the isolation check does not depend on the others.
func (c *tenantCluster) run(ctx context.Context, opts verify.Options) verify.Result {
	d := deps(healthy(), w3Joined)
	d.Target = func() (verify.Target, error) {
		return verify.Target{Kube: c.kube, Resources: c.resources,
			Extensions:   extensionsfake.NewClientset(),
			Alertmanager: working().call,
			Issuer:       func(context.Context) (string, error) { return w3Issuer, nil },
			UsernameOfToken: func(context.Context, string) (string, error) {
				return "", errors.New("not part of this test")
			}}, nil
	}
	cfg := w3
	cfg.Platform.Domain = "platform.test"
	if c.separateStorage {
		cfg.Platform.Storage = &clusterconfig.DataCluster{PublicAddresses: clusterconfig.PublicAddresses{List: []string{"198.51.100.20"}}}
	}
	return verify.Run(ctx, cfg, opts, d)
}

var withImage = verify.Options{Wait: 200 * time.Millisecond, Interval: time.Millisecond, ProbeImage: probeImage}

func (c *tenantCluster) environments(t *testing.T) []string {
	t.Helper()
	var list paasv1beta1.EnvironmentList
	if err := c.resources.List(context.Background(), &list); err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range list.Items {
		names = append(names, e.Name)
	}
	return names
}

func (c *tenantCluster) wantNothingLeft(t *testing.T) {
	t.Helper()
	if left := c.environments(t); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func (c *tenantCluster) wantNothingCreated(t *testing.T) {
	t.Helper()
	c.wantNothingLeft(t)
	if len(c.pods) != 0 {
		t.Errorf("created %d pods", len(c.pods))
	}
}

func isolation(t *testing.T, result verify.Result) preflight.Check {
	t.Helper()
	return status(t, result.Checks, "isolation")
}

func wantFailure(t *testing.T, check preflight.Check, detail string) {
	t.Helper()
	if check.Status != preflight.StatusFail || !strings.Contains(check.Detail, detail) {
		t.Errorf("isolation = %+v, want a failure that mentions %q", check, detail)
	}
}

func TestIsolation_PassesWhenOnlyTheOwnEnvironmentAndDNSAreReached(t *testing.T) {
	c := newTenantCluster(t)

	check := isolation(t, c.run(context.Background(), withImage))

	if check.Status != preflight.StatusPass {
		t.Fatalf("isolation = %+v", check)
	}
	got := map[string]clusterprobe.Expectation{}
	// The isolation check runs first.
	for _, p := range c.clients[0].probes {
		got[p.Name] = p.Expect
	}
	want := map[string]clusterprobe.Expectation{
		"same-environment": clusterprobe.ExpectOpen, "dns": clusterprobe.ExpectOpen,
		"other-environment": clusterprobe.ExpectClosed, "kubernetes-api": clusterprobe.ExpectClosed,
		"cloud-metadata": clusterprobe.ExpectClosed, "kubelet-node-1": clusterprobe.ExpectClosed,
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("probes = %v, want %v", got, want)
	}
	c.wantNothingLeft(t)
}

// "Other Environment" means something only if the two servers are in two, and
// the client is with the one it is expected to reach.
func TestIsolation_RunsTheServersInTwoEnvironmentsUnderGvisor(t *testing.T) {
	c := newTenantCluster(t)

	c.run(context.Background(), withImage)

	// The isolation check runs first, with the first three Pods.
	if len(c.pods) < 3 {
		t.Fatalf("pods = %d", len(c.pods))
	}
	namespaces := []string{}
	for _, pod := range c.pods[:3] {
		namespaces = append(namespaces, pod.Namespace)
		spec := pod.Spec
		container := spec.Containers[0]
		if spec.RuntimeClassName == nil || *spec.RuntimeClassName != "gvisor" || container.Image != probeImage {
			t.Errorf("%s: runtime class %v, image %s", pod.Name, spec.RuntimeClassName, container.Image)
		}
		if spec.AutomountServiceAccountToken == nil || *spec.AutomountServiceAccountToken {
			t.Errorf("%s mounts a ServiceAccount token", pod.Name)
		}
		if s := container.SecurityContext; s == nil || s.AllowPrivilegeEscalation == nil || *s.AllowPrivilegeEscalation {
			t.Errorf("%s may escalate", pod.Name)
		}
		if s := spec.SecurityContext; s == nil || s.RunAsNonRoot == nil || !*s.RunAsNonRoot {
			t.Errorf("%s may run as root", pod.Name)
		}
	}
	// Creation order: the two servers, then the client with the first.
	if namespaces[0] == namespaces[1] || namespaces[2] != namespaces[0] {
		t.Errorf("namespaces = %v", namespaces)
	}
}

func TestIsolation_FailsOnALeakOrAMissingPositiveControl(t *testing.T) {
	for name, tc := range map[string]struct {
		open func(clusterprobe.Probe) bool
		want string
	}{
		"another Environment is reached": {func(p clusterprobe.Probe) bool {
			return p.Expect == clusterprobe.ExpectOpen || p.Name == "other-environment"
		}, "other-environment"},
		// Without it, a Pod with no network at all would pass.
		"the own Environment is not reached": {func(p clusterprobe.Probe) bool { return p.Name == "dns" }, "same-environment"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newTenantCluster(t)
			c.open = tc.open

			wantFailure(t, isolation(t, c.run(context.Background(), withImage)), tc.want)
			c.wantNothingLeft(t)
		})
	}
}

func TestIsolation_FailsWhenAProbeHasNoResult(t *testing.T) {
	c := newTenantCluster(t)
	c.dropResult = "other-environment"

	wantFailure(t, isolation(t, c.run(context.Background(), withImage)), "other-environment")
}

// Without the image, verify stays read-only and says what it did not check.
func TestIsolation_IsSkippedWithoutAProbeImage(t *testing.T) {
	c := newTenantCluster(t)

	check := isolation(t, c.run(context.Background(), quick))

	if check.Status != preflight.StatusSkip || !strings.Contains(check.Detail, "--probe-image") {
		t.Errorf("isolation = %+v", check)
	}
	c.wantNothingCreated(t)
}

func TestIsolation_CreatesNothingInAClusterThatIsNotTheRegisteredOne(t *testing.T) {
	c := newTenantCluster(t)
	d := deps(healthy(), w3Joined)
	d.Target = func() (verify.Target, error) {
		return verify.Target{Kube: c.kube, Resources: c.resources,
			Issuer: func(context.Context) (string, error) { return "https://another.example.com", nil }}, nil
	}

	wantFailure(t, isolation(t, verify.Run(context.Background(), w3, withImage, d)), "composition.cluster")
	c.wantNothingCreated(t)
}

// A runc handler under the gvisor name would start the Pods outside gVisor.
func TestIsolation_RequiresTheRunscHandler(t *testing.T) {
	c := newTenantCluster(t)
	err := c.kube.Tracker().Update(nodev1.SchemeGroupVersion.WithResource("runtimeclasses"),
		&nodev1.RuntimeClass{ObjectMeta: metav1.ObjectMeta{Name: "gvisor"}, Handler: "runc"}, "")
	if err != nil {
		t.Fatal(err)
	}

	result := c.run(context.Background(), withImage)

	wantFailure(t, isolation(t, result), "runc")
	// Neither check that runs Pods under gVisor starts one; the system's probes
	// run without it.
	if check := status(t, result.Checks, tenantCheck); check.Status != preflight.StatusFail ||
		!strings.Contains(check.Detail, "runc") {
		t.Errorf("%s = %+v", tenantCheck, check)
	}
	c.wantNothingLeft(t)
	for _, pod := range c.pods {
		if pod.Spec.RuntimeClassName != nil {
			t.Errorf("created %s in %s under gvisor", pod.Name, pod.Namespace)
		}
	}
}

// An interrupted run leaves its Environments; the next run removes them first.
// A tenant's Environment carries no mark and is never touched.
func TestIsolation_RemovesOnlyWhatAnEarlierRunLeft(t *testing.T) {
	left := &paasv1beta1.Environment{
		ObjectMeta: metav1.ObjectMeta{Name: "env-old", Labels: map[string]string{verify.LabelVerifyRun: "old"}},
		Spec:       paasv1beta1.EnvironmentSpec{ProjectID: "p-old", EnvironmentID: "old"},
	}
	tenant := &paasv1beta1.Environment{
		ObjectMeta: metav1.ObjectMeta{Name: "env-tenant"},
		Spec:       paasv1beta1.EnvironmentSpec{ProjectID: "p", EnvironmentID: "tenant"},
	}
	c := newTenantCluster(t, left, tenant)

	check := isolation(t, c.run(context.Background(), withImage))

	if check.Status != preflight.StatusPass {
		t.Errorf("isolation = %+v", check)
	}
	if got := c.environments(t); !slices.Equal(got, []string{"env-tenant"}) {
		t.Errorf("environments = %v", got)
	}
}

func TestIsolation_FailsAndCleansUpWhenAnEnvironmentIsNeverReady(t *testing.T) {
	c := newTenantCluster(t)
	c.never = true

	wantFailure(t, isolation(t, c.run(context.Background(), withImage)), paasv1beta1.ConditionNamespaceReady)
	c.wantNothingLeft(t)
}

func TestIsolation_SaysWhyAPodDidNotStart(t *testing.T) {
	c := newTenantCluster(t)
	c.waiting = "ImagePullBackOff"

	wantFailure(t, isolation(t, c.run(context.Background(), withImage)), "ImagePullBackOff")
	c.wantNothingLeft(t)
}

func TestIsolation_CleansUpAfterItIsCancelled(t *testing.T) {
	c := newTenantCluster(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.onClient = cancel

	c.run(ctx, withImage)

	c.wantNothingLeft(t)
}

func TestIsolation_FailsWhenItCannotCleanUp(t *testing.T) {
	c := newTenantCluster(t)
	c.stuck = true

	wantFailure(t, isolation(t, c.run(context.Background(), withImage)), "namespace env-")
}
