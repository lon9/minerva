// Package operatorconsole holds the Helm chart for the Operator Console
// delivery Deployment/Service (internal-only SPA, ADR-0022) and tests that
// guard its runtime-config wiring and security posture.
package operatorconsole

import (
	"bytes"
	"os/exec"
	"testing"

	"gopkg.in/yaml.v3"
)

type envVar struct {
	Name  string `yaml:"name"`
	Value string `yaml:"value"`
}

type resourceList struct {
	CPU    string `yaml:"cpu"`
	Memory string `yaml:"memory"`
}

type resourceRequirements struct {
	Requests resourceList `yaml:"requests"`
	Limits   resourceList `yaml:"limits"`
}

type container struct {
	Name            string               `yaml:"name"`
	Image           string               `yaml:"image"`
	Env             []envVar             `yaml:"env"`
	Resources       resourceRequirements `yaml:"resources"`
	SecurityContext struct {
		AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
	} `yaml:"securityContext"`
}

type deployment struct {
	Kind string `yaml:"kind"`
	Spec struct {
		Selector struct {
			MatchLabels map[string]string `yaml:"matchLabels"`
		} `yaml:"selector"`
		Template struct {
			Metadata struct {
				Labels map[string]string `yaml:"labels"`
			} `yaml:"metadata"`
			Spec struct {
				SecurityContext struct {
					RunAsNonRoot *bool  `yaml:"runAsNonRoot"`
					RunAsUser    *int64 `yaml:"runAsUser"`
				} `yaml:"securityContext"`
				Containers []container `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

type service struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Selector map[string]string `yaml:"selector"`
		Ports    []struct {
			Port       int `yaml:"port"`
			TargetPort int `yaml:"targetPort"`
		} `yaml:"ports"`
	} `yaml:"spec"`
}

// renderTemplate runs `helm template` with the given --set overrides on top
// of the required baseline config values and returns the raw rendered
// manifest YAML (may contain multiple documents).
func renderTemplate(t *testing.T, extraSetArgs ...string) string {
	t.Helper()
	args := []string{"template", "operator-console", ".",
		"--set=config.hydraPublicUrl=https://hydra.example.com",
		"--set=config.hydraClientId=operator-console",
		"--set=config.redirectUri=https://console.example.com/auth/callback",
	}
	args = append(args, extraSetArgs...)
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\nstderr: %s", err, stderr.String())
	}
	return stdout.String()
}

// kindOf sniffs a rendered manifest document's `kind:` field with a loose
// unmarshal before attempting a strict-typed one - each doc in a multi-doc
// helm template render has a different shape, so trying every doc against
// every resource's typed struct produces real type-mismatch errors (e.g. a
// Deployment's map-shaped spec.selector unmarshaled into Service's
// map[string]string selector) that aren't test failures, just "wrong doc".
func kindOf(doc []byte) string {
	var probe struct {
		Kind string `yaml:"kind"`
	}
	_ = yaml.Unmarshal(doc, &probe)
	return probe.Kind
}

func renderDeployment(t *testing.T, extraSetArgs ...string) deployment {
	t.Helper()
	for _, doc := range bytes.Split([]byte(renderTemplate(t, extraSetArgs...)), []byte("\n---\n")) {
		if kindOf(doc) != "Deployment" {
			continue
		}
		var d deployment
		if err := yaml.Unmarshal(doc, &d); err != nil {
			t.Fatalf("unmarshal Deployment manifest: %v\nmanifest:\n%s", err, doc)
		}
		return d
	}
	t.Fatal("no Deployment found in rendered chart")
	return deployment{}
}

func renderService(t *testing.T, extraSetArgs ...string) service {
	t.Helper()
	for _, doc := range bytes.Split([]byte(renderTemplate(t, extraSetArgs...)), []byte("\n---\n")) {
		if kindOf(doc) != "Service" {
			continue
		}
		var s service
		if err := yaml.Unmarshal(doc, &s); err != nil {
			t.Fatalf("unmarshal Service manifest: %v\nmanifest:\n%s", err, doc)
		}
		return s
	}
	t.Fatal("no Service found in rendered chart")
	return service{}
}

// TestOperatorConsoleChart_ContainerUsesConfiguredImage guards basic templating
// correctness: the image repository/tag must actually come from values,
// not be hardcoded.
func TestOperatorConsoleChart_ContainerUsesConfiguredImage(t *testing.T) {
	d := renderDeployment(t, "--set=image.repository=example.com/operator-console", "--set=image.tag=v1.2.3")
	containers := d.Spec.Template.Spec.Containers
	if len(containers) != 1 {
		t.Fatalf("len(containers) = %d, want 1", len(containers))
	}
	if want := "example.com/operator-console:v1.2.3"; containers[0].Image != want {
		t.Fatalf("image = %q, want %q", containers[0].Image, want)
	}
}

// TestOperatorConsoleChart_PassesRuntimeConfigAsEnvVars guards the wiring
// between this chart's values and the delivery image's runtime-config
// entrypoint (deploy/images/operator-console/docker-entrypoint.d, ADR-0016): the
// OPERATOR_CONSOLE_* env vars the entrypoint reads must actually be set from
// this chart's config values.
func TestOperatorConsoleChart_PassesRuntimeConfigAsEnvVars(t *testing.T) {
	d := renderDeployment(t, "--set=config.apiBaseUrl=https://api.example.com")
	env := map[string]string{}
	for _, e := range d.Spec.Template.Spec.Containers[0].Env {
		env[e.Name] = e.Value
	}

	want := map[string]string{
		"OPERATOR_CONSOLE_HYDRA_PUBLIC_URL": "https://hydra.example.com",
		"OPERATOR_CONSOLE_HYDRA_CLIENT_ID":  "operator-console",
		"OPERATOR_CONSOLE_REDIRECT_URI":     "https://console.example.com/auth/callback",
		"OPERATOR_CONSOLE_API_BASE_URL":     "https://api.example.com",
	}
	for name, wantValue := range want {
		if got, ok := env[name]; !ok || got != wantValue {
			t.Errorf("env[%q] = %q (present=%v), want %q", name, got, ok, wantValue)
		}
	}
}

// TestOperatorConsoleChart_FailsTemplatingWhenHydraPublicURLMissing guards the
// same fail-fast convention as the entrypoint script itself
// (deploy/images/operator-console/entrypoint_test.go): a misconfigured deployment
// should be caught at `helm template`/install time, not as a crash-looping
// pod discovered later.
func TestOperatorConsoleChart_FailsTemplatingWhenHydraPublicURLMissing(t *testing.T) {
	cmd := exec.Command("helm", "template", "operator-console", ".",
		"--set=config.hydraClientId=operator-console",
		"--set=config.redirectUri=https://console.example.com/auth/callback",
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err == nil {
		t.Fatal("expected helm template to fail when config.hydraPublicUrl is unset, got success")
	}
}

// TestOperatorConsoleChart_RunsAsNonRoot guards this repo's general
// defense-in-depth posture (mirrored from the nodeagent chart) and matches
// the delivery image's own non-root default (deploy/images/operator-console/Dockerfile,
// the nginx user).
func TestOperatorConsoleChart_RunsAsNonRoot(t *testing.T) {
	d := renderDeployment(t)
	podSC := d.Spec.Template.Spec.SecurityContext
	if podSC.RunAsNonRoot == nil || !*podSC.RunAsNonRoot {
		t.Fatal("pod securityContext.runAsNonRoot is not true")
	}
	containerSC := d.Spec.Template.Spec.Containers[0].SecurityContext
	if containerSC.AllowPrivilegeEscalation == nil || *containerSC.AllowPrivilegeEscalation {
		t.Fatal("container securityContext.allowPrivilegeEscalation is not false")
	}
}

// TestOperatorConsoleChart_SetsResourceRequestsAndLimits guards the 2026-09-09
// resource-minimization architecture decision: every container must declare
// both requests (so the scheduler can bin-pack accurately) and limits (so a
// misbehaving container has a hard ceiling), never left to Kubernetes'
// unbounded default.
func TestOperatorConsoleChart_SetsResourceRequestsAndLimits(t *testing.T) {
	d := renderDeployment(t)
	res := d.Spec.Template.Spec.Containers[0].Resources
	if res.Requests.CPU == "" || res.Requests.Memory == "" {
		t.Fatalf("resources.requests not set: %+v", res.Requests)
	}
	if res.Limits.CPU == "" || res.Limits.Memory == "" {
		t.Fatalf("resources.limits not set: %+v", res.Limits)
	}
}

// TestOperatorConsoleChart_ServiceSelectsDeploymentPods guards that the Service
// this chart creates actually routes traffic to the Deployment's pods
// (matching selector/pod-template labels), not just that both resources
// exist independently.
func TestOperatorConsoleChart_ServiceSelectsDeploymentPods(t *testing.T) {
	d := renderDeployment(t)
	s := renderService(t)

	podLabels := d.Spec.Template.Metadata.Labels
	for k, v := range s.Spec.Selector {
		if podLabels[k] != v {
			t.Fatalf("service selector %s=%s does not match pod label %s=%q", k, v, k, podLabels[k])
		}
	}
	if len(s.Spec.Selector) == 0 {
		t.Fatal("service has no selector")
	}
}

// The delivery image's USER is the name "nginx": with only runAsNonRoot the
// kubelet cannot verify a non-numeric user and the Pod stays in
// CreateContainerConfigError, so the numeric uid must be pinned too.
func TestOperatorConsoleChart_PinsNumericUserForRunAsNonRoot(t *testing.T) {
	d := renderDeployment(t)
	uid := d.Spec.Template.Spec.SecurityContext.RunAsUser
	if uid == nil || *uid != 101 {
		t.Fatalf("pod securityContext.runAsUser = %v, want 101 (nginx)", uid)
	}
}

// The monitoring links (DES-24) and the platform API base reach the entrypoint
// as env vars; an unset value is passed as empty so the SPA hides the link.
func TestOperatorConsoleChart_PassesPlatformAPIAndMonitoringURLs(t *testing.T) {
	get := func(args ...string) map[string]string {
		env := map[string]string{}
		for _, e := range renderDeployment(t, args...).Spec.Template.Spec.Containers[0].Env {
			env[e.Name] = e.Value
		}
		return env
	}
	set := get(
		"--set=config.platformApiBaseUrl=https://platform.example.com",
		"--set=config.grafanaUrl=https://grafana.example.com",
		"--set=config.alertmanagerUrl=https://alertmanager.example.com",
		"--set=config.runbookUrl=https://docs.example.com/RUNBOOK",
	)
	for name, want := range map[string]string{
		"OPERATOR_CONSOLE_PLATFORM_API_BASE_URL": "https://platform.example.com",
		"OPERATOR_CONSOLE_GRAFANA_URL":           "https://grafana.example.com",
		"OPERATOR_CONSOLE_ALERTMANAGER_URL":      "https://alertmanager.example.com",
		"OPERATOR_CONSOLE_RUNBOOK_URL":           "https://docs.example.com/RUNBOOK",
	} {
		if set[name] != want {
			t.Errorf("env[%s] = %q, want %q", name, set[name], want)
		}
	}
	for _, name := range []string{"OPERATOR_CONSOLE_GRAFANA_URL", "OPERATOR_CONSOLE_ALERTMANAGER_URL", "OPERATOR_CONSOLE_RUNBOOK_URL"} {
		if v, ok := get()[name]; !ok || v != "" {
			t.Errorf("default env[%s] = %q (present=%v), want present and empty", name, v, ok)
		}
	}
}

// The Operator Console is internal-only: the Service must not reuse the Web
// Console's name, which the public Traefik routing binds to.
func TestOperatorConsoleChart_ServiceIsNotNamedLikeTheWebConsoleRoute(t *testing.T) {
	s := renderService(t)
	if s.Metadata.Name != "operator-console" {
		t.Fatalf("service name = %q, want operator-console", s.Metadata.Name)
	}
	if len(s.Spec.Ports) == 0 || s.Spec.Ports[0].TargetPort != 8080 {
		t.Fatalf("service ports = %+v, want targetPort 8080", s.Spec.Ports)
	}
}

func TestOperatorConsoleChart_PassesHydraIssuerOnlyWhenConfigured(t *testing.T) {
	find := func(args ...string) (string, bool) {
		for _, e := range renderDeployment(t, args...).Spec.Template.Spec.Containers[0].Env {
			if e.Name == "OPERATOR_CONSOLE_HYDRA_ISSUER" {
				return e.Value, true
			}
		}
		return "", false
	}
	if v, ok := find(); ok {
		t.Fatalf("OPERATOR_CONSOLE_HYDRA_ISSUER = %q, want it absent by default", v)
	}
	if v, ok := find("--set=config.hydraIssuer=https://hydra.internal:4444/"); !ok || v != "https://hydra.internal:4444/" {
		t.Fatalf("OPERATOR_CONSOLE_HYDRA_ISSUER = %q (present=%v), want https://hydra.internal:4444/", v, ok)
	}
}
