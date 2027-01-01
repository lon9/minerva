// Package auditnetworkpolicies holds the K8s NetworkPolicy that closes off
// audit-writer's ingest gRPC port, and a test that guards it against accidental
// relaxation (docs/design/audit-log-design.md 3.1節「残存リスク」, ADR-0044 脅威モデル:
// the ingest bearer token crosses plaintext gRPC, so the port must be reachable
// only from the trusted system services that send events).
package auditnetworkpolicies

import (
	"bytes"
	"os/exec"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	ingestPort  = 9096
	metricsPort = 8087
)

type labelSelector struct {
	MatchLabels map[string]string `yaml:"matchLabels"`
}

type peer struct {
	PodSelector       *labelSelector `yaml:"podSelector"`
	NamespaceSelector *labelSelector `yaml:"namespaceSelector"`
	IPBlock           *struct {
		CIDR string `yaml:"cidr"`
	} `yaml:"ipBlock"`
}

type ingressRule struct {
	From  []peer `yaml:"from"`
	Ports []struct {
		Port     int    `yaml:"port"`
		Protocol string `yaml:"protocol"`
	} `yaml:"ports"`
}

type networkPolicy struct {
	Kind string `yaml:"kind"`
	Spec struct {
		PodSelector labelSelector `yaml:"podSelector"`
		PolicyTypes []string      `yaml:"policyTypes"`
		Ingress     []ingressRule `yaml:"ingress"`
	} `yaml:"spec"`
}

// helmTemplate renders the policy with extra helm arguments, returning the
// rendered manifest, or the error output when rendering fails.
func helmTemplate(t *testing.T, extraArgs ...string) (string, error) {
	t.Helper()
	args := append([]string{"template", "audit-network-policies", ".", "-s", "templates/audit-writer-ingest.yaml"}, extraArgs...)
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stderr.String(), err
	}
	return stdout.String(), nil
}

func renderPolicy(t *testing.T, extraArgs ...string) networkPolicy {
	t.Helper()
	manifest, err := helmTemplate(t, extraArgs...)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, manifest)
	}
	var np networkPolicy
	if err := yaml.Unmarshal([]byte(manifest), &np); err != nil {
		t.Fatalf("unmarshal rendered manifest: %v\nmanifest:\n%s", err, manifest)
	}
	return np
}

// ruleForPort returns the single ingress rule that opens the given TCP port.
func ruleForPort(t *testing.T, np networkPolicy, port int) ingressRule {
	t.Helper()
	var found []ingressRule
	for _, rule := range np.Spec.Ingress {
		for _, p := range rule.Ports {
			if p.Port == port {
				found = append(found, rule)
			}
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d ingress rules open port %d, want exactly 1", len(found), port)
	}
	return found[0]
}

// selectedNames returns "<namespace>/<app>" for every peer, failing the test on
// any peer that is not a non-empty Pod-label selector pinned to one namespace.
// A podSelector without a namespaceSelector only matches the policy's own
// namespace, so every cross-namespace sender would be blocked; a
// namespaceSelector without a podSelector would admit every Pod of it.
func selectedNames(t *testing.T, rule ingressRule) []string {
	t.Helper()
	var names []string
	for i, p := range rule.From {
		if p.IPBlock != nil {
			t.Fatalf("from[%d].ipBlock is set (%+v): an ipBlock would bypass the Pod-label-based closure", i, p.IPBlock)
		}
		if p.NamespaceSelector == nil || p.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] == "" {
			t.Fatalf("from[%d] has no kubernetes.io/metadata.name namespaceSelector; the peer would only match the policy's own namespace", i)
		}
		if p.PodSelector == nil || len(p.PodSelector.MatchLabels) == 0 {
			t.Fatalf("from[%d] has no podSelector labels; an empty selector matches every Pod in the namespace", i)
		}
		app := p.PodSelector.MatchLabels["app"]
		if app == "" {
			app = p.PodSelector.MatchLabels["app.kubernetes.io/name"]
		}
		names = append(names, p.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]+"/"+app)
	}
	return names
}

func TestIngestPolicy_TargetsAuditWriterPodsAndIsolatesIngress(t *testing.T) {
	// Act
	np := renderPolicy(t)

	// Assert
	if np.Kind != "NetworkPolicy" {
		t.Fatalf("kind = %q, want NetworkPolicy", np.Kind)
	}
	if got := np.Spec.PodSelector.MatchLabels["app.kubernetes.io/name"]; got != "audit-writer" {
		t.Fatalf("podSelector app.kubernetes.io/name = %q, want audit-writer", got)
	}
	// Without the Ingress policy type the ingress rules would not isolate anything.
	hasIngress := false
	for _, pt := range np.Spec.PolicyTypes {
		hasIngress = hasIngress || pt == "Ingress"
	}
	if !hasIngress {
		t.Fatalf("policyTypes = %v, want it to include Ingress", np.Spec.PolicyTypes)
	}
}

func TestIngestPolicy_AllowsTheIngestPortOnlyFromTheTrustedSenders(t *testing.T) {
	// Act
	np := renderPolicy(t)
	rule := ruleForPort(t, np, ingestPort)

	// Assert
	names := selectedNames(t, rule)
	// The exact list, so a source is only ever added on purpose.
	// deploy/dev/cluster/stack-values checks it covers what the releases render.
	want := map[string]bool{}
	for _, sender := range []string{
		"iam/iam-admin", "organization/organization-admin", "project/project-admin", "notification/notification-admin",
		"audit/audit-admin", "storage/storage-admin", "registry/registry-admin", "config/config-admin",
		"application/application-admin", "paas-system/application-webhook", "paas-system/orchestrator",
		"release/release-admin", "build/build-admin", "workloadobs/workloadobs-admin", "database/database-admin", "kv/kv-admin", "workspace/workspace-admin",
		"metering/metering-admin", "ai/ai-admin", "secret/secret-admin", "manifest/manifest-admin", "pubsub/pubsub-admin", "function/function-admin",
		"routing/routing-admin",
		"traefik/traefik", // workload clusters' orchestrators
	} {
		want[sender] = true
	}
	if len(names) != len(want) {
		t.Fatalf("ingest senders = %v, want exactly %d of them", names, len(want))
	}
	for _, n := range names {
		if !want[n] {
			t.Errorf("unexpected ingest sender %q", n)
		}
	}
	if len(rule.Ports) != 1 || rule.Ports[0].Protocol != "TCP" {
		t.Errorf("ingest rule ports = %+v, want exactly TCP/%d", rule.Ports, ingestPort)
	}
}

func TestIngestPolicy_AllowsTheMetricsPortOnlyFromPrometheus(t *testing.T) {
	// Act
	np := renderPolicy(t)
	rule := ruleForPort(t, np, metricsPort)

	// Assert
	if got := selectedNames(t, rule); len(got) != 1 || got[0] != "monitoring/prometheus" {
		t.Fatalf("metrics peers = %v, want exactly monitoring/prometheus", got)
	}
	if len(rule.Ports) != 1 || rule.Ports[0].Protocol != "TCP" {
		t.Errorf("metrics rule ports = %+v, want exactly TCP/%d", rule.Ports, metricsPort)
	}
}

func TestIngestPolicy_HasNoRuleThatOpensEveryPortOrEverySource(t *testing.T) {
	// Act
	np := renderPolicy(t)

	// Assert: an ingress rule with no `ports` allows all ports, and one with no
	// `from` allows all sources.
	if len(np.Spec.Ingress) != 2 {
		t.Fatalf("len(spec.ingress) = %d, want exactly the ingest and metrics rules", len(np.Spec.Ingress))
	}
	for i, rule := range np.Spec.Ingress {
		if len(rule.Ports) == 0 {
			t.Errorf("ingress[%d] has no ports: it would open every port", i)
		}
		if len(rule.From) == 0 {
			t.Errorf("ingress[%d] has no from: it would admit every source", i)
		}
	}
}

func TestIngestPolicy_AddsAPeerForANewSender(t *testing.T) {
	// Arrange: the procedure in docs/guides/RUNBOOK.md "Adding an ingest sender" is to
	// extend ingestSenders, so a new sender must appear as one more peer.
	senders := `ingestSenders=[{"namespace":"iam","podLabels":{"app":"iam-admin"}},{"namespace":"project","podLabels":{"app":"project-admin"}},{"namespace":"billing","podLabels":{"app":"billing"}}]`

	// Act
	np := renderPolicy(t, "--set-json", senders)

	// Assert
	names := selectedNames(t, ruleForPort(t, np, ingestPort))
	if len(names) != 3 || names[2] != "billing/billing" {
		t.Fatalf("ingest senders = %v, want iam/iam-admin, project/project-admin and billing/billing", names)
	}
}

func TestIngestPolicy_RefusesToRenderWithoutAnySender(t *testing.T) {
	// Act: an empty list would render `from: []`, which admits every source.
	out, err := helmTemplate(t, "--set-json", "ingestSenders=[]")

	// Assert
	if err == nil {
		t.Fatalf("helm template succeeded with no ingest senders; it must refuse rather than open the port:\n%s", out)
	}
}

func TestIngestPolicy_RefusesAnEmptyPrometheusOrTargetSelector(t *testing.T) {
	// Arrange: `--set key=null` deletes the default, and the selector then
	// renders empty. An empty Prometheus peer admits every Pod to the metrics
	// port; an empty target selects (and isolates) every Pod in the namespace.
	for _, key := range []string{"prometheus.podLabels", "auditWriterPodSelector"} {
		t.Run(key, func(t *testing.T) {
			// Act
			out, err := helmTemplate(t, "--set", key+"=null")

			// Assert
			if err == nil {
				t.Fatalf("helm template accepted %s=null; it renders an empty selector:\n%s", key, out)
			}
		})
	}
}

func TestIngestPolicy_RefusesASenderWithoutLabels(t *testing.T) {
	// Act: an empty selector matches every Pod in the namespace.
	out, err := helmTemplate(t, "--set-json", `ingestSenders=[{"namespace":"iam","podLabels":{}}]`)

	// Assert
	if err == nil {
		t.Fatalf("helm template accepted a sender with no labels; it would admit every Pod:\n%s", out)
	}
}

func TestIngestPolicy_RefusesASenderWithoutNamespace(t *testing.T) {
	// Act: without a namespace the peer only matches audit-writer's own
	// namespace, so the sender would be blocked on a real cluster.
	out, err := helmTemplate(t, "--set-json", `ingestSenders=[{"podLabels":{"app":"iam-admin"}}]`)

	// Assert
	if err == nil {
		t.Fatalf("helm template accepted a sender without a namespace:\n%s", out)
	}
}

func TestIngestPolicy_RefusesAPrometheusWithoutNamespace(t *testing.T) {
	// Act
	out, err := helmTemplate(t, "--set", "prometheus.namespace=null")

	// Assert
	if err == nil {
		t.Fatalf("helm template accepted a Prometheus peer without a namespace:\n%s", out)
	}
}

func TestIngestPolicy_DefaultSendersIncludeOrganizationAdmin(t *testing.T) {
	// Act: organization-admin sends audit events (ORGANIZATION_ADMIN_AUDIT_WRITER_ADDR).
	np := renderPolicy(t)

	// Assert
	names := selectedNames(t, ruleForPort(t, np, ingestPort))
	for _, n := range names {
		if n == "organization/organization-admin" {
			return
		}
	}
	t.Fatalf("default ingest senders = %v, want organization-admin among them", names)
}
