package join_test

import (
	"context"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
)

func liveObject(kind, namespace, name string, spec map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "cert-manager.io/v1", "kind": kind,
		"metadata": map[string]any{"namespace": namespace, "name": name}, "spec": spec,
	}}
}

// sharedPKI is what every joined cluster depends on. A change to a CA's spec
// issues it again with a new key, which no cluster would trust.
var sharedPKI = []string{
	key("ClusterIssuer", "", "workload-mtls-selfsigned"), key("ClusterIssuer", "", "workload-server-ca"),
	key("ClusterIssuer", "", "workload-client-ca"), key("Certificate", "cert-manager", "workload-server-ca"),
	key("Certificate", "cert-manager", "workload-client-ca"), key("Certificate", "traefik", "minerva-workload-mtls"),
	key("Certificate", "traefik", "minerva-workload-client-ca"),
}

func TestRun_CreatesThePlatformsSharedCertificatesOnce(t *testing.T) {
	f := newFixture(t)

	f.run()
	f.run()

	for _, k := range sharedPKI {
		if _, ok := f.platform.objects[k]; !ok {
			t.Errorf("no %s", k)
		}
		if len(f.platform.managers[k]) != 0 {
			t.Errorf("%s was applied over: %v", k, f.platform.managers[k])
		}
	}
	if len(f.platform.managers[key("Certificate", "cert-manager", "workload-client-w3")]) != 2 {
		t.Errorf("the cluster's own certificate is applied each run: %v", f.platform.managers)
	}
}

func TestRun_LeavesThePlatformsExistingCertificatesAsTheyAre(t *testing.T) {
	f := newFixture(t)
	ca := key("Certificate", "cert-manager", "workload-server-ca")
	f.platform.objects[ca] = liveObject("Certificate", "cert-manager", "workload-server-ca",
		map[string]any{"duration": "17520h", "secretName": "workload-server-ca"})
	server := key("Certificate", "traefik", "minerva-workload-mtls")
	f.platform.objects[server] = liveObject("Certificate", "traefik", "minerva-workload-mtls", map[string]any{
		"dnsNames": []any{
			"workload.platform.test", "hydra.platform.test", "s3.platform.test", "iam-authz.platform.test",
			"otlp.platform.test", "extra.platform.test",
		}})

	result := f.run()

	if c := checkNamed(t, result, "mtls"); c.Status != preflight.StatusPass {
		t.Fatalf("mtls = %+v", c)
	}
	if duration, _, _ := unstructured.NestedString(f.platform.objects[ca].Object, "spec", "duration"); duration != "17520h" {
		t.Errorf("the CA was changed: %v", f.platform.objects[ca].Object)
	}
	if names, _, _ := unstructured.NestedStringSlice(f.platform.objects[server].Object, "spec", "dnsNames"); len(names) != 6 {
		t.Errorf("the server certificate's names = %v", names)
	}
}

// join does not rewrite a certificate that other clusters use, so it cannot go
// on with one the new cluster could not verify.
func TestRun_RefusesAServerCertificateThatLacksAName(t *testing.T) {
	f := newFixture(t)
	f.platform.objects[key("Certificate", "traefik", "minerva-workload-mtls")] = liveObject("Certificate", "traefik",
		"minerva-workload-mtls", map[string]any{"dnsNames": []any{"iam-authz.platform.test", "otlp.platform.test"}})

	result := f.run()

	c := checkNamed(t, result, "guard.platform-certificates")
	if c.Status != preflight.StatusFail || !strings.Contains(c.Detail, "workload.platform.test") {
		t.Fatalf("guard = %+v", c)
	}
	if len(f.world.changes) != 0 || len(f.commands) != 0 {
		t.Errorf("changes = %v", f.world.changes)
	}
}

func TestRun_AnUnreadablePlatformCertificateStopsTheJoin(t *testing.T) {
	f := newFixture(t)
	f.platform.getErr = context.DeadlineExceeded

	result := f.run()

	if c := checkNamed(t, result, "guard.platform-certificates"); c.Status != preflight.StatusFail {
		t.Errorf("guard = %+v", c)
	}
	if len(f.world.changes) != 0 {
		t.Errorf("changes = %v", f.world.changes)
	}
}

// A Secret without its Certificate was made another way, as the dev stack does
// with openssl. cert-manager would write a new certificate, from a new CA, over
// it.
func TestRun_RefusesASecretThatACertificateWouldOverwrite(t *testing.T) {
	for _, secret := range [][2]string{
		{"cert-manager", "workload-server-ca"}, {"cert-manager", "workload-client-ca"},
		{"traefik", "minerva-workload-mtls"}, {"traefik", "minerva-workload-client-ca"},
	} {
		t.Run(secret[1], func(t *testing.T) {
			f := newFixture(t)
			f.platform.objects[key("Secret", secret[0], secret[1])] = liveObject("Secret", secret[0], secret[1], nil)

			result := f.run()

			c := checkNamed(t, result, "guard.platform-certificates")
			if c.Status != preflight.StatusFail || !strings.Contains(c.Detail, secret[0]+"/"+secret[1]) {
				t.Fatalf("guard = %+v", c)
			}
			if len(f.world.changes) != 0 {
				t.Errorf("changes = %v", f.world.changes)
			}
		})
	}
}
