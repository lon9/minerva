// Package webconsole holds the Helm chart for the Web Console (Tenant
// Console) delivery Deployment/Service (web-console-implementation-todo.md
// Phase 5) and a test that guards its runtime-config wiring and security
// posture.
package webconsole

import (
	"bytes"
	"os/exec"
	"strings"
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
	args := []string{"template", "web-console", ".",
		"--set=config.hydraPublicUrl=https://hydra.example.com",
		"--set=config.hydraClientId=web-console",
		"--set=config.redirectUri=https://console.example.com/auth/callback",
		"--set=networkPolicy.traefikNamespace=traefik",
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

// TestWebConsoleChart_ContainerUsesConfiguredImage guards basic templating
// correctness: the image repository/tag must actually come from values,
// not be hardcoded.
func TestWebConsoleChart_ContainerUsesConfiguredImage(t *testing.T) {
	d := renderDeployment(t, "--set=image.repository=example.com/web-console", "--set=image.tag=v1.2.3")
	containers := d.Spec.Template.Spec.Containers
	if len(containers) != 1 {
		t.Fatalf("len(containers) = %d, want 1", len(containers))
	}
	if want := "example.com/web-console:v1.2.3"; containers[0].Image != want {
		t.Fatalf("image = %q, want %q", containers[0].Image, want)
	}
}

// TestWebConsoleChart_PassesRuntimeConfigAsEnvVars guards the wiring
// between this chart's values and the delivery image's runtime-config
// entrypoint (deploy/images/web-console/docker-entrypoint.d, ADR-0016): the
// WEB_CONSOLE_* env vars the entrypoint reads must actually be set from
// this chart's config values.
func TestWebConsoleChart_PassesRuntimeConfigAsEnvVars(t *testing.T) {
	d := renderDeployment(t, "--set=config.apiBaseUrl=https://api.example.com")
	env := map[string]string{}
	for _, e := range d.Spec.Template.Spec.Containers[0].Env {
		env[e.Name] = e.Value
	}

	want := map[string]string{
		"WEB_CONSOLE_HYDRA_PUBLIC_URL": "https://hydra.example.com",
		"WEB_CONSOLE_HYDRA_CLIENT_ID":  "web-console",
		"WEB_CONSOLE_REDIRECT_URI":     "https://console.example.com/auth/callback",
		"WEB_CONSOLE_API_BASE_URL":     "https://api.example.com",
	}
	for name, wantValue := range want {
		if got, ok := env[name]; !ok || got != wantValue {
			t.Errorf("env[%q] = %q (present=%v), want %q", name, got, ok, wantValue)
		}
	}
}

// TestWebConsoleChart_FailsTemplatingWhenHydraPublicURLMissing guards the
// same fail-fast convention as the entrypoint script itself
// (deploy/images/web-console/entrypoint_test.go): a misconfigured deployment
// should be caught at `helm template`/install time, not as a crash-looping
// pod discovered later.
func TestWebConsoleChart_FailsTemplatingWhenHydraPublicURLMissing(t *testing.T) {
	cmd := exec.Command("helm", "template", "web-console", ".",
		"--set=config.hydraClientId=web-console",
		"--set=config.redirectUri=https://console.example.com/auth/callback",
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err == nil {
		t.Fatal("expected helm template to fail when config.hydraPublicUrl is unset, got success")
	}
}

// TestWebConsoleChart_RunsAsNonRoot guards this repo's general
// defense-in-depth posture (mirrored from the nodeagent chart) and matches
// the delivery image's own non-root default (deploy/images/web-console/Dockerfile,
// the nginx user).
func TestWebConsoleChart_RunsAsNonRoot(t *testing.T) {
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

// TestWebConsoleChart_SetsResourceRequestsAndLimits guards the 2026-09-09
// resource-minimization architecture decision: every container must declare
// both requests (so the scheduler can bin-pack accurately) and limits (so a
// misbehaving container has a hard ceiling), never left to Kubernetes'
// unbounded default.
func TestWebConsoleChart_SetsResourceRequestsAndLimits(t *testing.T) {
	d := renderDeployment(t)
	res := d.Spec.Template.Spec.Containers[0].Resources
	if res.Requests.CPU == "" || res.Requests.Memory == "" {
		t.Fatalf("resources.requests not set: %+v", res.Requests)
	}
	if res.Limits.CPU == "" || res.Limits.Memory == "" {
		t.Fatalf("resources.limits not set: %+v", res.Limits)
	}
}

// TestWebConsoleChart_ServiceSelectsDeploymentPods guards that the Service
// this chart creates actually routes traffic to the Deployment's pods
// (matching selector/pod-template labels), not just that both resources
// exist independently.
func TestWebConsoleChart_ServiceSelectsDeploymentPods(t *testing.T) {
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

// TestWebConsoleChart_ServiceDefaultNameMatchesTraefikRouting guards the
// binding this chart is meant to satisfy: deploy/helm/traefik/dynamic/routers.yml's
// "web-console-static" service currently points at a placeholder cluster-DNS
// URL for exactly this Service name (web-console-implementation-todo.md
// Phase 5's note to update it once a real chart exists). Renaming the
// default here without updating routers.yml would silently break that
// binding.
func TestWebConsoleChart_ServiceDefaultNameMatchesTraefikRouting(t *testing.T) {
	s := renderService(t)
	if want := "web-console-static"; s.Metadata.Name != want {
		t.Fatalf("service name = %q, want %q (see deploy/helm/traefik/dynamic/routers.yml)", s.Metadata.Name, want)
	}
	if len(s.Spec.Ports) == 0 {
		t.Fatal("service has no ports")
	}
	if s.Spec.Ports[0].TargetPort != 8080 {
		t.Fatalf("service targetPort = %d, want 8080 (the image's listen port)", s.Spec.Ports[0].TargetPort)
	}
}

// The Console's CSP connect-src (ADR-0101) must name the S3 origin the Storage
// Service hands out; the chart passes the operator's list to the entrypoint as
// one space-separated variable, and sets nothing when the list is empty.
func TestWebConsoleChart_PassesCSPConnectSrcExtrasAsOneSpaceSeparatedVariable(t *testing.T) {
	d := renderDeployment(t,
		"--set=config.cspConnectSrcExtra[0]=https://s3.example.com",
		"--set=config.cspConnectSrcExtra[1]=https://other.example.com:9000",
	)

	var got string
	for _, e := range d.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "WEB_CONSOLE_CSP_CONNECT_SRC_EXTRA" {
			got = e.Value
		}
	}

	if want := "https://s3.example.com https://other.example.com:9000"; got != want {
		t.Fatalf("WEB_CONSOLE_CSP_CONNECT_SRC_EXTRA = %q, want %q", got, want)
	}
}

func TestWebConsoleChart_OmitsTheCSPVariableWhenNoExtraOriginsAreConfigured(t *testing.T) {
	d := renderDeployment(t)

	for _, e := range d.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "WEB_CONSOLE_CSP_CONNECT_SRC_EXTRA" {
			t.Fatalf("WEB_CONSOLE_CSP_CONNECT_SRC_EXTRA = %q, want it absent by default", e.Value)
		}
	}
}

// The delivery image's USER is the name "nginx": with only runAsNonRoot the
// kubelet cannot verify a non-numeric user and the Pod stays in
// CreateContainerConfigError, so the numeric uid must be pinned too.
func TestWebConsoleChart_PinsNumericUserForRunAsNonRoot(t *testing.T) {
	d := renderDeployment(t)
	uid := d.Spec.Template.Spec.SecurityContext.RunAsUser
	if uid == nil || *uid != 101 {
		t.Fatalf("pod securityContext.runAsUser = %v, want 101 (nginx)", uid)
	}
}

func TestWebConsoleChart_PassesHydraIssuerOnlyWhenConfigured(t *testing.T) {
	find := func(args ...string) (string, bool) {
		for _, e := range renderDeployment(t, args...).Spec.Template.Spec.Containers[0].Env {
			if e.Name == "WEB_CONSOLE_HYDRA_ISSUER" {
				return e.Value, true
			}
		}
		return "", false
	}

	if v, ok := find(); ok {
		t.Fatalf("WEB_CONSOLE_HYDRA_ISSUER = %q, want it absent by default", v)
	}
	if v, ok := find("--set=config.hydraIssuer=https://hydra.internal:4444/"); !ok || v != "https://hydra.internal:4444/" {
		t.Fatalf("WEB_CONSOLE_HYDRA_ISSUER = %q (present=%v), want https://hydra.internal:4444/", v, ok)
	}
}

// The SPA is served only through Traefik; nothing else in the cluster has a reason to reach it (IMP-03).
func TestWebConsoleChart_NetworkPolicyAdmitsOnlyTraefikOnHTTP(t *testing.T) {
	out := renderTemplate(t)
	for _, want := range []string{"kind: NetworkPolicy", "kubernetes.io/metadata.name: \"traefik\"", "port: http"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered output lacks %q", want)
		}
	}
}

func TestWebConsoleChart_FailsTemplatingWithoutTheTraefikNamespace(t *testing.T) {
	cmd := exec.Command("helm", "template", "web-console", ".",
		"--set=config.hydraPublicUrl=https://hydra.example.com",
		"--set=config.hydraClientId=web-console",
		"--set=config.redirectUri=https://console.example.com/auth/callback")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err == nil {
		t.Fatal("helm template succeeded without networkPolicy.traefikNamespace")
	}
	if !strings.Contains(stderr.String(), "networkPolicy.traefikNamespace is required") {
		t.Errorf("error does not name networkPolicy.traefikNamespace:\n%s", stderr.String())
	}
}

// WEB_CONSOLE_APPS_PUBLIC_PORT is set only when config.appsPublicPort is, so
// the default (standard 443) leaves the Console's workload URLs port-less.
func TestWebConsoleChart_PassesAppsPublicPortOnlyWhenSet(t *testing.T) {
	find := func(args ...string) (string, bool) {
		for _, e := range renderDeployment(t, args...).Spec.Template.Spec.Containers[0].Env {
			if e.Name == "WEB_CONSOLE_APPS_PUBLIC_PORT" {
				return e.Value, true
			}
		}
		return "", false
	}

	if v, ok := find(); ok {
		t.Fatalf("WEB_CONSOLE_APPS_PUBLIC_PORT = %q, want it absent by default", v)
	}
	if v, ok := find("--set-string=config.appsPublicPort=8443"); !ok || v != "8443" {
		t.Fatalf("WEB_CONSOLE_APPS_PUBLIC_PORT = %q (present=%v), want 8443", v, ok)
	}
}
