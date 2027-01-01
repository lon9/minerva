package verify_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
	"github.com/lon9/minerva/pkg/clusterprobe"
)

const (
	systemCheck = "to-platform.system"
	tenantCheck = "to-platform.tenant"
)

// client returns the client Pod that was asked to try the named probe.
func (c *tenantCluster) client(t *testing.T, probe string) clientRun {
	t.Helper()
	for _, run := range c.clients {
		if slices.ContainsFunc(run.probes, func(p clusterprobe.Probe) bool { return p.Name == probe }) {
			return run
		}
	}
	t.Fatalf("no client Pod tried %s", probe)
	return clientRun{}
}

func probed(probes []clusterprobe.Probe) string {
	var tried []string
	for _, p := range probes {
		tried = append(tried, strings.TrimSpace(string(p.Type)+" "+p.Address+" "+string(p.Roots))+" "+string(p.Expect))
	}
	slices.Sort(tried)
	return strings.Join(tried, "\n")
}

func env(pod corev1.Pod, name string) string {
	for _, e := range pod.Spec.Containers[0].Env {
		if e.Name == name {
			return e.Value
		}
	}
	return ""
}

// The system's controllers connect to the private workload entry point, from a
// Namespace with no tenant policy, under the CA that join delivered.
func TestToPlatform_TriesTheWorkloadEntrancesFromAPlainNamespace(t *testing.T) {
	c := newTenantCluster(t)

	result := c.run(context.Background(), withImage)

	if check := status(t, result.Checks, systemCheck); check.Status != preflight.StatusPass {
		t.Fatalf("%s = %+v", systemCheck, check)
	}
	system := c.client(t, "workload")
	want := strings.Join([]string{
		"tls hydra.platform.test:8002 platform open",
		"tls iam-authz.platform.test:8002 platform open",
		"tls otlp.platform.test:8002 platform open",
		"tls s3.platform.test:8002 platform open",
		"tls workload.platform.test:8002 platform open",
	}, "\n")
	if got := probed(system.probes); got != want {
		t.Errorf("probes =\n%s\nwant\n%s", got, want)
	}
	if got := env(system.pod, clusterprobe.EnvPlatformCA); got != platformCAPEM {
		t.Errorf("the Platform CA of the Pod = %q", got)
	}
	if system.pod.Spec.RuntimeClassName != nil {
		t.Errorf("runtime class %s: the system's components run without one", *system.pod.Spec.RuntimeClassName)
	}
	// It is a Namespace verify made, not the Namespace of an Environment.
	if !strings.HasPrefix(system.pod.Namespace, "minerva-verify-") {
		t.Errorf("namespace = %s", system.pod.Namespace)
	}
	if got := c.namespaces(t); len(got) != 0 {
		t.Errorf("namespaces left: %v", got)
	}
}

// With a separate Storage cluster the workload entry point serves no S3.
func TestToPlatform_DoesNotTryS3OnTheWorkloadEntryPointWhenStorageIsSeparate(t *testing.T) {
	c := newTenantCluster(t)
	c.separateStorage = true

	result := c.run(context.Background(), withImage)

	if check := status(t, result.Checks, systemCheck); check.Status != preflight.StatusPass {
		t.Fatalf("%s = %+v", systemCheck, check)
	}
	if got := probed(c.client(t, "workload").probes); strings.Contains(got, "s3.") {
		t.Errorf("probes =\n%s", got)
	}
}

// A tenant connects to the public names under its Environment's policies, and
// trusts them without configuration.
func TestToPlatform_TriesThePublicEntrancesFromATestEnvironment(t *testing.T) {
	c := newTenantCluster(t)

	result := c.run(context.Background(), withImage)

	if check := status(t, result.Checks, tenantCheck); check.Status != preflight.StatusPass {
		t.Fatalf("%s = %+v", tenantCheck, check)
	}
	tenant := c.client(t, "nats")
	want := strings.Join([]string{
		"tls api.platform.test:443 open",
		"tls nats.platform.test:4222 open",
		"tls registry.platform.test:443 open",
		"tls s3.platform.test:443 open",
	}, "\n")
	if got := probed(tenant.probes); got != want {
		t.Errorf("probes =\n%s\nwant\n%s", got, want)
	}
	if class := tenant.pod.Spec.RuntimeClassName; class == nil || *class != "gvisor" {
		t.Errorf("runtime class = %v", class)
	}
	if !strings.HasPrefix(tenant.pod.Namespace, paasv1beta1.NamespaceName("")) {
		t.Errorf("namespace = %s, want the Namespace of an Environment", tenant.pod.Namespace)
	}
	c.wantNothingLeft(t)
}

func TestToPlatform_NamesTheEntranceThatIsNotReached(t *testing.T) {
	for name, tc := range map[string]struct{ unreached, address, failing, passing string }{
		"system": {"otlp", "otlp.platform.test:8002", systemCheck, tenantCheck},
		"tenant": {"nats", "nats.platform.test:4222", tenantCheck, systemCheck},
	} {
		t.Run(name, func(t *testing.T) {
			c := newTenantCluster(t)
			c.open = func(p clusterprobe.Probe) bool {
				return p.Expect == clusterprobe.ExpectOpen && p.Name != tc.unreached
			}

			result := c.run(context.Background(), withImage)

			failing := status(t, result.Checks, tc.failing)
			if failing.Status != preflight.StatusFail || !strings.Contains(failing.Detail, tc.address) {
				t.Errorf("%s = %+v", tc.failing, failing)
			}
			if other := status(t, result.Checks, tc.passing); other.Status != preflight.StatusPass {
				t.Errorf("%s = %+v", tc.passing, other)
			}
			c.wantNothingLeft(t)
			if got := c.namespaces(t); len(got) != 0 {
				t.Errorf("namespaces left: %v", got)
			}
		})
	}
}

// Each controller verifies the entry point with the ConfigMap of its own
// Namespace.
func TestToPlatform_RequiresTheSamePlatformCAWhereTheControllersAre(t *testing.T) {
	configMaps := corev1.SchemeGroupVersion.WithResource("configmaps")
	for name, breakIt := range map[string]func(c *tenantCluster) error{
		"missing": func(c *tenantCluster) error { return c.kube.Tracker().Delete(configMaps, "database", "platform-ca") },
		"different": func(c *tenantCluster) error {
			return c.kube.Tracker().Update(configMaps, &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Namespace: "database", Name: "platform-ca"},
				Data:       map[string]string{"ca.crt": "another"}}, "database")
		},
		"empty": func(c *tenantCluster) error {
			return c.kube.Tracker().Update(configMaps, &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Namespace: "database", Name: "platform-ca"}}, "database")
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := newTenantCluster(t)
			if err := breakIt(c); err != nil {
				t.Fatal(err)
			}

			check := status(t, c.run(context.Background(), withImage).Checks, systemCheck)

			if check.Status != preflight.StatusFail || !strings.Contains(check.Detail, "database/platform-ca") {
				t.Errorf("%s = %+v", systemCheck, check)
			}
			for _, pod := range c.pods {
				if strings.HasPrefix(pod.Namespace, "minerva-verify-") &&
					!strings.HasPrefix(pod.Namespace, "minerva-verify-volume-") {
					t.Errorf("created %s in %s", pod.Name, pod.Namespace)
				}
			}
		})
	}
}

func TestToPlatform_IsSkippedWithoutAProbeImage(t *testing.T) {
	c := newTenantCluster(t)

	result := c.run(context.Background(), quick)

	for _, name := range []string{systemCheck, tenantCheck} {
		check := status(t, result.Checks, name)
		if check.Status != preflight.StatusSkip || !strings.Contains(check.Detail, "--probe-image") {
			t.Errorf("%s = %+v", name, check)
		}
	}
	c.wantNothingCreated(t)
}

func TestToPlatform_CreatesNothingInAClusterThatIsNotTheRegisteredOne(t *testing.T) {
	c := newTenantCluster(t)
	d := deps(healthy(), w3Joined)
	d.Target = func() (verify.Target, error) {
		return verify.Target{Kube: c.kube, Resources: c.resources,
			Issuer: func(context.Context) (string, error) { return "https://another.example.com", nil }}, nil
	}

	result := verify.Run(context.Background(), w3, withImage, d)

	for _, name := range []string{systemCheck, tenantCheck} {
		check := status(t, result.Checks, name)
		if check.Status != preflight.StatusFail || !strings.Contains(check.Detail, "composition.cluster") {
			t.Errorf("%s = %+v", name, check)
		}
	}
	c.wantNothingCreated(t)
}
