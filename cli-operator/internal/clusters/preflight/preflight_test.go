package preflight_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	nodev1 "k8s.io/api/node/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

const (
	platformIssuer = "https://kubernetes.default.svc.platform"
	targetIssuer   = "https://kubernetes.default.svc.w3"
	adminUser      = "platform:system:serviceaccount:application:application-admin"
	platformToken  = "platform-issued-token"
)

// world is a healthy installation; each test breaks one thing in it.
type world struct {
	config     clusterconfig.Config
	registered []*projectv1.ClusterInfo
	listErr    error

	targetObjects []runtime.Object
	targetErr     error
	ciliumMissing bool

	issuer    string
	tokenUser string
	tokenErr  error
	jwksErr   error

	sshOutput map[string]string
	sshErr    error
	dnsErr    error
	missing   map[string]bool

	audiences []string
	lookedUp  []string
	platform  *fake.Clientset
	target    *fake.Clientset
}

func readyNode(name, arch string) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Status: corev1.NodeStatus{
			NodeInfo:   corev1.NodeSystemInfo{Architecture: arch},
			Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
		},
	}
}

func gvisorClass() *nodev1.RuntimeClass {
	return &nodev1.RuntimeClass{ObjectMeta: metav1.ObjectMeta{Name: "gvisor"}, Handler: "runsc"}
}

func storageClass(name string, isDefault bool) *storagev1.StorageClass {
	c := &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if isDefault {
		c.Annotations = map[string]string{"storageclass.kubernetes.io/is-default-class": "true"}
	}
	return c
}

func newExistingWorld() *world {
	return &world{
		config: clusterconfig.Config{ID: "w3", Arch: "amd64", Domain: "example.com",
			Distribution: clusterconfig.DistributionExisting},
		targetObjects: []runtime.Object{readyNode("n1", "amd64"), gvisorClass(), storageClass("local-path", true)},
		issuer:        targetIssuer,
		tokenUser:     adminUser,
	}
}

func newK3sWorld() *world {
	w := newExistingWorld()
	w.config.Distribution = clusterconfig.DistributionK3s
	w.config.Nodes = []clusterconfig.Node{{Host: "192.0.2.10", SSHUser: "ubuntu", SSHKeyFile: "/key"}}
	w.sshOutput = map[string]string{"192.0.2.10": "x86_64\nUbuntu 24.04 LTS\n"}
	return w
}

type fakeTarget struct{ w *world }

func (t fakeTarget) Kube() kubernetes.Interface { return t.w.target }

func (t fakeTarget) Issuer(context.Context) (string, error) { return t.w.issuer, nil }

func (t fakeTarget) UsernameOfToken(_ context.Context, token string) (string, error) {
	if token != platformToken {
		return "", errors.New("unexpected token")
	}
	return t.w.tokenUser, t.w.tokenErr
}

func (t fakeTarget) AnonymousJWKS(context.Context) (int, error) { return 1, t.w.jwksErr }

type fakePlatform struct{ w *world }

func (p fakePlatform) Kube() kubernetes.Interface { return p.w.platform }

func (p fakePlatform) Issuer(context.Context) (string, error) { return platformIssuer, nil }

type fakeSSH struct{ w *world }

func (s fakeSSH) Run(_ context.Context, n clusterconfig.Node, _ string) (string, error) {
	return s.w.sshOutput[n.Host], s.w.sshErr
}

type fakeDNS struct{ w *world }

func (d fakeDNS) LookupHost(_ context.Context, host string) ([]string, error) {
	d.w.lookedUp = append(d.w.lookedUp, host)
	if d.w.dnsErr != nil {
		return nil, d.w.dnsErr
	}
	return []string{"192.0.2.10"}, nil
}

func (w *world) run(t *testing.T) preflight.Report {
	t.Helper()
	w.platform = fake.NewClientset()
	w.platform.PrependReactor("create", "serviceaccounts", func(a k8stesting.Action) (bool, runtime.Object, error) {
		req := a.(k8stesting.CreateAction).GetObject().(*authenticationv1.TokenRequest)
		w.audiences = req.Spec.Audiences
		return true, &authenticationv1.TokenRequest{Status: authenticationv1.TokenRequestStatus{Token: platformToken}}, nil
	})
	w.target = fake.NewClientset(w.targetObjects...)
	if !w.ciliumMissing {
		w.target.Resources = []*metav1.APIResourceList{{GroupVersion: "cilium.io/v2",
			APIResources: []metav1.APIResource{{Name: "ciliumnetworkpolicies"}}}}
	}
	return preflight.Run(context.Background(), w.config, preflight.Options{AudiencePrefix: "minerva-workload-api"}, preflight.Deps{
		ListClusters: func(context.Context) ([]*projectv1.ClusterInfo, error) { return w.registered, w.listErr },
		Platform:     func() (preflight.Cluster, error) { return fakePlatform{w}, nil },
		Target: func() (preflight.TargetCluster, error) {
			if w.targetErr != nil {
				return nil, w.targetErr
			}
			return fakeTarget{w}, nil
		},
		SSH: fakeSSH{w},
		DNS: fakeDNS{w},
		LookPath: func(name string) (string, error) {
			if w.missing[name] {
				return "", errors.New("executable file not found in $PATH")
			}
			return "/usr/bin/" + name, nil
		},
	})
}

func find(t *testing.T, r preflight.Report, name string) preflight.Check {
	t.Helper()
	for _, c := range r {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no check %q in %+v", name, r)
	return preflight.Check{}
}

func failedNames(r preflight.Report) []string {
	var names []string
	for _, c := range r {
		if c.Status == preflight.StatusFail {
			names = append(names, c.Name)
		}
	}
	return names
}

func TestRun_AHealthyExistingClusterPasses(t *testing.T) {
	w := newExistingWorld()

	report := w.run(t)

	if failed := failedNames(report); len(failed) > 0 {
		t.Fatalf("failed checks %v in %+v", failed, report)
	}
	for _, name := range []string{"tools", "platform.registry", "platform.kubernetes", "registration", "dns",
		"cluster.nodes", "cluster.gvisor", "cluster.cilium", "cluster.storage", "cluster.issuer", "cluster.jwks", "cluster.trust"} {
		if got := find(t, report, name); got.Status != preflight.StatusPass {
			t.Errorf("%s = %s (%s), want PASS", name, got.Status, got.Detail)
		}
	}
	// What cannot be seen without changing something is listed, not dropped.
	if got := find(t, report, "later"); got.Status != preflight.StatusSkip {
		t.Errorf("later = %s, want SKIP", got.Status)
	}
	if len(w.audiences) != 1 || w.audiences[0] != "minerva-workload-api-w3" {
		t.Errorf("token audiences = %v, want the new cluster's own", w.audiences)
	}
	if len(w.lookedUp) != 1 || !strings.HasSuffix(w.lookedUp[0], ".w3.apps.example.com") {
		t.Errorf("looked up %v, want a name under the cluster's wildcard", w.lookedUp)
	}
}

func TestRun_ChangesNothing(t *testing.T) {
	w := newExistingWorld()

	w.run(t)

	for _, a := range append(w.platform.Actions(), w.target.Actions()...) {
		switch {
		case a.GetVerb() == "get" || a.GetVerb() == "list":
		// A token request stores no object.
		case a.GetVerb() == "create" && a.GetSubresource() == "token":
		default:
			t.Errorf("preflight made a %s %s call", a.GetVerb(), a.GetResource().Resource)
		}
	}
}

func TestRun_FailsTheBrokenCheckOnly(t *testing.T) {
	notReady := readyNode("n2", "amd64")
	notReady.Status.Conditions[0].Status = corev1.ConditionFalse
	base := []runtime.Object{readyNode("n1", "amd64"), gvisorClass(), storageClass("local-path", true)}
	tests := map[string]struct {
		breakIt func(*world)
		check   string
		detail  string
	}{
		"missing helmfile": {func(w *world) { w.missing = map[string]bool{"helmfile": true} }, "tools", "helmfile"},
		"registered with another architecture": {func(w *world) {
			w.registered = []*projectv1.ClusterInfo{{ClusterId: "w3", Arch: "arm64", State: "STANDBY"}}
		}, "registration", "arm64"},
		"wildcard does not resolve": {func(w *world) { w.dnsErr = errors.New("no such host") }, "dns", "no such host"},
		"a node of another architecture": {func(w *world) {
			w.targetObjects = append(w.targetObjects, readyNode("n2", "arm64"))
		}, "cluster.nodes", "n2"},
		"a node not ready": {func(w *world) { w.targetObjects = append(w.targetObjects, notReady) }, "cluster.nodes", "n2"},
		"no node":          {func(w *world) { w.targetObjects = base[1:] }, "cluster.nodes", "no node"},
		"no gvisor": {func(w *world) {
			w.targetObjects = []runtime.Object{base[0], base[2]}
		}, "cluster.gvisor", "gvisor"},
		"gvisor with another handler": {func(w *world) {
			class := gvisorClass()
			class.Handler = "runc"
			w.targetObjects = []runtime.Object{base[0], class, base[2]}
		}, "cluster.gvisor", "runc"},
		"no cilium": {func(w *world) { w.ciliumMissing = true }, "cluster.cilium", "cilium.io/v2"},
		"no default storage class": {func(w *world) {
			w.targetObjects = []runtime.Object{base[0], base[1], storageClass("slow", false)}
		}, "cluster.storage", "default"},
		"the keys need a credential": {func(w *world) { w.jwksErr = errors.New("forbidden") }, "cluster.jwks", "forbidden"},
		"registered with another issuer": {func(w *world) {
			w.registered = []*projectv1.ClusterInfo{{ClusterId: "w3", Arch: "amd64", OidcIssuer: "https://old.issuer.test"}}
		}, "cluster.issuer", "https://old.issuer.test"},
		"the Platform's issuer": {func(w *world) { w.issuer = platformIssuer }, "cluster.issuer", "Platform"},
		"another cluster's issuer": {func(w *world) {
			w.registered = []*projectv1.ClusterInfo{{ClusterId: "w1", Arch: "amd64", OidcIssuer: targetIssuer}}
		}, "cluster.issuer", "w1"},
		"the Platform is not trusted": {func(w *world) {
			w.tokenErr = errors.New("Unauthorized")
		}, "cluster.trust", "Unauthorized"},
		"the token maps to another user": {func(w *world) {
			w.tokenUser = "system:serviceaccount:application:application-admin"
		}, "cluster.trust", adminUser},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			w := newExistingWorld()
			tt.breakIt(w)

			report := w.run(t)

			failed := failedNames(report)
			if len(failed) != 1 || failed[0] != tt.check {
				t.Fatalf("failed checks = %v, want only %s: %+v", failed, tt.check, report)
			}
			got := find(t, report, tt.check)
			if !strings.Contains(got.Detail, tt.detail) {
				t.Errorf("detail = %q, want it to name %q", got.Detail, tt.detail)
			}
			if strings.Contains(got.Detail, platformToken) {
				t.Error("the detail leaks the token")
			}
		})
	}
}

func TestRun_ARerunOnARegisteredClusterPasses(t *testing.T) {
	w := newExistingWorld()
	w.registered = []*projectv1.ClusterInfo{{ClusterId: "w3", Arch: "amd64", State: "STANDBY", OidcIssuer: targetIssuer}}

	report := w.run(t)

	if failed := failedNames(report); len(failed) > 0 {
		t.Fatalf("failed checks %v", failed)
	}
	if got := find(t, report, "registration"); !strings.Contains(got.Detail, "STANDBY") {
		t.Errorf("registration detail = %q", got.Detail)
	}
}

func TestRun_WhatDependsOnAFailedConnectionFailsToo(t *testing.T) {
	w := newExistingWorld()
	w.targetErr = errors.New("connection refused")
	w.listErr = errors.New("unavailable")

	report := w.run(t)

	// Nothing that was not looked at may read as passed.
	for _, name := range []string{"platform.registry", "registration", "cluster.nodes", "cluster.gvisor",
		"cluster.cilium", "cluster.storage", "cluster.issuer", "cluster.jwks", "cluster.trust"} {
		if got := find(t, report, name); got.Status != preflight.StatusFail {
			t.Errorf("%s = %s (%s), want FAIL", name, got.Status, got.Detail)
		}
	}
	if got := find(t, report, "platform.registry"); !strings.Contains(got.Detail, "unavailable") {
		t.Errorf("platform.registry detail = %q, want the cause", got.Detail)
	}
	if got := find(t, report, "dns"); got.Status != preflight.StatusPass {
		t.Errorf("dns = %s, want it checked anyway", got.Status)
	}
}

// A k3s cluster is there already, reached by its kubeconfig. join configures
// what the apiserver trusts, so that alone is not asked of it beforehand.
func TestRun_K3sChecksTheMachinesAndTheClusterButNotItsTrust(t *testing.T) {
	w := newK3sWorld()
	w.tokenErr = errors.New("Unauthorized")

	report := w.run(t)

	if failed := failedNames(report); len(failed) > 0 {
		t.Fatalf("failed checks %v in %+v", failed, report)
	}
	got := find(t, report, "node 192.0.2.10")
	if got.Status != preflight.StatusPass || !strings.Contains(got.Detail, "Ubuntu 24.04 LTS") {
		t.Errorf("node check = %+v", got)
	}
	for _, name := range []string{"cluster.nodes", "cluster.gvisor", "cluster.cilium", "cluster.storage", "cluster.issuer", "cluster.jwks"} {
		if c := find(t, report, name); c.Status != preflight.StatusPass {
			t.Errorf("%s = %+v", name, c)
		}
	}
	if trust := find(t, report, "cluster.trust"); trust.Status != preflight.StatusSkip || !strings.Contains(trust.Detail, "join") {
		t.Errorf("cluster.trust = %+v, want it left to join", trust)
	}
}

func TestRun_K3sNeedsSSH(t *testing.T) {
	w := newK3sWorld()
	w.missing = map[string]bool{"ssh": true}

	got := find(t, w.run(t), "tools")

	if got.Status != preflight.StatusFail || !strings.Contains(got.Detail, "ssh") {
		t.Errorf("tools = %+v", got)
	}
}

func TestRun_K3sNodeProblems(t *testing.T) {
	tests := map[string]struct {
		breakIt func(*world)
		detail  string
	}{
		"ssh or sudo fails": {func(w *world) { w.sshErr = errors.New("sudo: a password is required") }, "password is required"},
		"another architecture": {func(w *world) {
			w.sshOutput = map[string]string{"192.0.2.10": "aarch64\nUbuntu 24.04 LTS\n"}
		}, "arm64"},
		"unexpected output": {func(w *world) { w.sshOutput = map[string]string{"192.0.2.10": ""} }, "architecture"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			w := newK3sWorld()
			tt.breakIt(w)

			got := find(t, w.run(t), "node 192.0.2.10")

			if got.Status != preflight.StatusFail || !strings.Contains(got.Detail, tt.detail) {
				t.Errorf("node check = %+v, want FAIL naming %q", got, tt.detail)
			}
		})
	}
}

func TestReport_ErrNamesTheFailedChecks(t *testing.T) {
	ok := preflight.Report{{Name: "tools", Status: preflight.StatusPass}, {Name: "later", Status: preflight.StatusSkip}}
	if err := ok.Err(); err != nil {
		t.Errorf("Err() = %v, want nil", err)
	}
	bad := append(ok, preflight.Check{Name: "dns", Status: preflight.StatusFail})
	if err := bad.Err(); err == nil || !strings.Contains(err.Error(), "dns") {
		t.Errorf("Err() = %v, want it to name dns", err)
	}
}
