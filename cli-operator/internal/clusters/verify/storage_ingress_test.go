package verify_test

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"

	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
	"github.com/lon9/minerva/pkg/clusterprobe"
)

const (
	volumeCheck   = "storage-ingress.volume"
	entranceCheck = "storage-ingress.entrance"
)

// claims records the PersistentVolumeClaims that were created.
func (c *tenantCluster) claims() *[]corev1.PersistentVolumeClaim {
	var claims []corev1.PersistentVolumeClaim
	c.kube.PrependReactor("create", "persistentvolumeclaims", func(action k8stesting.Action) (bool, runtime.Object, error) {
		claim := action.(k8stesting.CreateAction).GetObject().(*corev1.PersistentVolumeClaim).DeepCopy()
		claim.Namespace = action.GetNamespace()
		claims = append(claims, *claim)
		return false, nil, nil
	})
	return &claims
}

// The components keep their data in claims of the default StorageClass, outside
// a tenant's Environment, whose quota allows none.
func TestStorage_WritesToAClaimOfTheDefaultStorageClass(t *testing.T) {
	c := newTenantCluster(t)
	claims := c.claims()

	result := c.run(context.Background(), withImage)

	if check := status(t, result.Checks, volumeCheck); check.Status != preflight.StatusPass {
		t.Fatalf("%s = %+v", volumeCheck, check)
	}
	if len(*claims) != 1 {
		t.Fatalf("claims = %+v", *claims)
	}
	claim := (*claims)[0]
	if claim.Spec.StorageClassName != nil {
		t.Errorf("storage class %s, want the default one", *claim.Spec.StorageClassName)
	}
	if !strings.HasPrefix(claim.Namespace, "minerva-verify-") {
		t.Errorf("namespace = %s", claim.Namespace)
	}
	run := c.client(t, "volume")
	if run.pod.Namespace != claim.Namespace || len(run.pod.Spec.Volumes) != 1 ||
		run.pod.Spec.Volumes[0].PersistentVolumeClaim == nil ||
		run.pod.Spec.Volumes[0].PersistentVolumeClaim.ClaimName != claim.Name {
		t.Errorf("volumes = %+v in %s", run.pod.Spec.Volumes, run.pod.Namespace)
	}
	mounts := run.pod.Spec.Containers[0].VolumeMounts
	if len(mounts) != 1 || mounts[0].ReadOnly {
		t.Fatalf("mounts = %+v", mounts)
	}
	if got, want := probed(run.probes), "write "+mounts[0].MountPath+" open"; got != want {
		t.Errorf("probes = %q, want %q", got, want)
	}
	// The Pod does not run as root, so the volume needs its group.
	if run.pod.Spec.SecurityContext.FSGroup == nil {
		t.Error("the Pod has no fsGroup")
	}
	if got := c.namespaces(t); len(got) != 0 {
		t.Errorf("namespaces left: %v", got)
	}
}

func TestStorage_Fails(t *testing.T) {
	for name, tc := range map[string]struct {
		break_ func(c *tenantCluster)
		want   string
	}{
		"the volume cannot be written": {func(c *tenantCluster) {
			c.open = func(p clusterprobe.Probe) bool { return p.Type != clusterprobe.TypeWrite }
		}, "must be open"},
		"the Pod never starts": {func(c *tenantCluster) { c.waiting = "ContainerCreating" }, "ContainerCreating"},
		"the claim is refused": {func(c *tenantCluster) {
			c.kube.PrependReactor("create", "persistentvolumeclaims",
				func(k8stesting.Action) (bool, runtime.Object, error) { return true, nil, errors.New("exceeded quota") })
		}, "exceeded quota"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newTenantCluster(t)
			tc.break_(c)

			result := c.run(context.Background(), withImage)

			check := status(t, result.Checks, volumeCheck)
			if check.Status != preflight.StatusFail || !strings.Contains(check.Detail, tc.want) {
				t.Errorf("%s = %+v, want %q", volumeCheck, check, tc.want)
			}
			if got := c.namespaces(t); len(got) != 0 {
				t.Errorf("namespaces left: %v", got)
			}
		})
	}
}

func TestStorage_IsSkippedWithoutAProbeImage(t *testing.T) {
	c := newTenantCluster(t)
	claims := c.claims()

	result := c.run(context.Background(), quick)

	if check := status(t, result.Checks, volumeCheck); check.Status != preflight.StatusSkip {
		t.Errorf("%s = %+v", volumeCheck, check)
	}
	if len(*claims) != 0 {
		t.Errorf("claims = %+v", *claims)
	}
}

// The name is one that only the wildcard record and certificate of this
// cluster's tenants cover, and it creates nothing, so it needs no image.
func TestEntrance_TriesANameUnderTheTenantsWildcard(t *testing.T) {
	var hosts []string
	d := deps(healthy(), w3Joined)
	d.Entrance = func(_ context.Context, host string) (string, error) {
		hosts = append(hosts, host)
		return "HTTP 404", nil
	}
	cfg := w3
	cfg.Domain = "tenants.test"

	result := verify.Run(context.Background(), cfg, quick, d)

	check := status(t, result.Checks, entranceCheck)
	if check.Status != preflight.StatusPass || !strings.Contains(check.Detail, "HTTP 404") {
		t.Errorf("%s = %+v", entranceCheck, check)
	}
	if len(hosts) != 1 || !regexp.MustCompile(`^verify-[0-9a-f]{8}\.w3\.apps\.tenants\.test$`).MatchString(hosts[0]) {
		t.Errorf("hosts = %v", hosts)
	}
}

// DNS and the certificate can lag behind a join.
func TestEntrance_IsTriedUntilTheDeadline(t *testing.T) {
	tries := 0
	d := deps(healthy(), w3Joined)
	d.Entrance = func(context.Context, string) (string, error) {
		if tries++; tries < 3 {
			return "", errors.New("no such host")
		}
		return "HTTP 404", nil
	}

	result := verify.Run(context.Background(), w3, verify.Options{Wait: 5 * time.Second, Interval: time.Millisecond}, d)

	if check := status(t, result.Checks, entranceCheck); check.Status != preflight.StatusPass || tries != 3 {
		t.Errorf("%s = %+v after %d tries", entranceCheck, check, tries)
	}
}

func TestEntrance_SaysWhyItFailed(t *testing.T) {
	d := deps(healthy(), w3Joined)
	d.Entrance = func(context.Context, string) (string, error) {
		return "", errors.New("x509: certificate signed by unknown authority")
	}

	result := verify.Run(context.Background(), w3, quick, d)

	check := status(t, result.Checks, entranceCheck)
	if check.Status != preflight.StatusFail || !strings.Contains(check.Detail, "unknown authority") {
		t.Errorf("%s = %+v", entranceCheck, check)
	}
}

// httptest's certificate covers *.example.com.
func TestHTTPSEntrance(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.invalid/", http.StatusFound)
	}))
	t.Cleanup(server.Close)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}

	t.Run("any answer under a verified certificate passes", func(t *testing.T) {
		got, err := verify.HTTPSEntrance(roots, dial)(context.Background(), "verify-1.example.com")

		if err != nil || got != "HTTP 302" {
			t.Errorf("got %q, %v, want the redirect itself", got, err)
		}
	})
	t.Run("a certificate for another name fails", func(t *testing.T) {
		_, err := verify.HTTPSEntrance(roots, dial)(context.Background(), "verify-1.w3.apps.example.com")

		if err == nil || !strings.Contains(err.Error(), "certificate") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("an untrusted certificate fails", func(t *testing.T) {
		_, err := verify.HTTPSEntrance(nil, dial)(context.Background(), "verify-1.example.com")

		if err == nil || !strings.Contains(err.Error(), "certificate") {
			t.Errorf("err = %v", err)
		}
	})
}
