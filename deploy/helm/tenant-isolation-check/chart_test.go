// Package tenantisolationcheckchart holds the post-deploy network isolation
// check of ADR-0081 as a Helm test: a Pod that runs inside an Environment
// Namespace (so the policies the real EnvironmentReconciler emitted apply to
// it) and probes what a tenant must and must not reach. The test here guards
// the rendered shape; the probes themselves run against a real cluster.
package tenantisolationcheckchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type pod struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Namespace   string            `yaml:"namespace"`
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	Spec struct {
		RuntimeClassName string `yaml:"runtimeClassName"`
		RestartPolicy    string `yaml:"restartPolicy"`
		Containers       []struct {
			Args []string `yaml:"args"`
		} `yaml:"containers"`
		AutomountServiceAccountToken *bool `yaml:"automountServiceAccountToken"`
	} `yaml:"spec"`
}

func helmTemplate(t *testing.T, sets ...string) (string, error) {
	t.Helper()
	args := []string{"template", "check", ".", "--namespace", "ignored"}
	for _, s := range sets {
		args = append(args, "--set", s)
	}
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stderr.String(), err
	}
	return stdout.String(), nil
}

func renderPod(t *testing.T, sets ...string) pod {
	t.Helper()
	out, err := helmTemplate(t, sets...)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	var p pod
	if err := yaml.Unmarshal([]byte(out[strings.Index(out, "apiVersion"):]), &p); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, out)
	}
	return p
}

var required = []string{"tenantNamespace=env-abc"}

func TestRendersATestHookPodInTheTenantNamespace(t *testing.T) {
	// Arrange / Act
	p := renderPod(t, required...)

	// Assert
	if p.Kind != "Pod" || p.Metadata.Namespace != "env-abc" {
		t.Fatalf("want a Pod in env-abc, got %s in %q", p.Kind, p.Metadata.Namespace)
	}
	if p.Metadata.Annotations["helm.sh/hook"] != "test" {
		t.Fatalf("want helm test hook, got %v", p.Metadata.Annotations)
	}
	if p.Spec.RestartPolicy != "Never" {
		t.Fatalf("restartPolicy = %q, want Never", p.Spec.RestartPolicy)
	}
	if p.Spec.AutomountServiceAccountToken == nil || *p.Spec.AutomountServiceAccountToken {
		t.Fatal("the probe must not mount a ServiceAccount token like no tenant Pod does")
	}
}

func TestFailsWithoutTenantNamespace(t *testing.T) {
	// Act
	_, err := helmTemplate(t)

	// Assert
	if err == nil {
		t.Fatal("expected render to fail without tenantNamespace")
	}
}

func TestAlwaysProbesDNSAndTheMetadataAddress(t *testing.T) {
	// Act
	script := strings.Join(renderPod(t, required...).Spec.Containers[0].Args, "\n")

	// Assert
	for _, want := range []string{"nslookup", "169.254.169.254"} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %q:\n%s", want, script)
		}
	}
}

func TestRendersConfiguredProbesWithTheirExpectation(t *testing.T) {
	// Act
	script := strings.Join(renderPod(t, append([]string{
		"probes[0].name=postgres", "probes[0].host=10.0.0.5", "probes[0].port=5432", "probes[0].expect=closed",
		"probes[1].name=s3", "probes[1].host=seaweedfs.paas-storage", "probes[1].port=8333", "probes[1].expect=open",
	}, required...)...).Spec.Containers[0].Args, "\n")

	// Assert
	if !strings.Contains(script, `probe "postgres" 10.0.0.5 5432 closed`) {
		t.Errorf("missing postgres probe:\n%s", script)
	}
	if !strings.Contains(script, `probe "s3" seaweedfs.paas-storage 8333 open`) {
		t.Errorf("missing s3 probe:\n%s", script)
	}
}

func TestRejectsAnExpectationOtherThanOpenOrClosed(t *testing.T) {
	// Act
	_, err := helmTemplate(t, append([]string{
		"probes[0].name=x", "probes[0].host=h", "probes[0].port=1", "probes[0].expect=maybe",
	}, required...)...)

	// Assert
	if err == nil {
		t.Fatal("expected render to fail for expect=maybe")
	}
}

func TestRendersHTTPHostProbesWithTheirExpectedStatus(t *testing.T) {
	// Act
	script := strings.Join(renderPod(t, append([]string{
		"httpProbes[0].name=own-function",
		"httpProbes[0].url=http://traefik-fn-internal.traefik/",
		"httpProbes[0].host=fn-a.env-a.svc",
		"httpProbes[0].expectStatus=200",
		"httpProbes[1].name=other-function",
		"httpProbes[1].url=http://traefik-fn-internal.traefik/",
		"httpProbes[1].host=fn-b.env-b.svc",
		"httpProbes[1].expectStatus=403",
	}, required...)...).Spec.Containers[0].Args, "\n")

	// Assert
	for _, want := range []string{
		`http_probe "own-function" http://traefik-fn-internal.traefik/ fn-a.env-a.svc 200`,
		`http_probe "other-function" http://traefik-fn-internal.traefik/ fn-b.env-b.svc 403`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %q:\n%s", want, script)
		}
	}
}

func TestRejectsAnHTTPProbeWithoutAnExpectedStatus(t *testing.T) {
	// Act
	_, err := helmTemplate(t, append([]string{
		"httpProbes[0].name=x", "httpProbes[0].url=http://h/", "httpProbes[0].host=a.b.svc",
	}, required...)...)

	// Assert
	if err == nil {
		t.Fatal("expected render to fail without expectStatus")
	}
}

// `helm test --logs` reads the Pod after it finished: deleting it on success would leave no record
// of which probes passed. The next run replaces it.
func TestKeepsTheSucceededPodForItsLogs(t *testing.T) {
	// Act
	policy := renderPod(t, required...).Metadata.Annotations["helm.sh/hook-delete-policy"]

	// Assert
	if policy != "before-hook-creation" {
		t.Fatalf("hook-delete-policy = %q, want before-hook-creation only", policy)
	}
}
