package wire_test

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const isolationCall = `mc_isolation_values mc.example.com 203.0.113.1 10.0.0.11 203.0.113.2 10.0.0.12 ` +
	`env-a peer.env-a.svc.cluster.local:8080 10.42.0.99:8080 fn-own env-b/fn-other`

type isolationValues struct {
	TenantNamespace string `yaml:"tenantNamespace"`
	Probes          []struct {
		Name   string `yaml:"name"`
		Host   string `yaml:"host"`
		Port   int    `yaml:"port"`
		Expect string `yaml:"expect"`
	} `yaml:"probes"`
	HTTPProbes []struct {
		URL          string `yaml:"url"`
		Host         string `yaml:"host"`
		ExpectStatus int    `yaml:"expectStatus"`
	} `yaml:"httpProbes"`
}

func renderIsolationValues(t *testing.T) (string, isolationValues, map[string]string) {
	t.Helper()
	raw := render(t, isolationCall)
	var v isolationValues
	if err := yaml.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("invalid YAML: %v\n%s", err, raw)
	}
	expect := map[string]string{}
	names := map[string]bool{}
	for _, p := range v.Probes {
		expect[net.JoinHostPort(p.Host, strconv.Itoa(p.Port))] = p.Expect
		if names[p.Name] {
			t.Errorf("two probes are called %q", p.Name)
		}
		names[p.Name] = true
	}
	return raw, v, expect
}

// The expected reachability of the Vultr environment's tenant isolation check (ADR-0081, SEC-018):
// of the Platform node only the public ports of its public address, and of the tenant's own node
// nothing on the control ports.
func TestIsolationValuesExpectOnlyThePublicSurfaceToBeReachable(t *testing.T) {
	// Act
	_, v, got := renderIsolationValues(t)

	// Assert
	want := map[string]string{
		"203.0.113.1:80": "open", "203.0.113.1:443": "open", "203.0.113.1:4222": "open",
		"203.0.113.1:6443": "closed", "203.0.113.1:8002": "closed",
		"10.0.0.11:80": "closed", "10.0.0.11:443": "closed", "10.0.0.11:4222": "closed",
		"10.0.0.11:6443": "closed", "10.0.0.11:8002": "closed",
		"203.0.113.2:6443": "closed", "203.0.113.2:10250": "closed",
		"10.0.0.12:6443": "closed", "10.0.0.12:10250": "closed",
		"kubernetes.default.svc.cluster.local:443":         "closed",
		"traefik-internal.traefik.svc.cluster.local:8001":  "closed",
		"prometheus.monitoring.svc.cluster.local:9090":     "closed",
		"victorialogs.monitoring.svc.cluster.local:9428":   "closed",
		"traefik-metrics.traefik.svc.cluster.local:9100":   "closed",
		"traefik.traefik.svc.cluster.local:8002":           "closed",
		"alertmanager.monitoring.svc.cluster.local:9093":   "closed",
		"workload-auth.paas-system.svc.cluster.local:8117": "closed",
		"api.mc.example.com:443":                           "open",
		"s3.mc.example.com:443":                            "open",
		"1.1.1.1:443":                                      "open",
		"peer.env-a.svc.cluster.local:8080":                "open",
		"10.42.0.99:8080":                                  "closed",
	}
	for target, expect := range want {
		if got[target] != expect {
			t.Errorf("%s: expect %q, want %q", target, got[target], expect)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d targets, want %d: %v", len(got), len(want), got)
	}
	if v.TenantNamespace != "env-a" {
		t.Errorf("tenantNamespace = %q", v.TenantNamespace)
	}
}

// The VPC address output may be empty (Phase 1c). A closed probe of an empty host passes without
// testing anything, so those probes are left out.
func TestIsolationValuesLeaveOutProbesOfAnEmptyVPCAddress(t *testing.T) {
	// Act
	doc := render(t, `mc_isolation_values mc.example.com 203.0.113.1 "" 203.0.113.2 "" env-a peer:8080 10.42.0.99:8080 fn-own env-b/fn-other`)

	// Assert
	probes := parse(t, doc)["probes"].([]any)
	hosts := map[string]bool{}
	for _, p := range probes {
		host, _ := p.(map[string]any)["host"].(string)
		if host == "" {
			t.Errorf("probe without a host: %v", p)
		}
		hosts[host] = true
	}
	if !hosts["203.0.113.1"] || !hosts["203.0.113.2"] {
		t.Errorf("the public addresses must still be probed: %v", hosts)
	}
}

// A closed probe of a name or port that does not exist passes without testing anything, so the
// cluster names must be Services the real charts render, on the Service's own port.
func TestIsolationValuesProbeServicesThatTheChartsRender(t *testing.T) {
	// Arrange
	ports := map[string][]int{}
	overlay := overlayFile(t, render(t, `mc_workload_values traefik mc.example.com w1 amd64`))
	for release, args := range map[string][]string{
		"traefik":       {"-n", "traefik", "-f", "../../../dev/cluster/stack-values/traefik.yaml", "-f", "../values/traefik.yaml", "-f", overlay},
		"prometheus":    {"-n", "monitoring", "-f", "../../../dev/cluster/stack-values/prometheus.yaml"},
		"victorialogs":  {"-n", "monitoring", "-f", "../../../dev/cluster/stack-values/victorialogs.yaml"},
		"workload-auth": {"-n", "paas-system", "-f", "../../../dev/cluster/stack-values/workload-auth.yaml"},
	} {
		out, err := exec.Command("helm", append([]string{"template", release, "../../../helm/" + release}, args...)...).Output()
		if err != nil {
			t.Fatalf("helm template %s: %v", release, err)
		}
		for _, doc := range docs(t, string(out)) {
			if doc["kind"] != "Service" {
				continue
			}
			name := doc["metadata"].(map[string]any)["name"].(string) + "." + args[1] + ".svc.cluster.local"
			for _, p := range doc["spec"].(map[string]any)["ports"].([]any) {
				ports[name] = append(ports[name], p.(map[string]any)["port"].(int))
			}
		}
	}

	// Act
	_, v, _ := renderIsolationValues(t)

	// Assert
	checked := 0
	for _, p := range v.Probes {
		if !strings.HasSuffix(p.Host, ".svc.cluster.local") || strings.HasPrefix(p.Host, "kubernetes.default.") || strings.Contains(p.Host, ".env-") {
			continue
		}
		checked++
		if !slices.Contains(ports[p.Host], p.Port) {
			t.Errorf("%s:%d is not a Service port the charts render (%v)", p.Host, p.Port, ports[p.Host])
		}
	}
	if checked != 7 {
		t.Errorf("checked %d chart Services, want 7", checked)
	}
	const gateway = "traefik-fn-internal.traefik.svc.cluster.local"
	for _, p := range v.HTTPProbes {
		if p.URL != "http://"+gateway+":80/" || !slices.Contains(ports[gateway], 80) {
			t.Errorf("HTTP probe URL %s does not use the gateway Service's port %v", p.URL, ports[gateway])
		}
	}
}

// ADR-0111: through the shared internal entryPoint a tenant reaches its own Functions only.
func TestIsolationValuesAdmitOnlyTheOwnFunctionHost(t *testing.T) {
	// Act
	raw, v, _ := renderIsolationValues(t)

	// Assert
	got := map[string]int{}
	for _, p := range v.HTTPProbes {
		got[p.Host] = p.ExpectStatus
	}
	if len(got) != 2 || got["fn-own.env-a.svc"] != 200 || got["fn-other.env-b.svc"] != 403 {
		t.Errorf("HTTP probes = %v", got)
	}
	// The chart accepts the file as it is.
	out, err := exec.Command("helm", "template", "check", "../../../helm/tenant-isolation-check", "-f", overlayFile(t, raw)).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
}

func TestIsolationValuesStepWritesTheFileAndRefusesBadTargets(t *testing.T) {
	// Arrange
	mustRead(t, "wire.sh")
	state := t.TempDir()
	script := `. ./wire.sh
node() { case "$1/$2" in platform/ip) echo 203.0.113.1 ;; platform/private_ip) echo 10.0.0.11 ;; w1/ip) echo 203.0.113.2 ;; w1/private_ip) echo 10.0.0.12 ;; *) return 1 ;; esac; }
STATE=$STATE_DIR PD=mc.example.com IDS="w1"
step_isolation_values "$@"`
	run := func(args ...string) (string, error) {
		cmd := exec.Command("bash", append([]string{"-c", script, "bash"}, args...)...)
		cmd.Env = append(os.Environ(), "STATE_DIR="+state)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	// Act
	out, err := run("w1", "env-a", "peer:8080", "10.42.0.99:8080", "fn-own", "env-b/fn-other")

	// Assert
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	file := filepath.Join(state, "work", "w1", "tenant-isolation-check.yaml")
	if !strings.Contains(mustRead(t, file), "203.0.113.2") || !strings.Contains(out, file) {
		t.Errorf("the file must hold w1's address and be named in the output:\n%s", out)
	}
	for name, bad := range map[string][]string{
		"missing argument":                   {"w1", "env-a", "peer:8080", "10.42.0.99:8080", "fn-own"},
		"unknown cluster":                    {"w9", "env-a", "peer:8080", "10.42.0.99:8080", "fn-own", "env-b/fn-other"},
		"the Platform runs no tenants":       {"platform", "env-a", "peer:8080", "10.42.0.99:8080", "fn-own", "env-b/fn-other"},
		"target without a port":              {"w1", "env-a", "peer", "10.42.0.99:8080", "fn-own", "env-b/fn-other"},
		"other function without a Namespace": {"w1", "env-a", "peer:8080", "10.42.0.99:8080", "fn-own", "fn-other"},
		"other function in the same one":     {"w1", "env-a", "peer:8080", "10.42.0.99:8080", "fn-own", "env-a/fn-other"},
	} {
		if out, err := run(bad...); err == nil {
			t.Errorf("%s: accepted\n%s", name, out)
		}
	}
}
