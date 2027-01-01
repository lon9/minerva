package clustervalues

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
)

const (
	libSh  = "../../../../deploy/infra/vultr/wire/lib.sh"
	charts = "../../../../deploy/helm"
)

// shell runs lib.sh, whose mc_workload_values wire.sh still uses.
func shell(t *testing.T, call string) string {
	t.Helper()
	// Read it from Go too: the test cache only tracks files the test process opens.
	if _, err := os.ReadFile(libSh); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", "-c", `set -euo pipefail; . `+libSh+`; `+call).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", call, err, out)
	}
	return string(out)
}

func parse(t *testing.T, doc []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := yaml.Unmarshal(doc, &m); err != nil {
		t.Fatalf("invalid YAML: %v\n%s", err, doc)
	}
	return m
}

func k3sInput() Input {
	return Input{
		ID: "w1", Arch: "arm64", Distribution: clusterconfig.DistributionK3s,
		TenantDomain: "mc.example.com", PlatformDomain: "mc.example.com",
	}
}

func mustRender(t *testing.T, in Input) map[string][]byte {
	t.Helper()
	files, err := Render(in)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	return files
}

func TestRender_MatchesTheShellVersionForTheSameInput(t *testing.T) {
	releases := strings.Fields(shell(t, `echo "$MC_WORKLOAD_OVERLAYS"`))
	files := mustRender(t, k3sInput())

	// Neither side may gain or lose a release unnoticed.
	var got []string
	for name := range files {
		got = append(got, name)
	}
	slices.Sort(got)
	want := slices.Clone(releases)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("releases = %v, want %v", got, want)
	}
	for _, name := range releases {
		t.Run(name, func(t *testing.T) {
			want := parse(t, []byte(shell(t, `mc_workload_values `+name+` mc.example.com w1 arm64`)))

			got := parse(t, files[name])

			if !reflect.DeepEqual(got, want) {
				t.Errorf("values differ\n got: %#v\nwant: %#v", got, want)
			}
		})
	}
}

func TestRender_MatchesTheShellVersionWithEgressPortLimits(t *testing.T) {
	in := k3sInput()
	in.EgressPortLimits = []EgressPortLimit{
		{CIDR: "203.0.113.1/32", Ports: []int{80, 443, 4222}},
		{CIDR: "203.0.113.2/32", Ports: []int{80, 443}},
	}
	want := parse(t, []byte(shell(t, `MC_EGRESS_PORT_LIMITS=$(mc_egress_port_limits 203.0.113.1 203.0.113.2)
mc_workload_values orchestrator mc.example.com w1 arm64`)))

	got := parse(t, mustRender(t, in)["orchestrator"])

	if !reflect.DeepEqual(got, want) {
		t.Errorf("values differ\n got: %#v\nwant: %#v", got, want)
	}
}

func TestEgressPortLimits_MatchTheShellVersionWithDedicatedClusters(t *testing.T) {
	platform := platformFile("203.0.113.1")
	platform.Storage = &DataCluster{PublicAddresses: addresses("203.0.113.20")}
	platform.NATS = &DataCluster{PublicAddresses: addresses("203.0.113.30")}
	in := k3sInput()
	in.EgressPortLimits = Inventory{Platform: platform,
		Clusters: map[string]Connection{"w1": {PublicAddresses: addresses("203.0.113.2")}}}.EgressPortLimits()
	want := parse(t, []byte(shell(t, `MC_STORAGE_IP=203.0.113.20 MC_NATS_IP=203.0.113.30 MC_NATS_CLIENT_PORT=4222
MC_EGRESS_PORT_LIMITS=$(mc_egress_port_limits 203.0.113.1 203.0.113.2)
mc_workload_values orchestrator mc.example.com w1 arm64`)))

	got := parse(t, mustRender(t, in)["orchestrator"])

	if !reflect.DeepEqual(got, want) {
		t.Errorf("values differ\n got: %#v\nwant: %#v", got, want)
	}
}

// The tenants' hostnames and the Platform's entry points are different domains in general. The
// shell version has one argument for both, so parity alone would not catch a swap.
func TestRender_KeepsTheTenantAndPlatformDomainsApart(t *testing.T) {
	in := k3sInput()
	in.TenantDomain, in.PlatformDomain = "tenants.test", "platform.test"

	files := mustRender(t, in)

	var tenant []string
	for name, doc := range files {
		for line := range strings.Lines(string(doc)) {
			if strings.Contains(line, "tenants.test") {
				tenant = append(tenant, name+": "+strings.TrimSpace(line))
			}
		}
	}
	if want := []string{"orchestrator: appsBaseDomain: w1.apps.tenants.test"}; !slices.Equal(tenant, want) {
		t.Errorf("the tenant domain appears in %q, want only %q", tenant, want)
	}
	orch := parse(t, files["orchestrator"])
	if got := orch["config"].(map[string]any)["gatewayURL"]; got != "https://api.platform.test" {
		t.Errorf("gatewayURL = %v", got)
	}
	if got := parse(t, files["traefik"])["publicDomain"]; got != "platform.test" {
		t.Errorf("publicDomain = %v", got)
	}
}

// servicePorts renders the real chart and returns the ports of its public Service.
func servicePorts(t *testing.T, values []byte) (string, []string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "traefik.yaml")
	if err := os.WriteFile(file, values, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("helm", "template", "traefik", charts+"/traefik", "--namespace", "traefik", "-f", file).CombinedOutput()
	if err != nil {
		t.Fatalf("the chart rejects the values: %v\n%s", err, out)
	}
	for _, doc := range strings.Split(string(out), "\n---") {
		var service struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Name string `yaml:"name"`
			} `yaml:"metadata"`
			Spec struct {
				Type  string `yaml:"type"`
				Ports []struct {
					Name string `yaml:"name"`
				} `yaml:"ports"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal([]byte(doc), &service); err != nil {
			t.Fatalf("%v\n%s", err, doc)
		}
		if service.Kind == "Service" && service.Metadata.Name == "traefik" {
			var ports []string
			for _, p := range service.Spec.Ports {
				ports = append(ports, p.Name)
			}
			slices.Sort(ports)
			return service.Spec.Type, ports
		}
	}
	t.Fatal("the chart renders no traefik Service")
	return "", nil
}

// Binding the node's ports is how a k3s cluster without servicelb publishes Traefik. How an
// existing cluster publishes it is the operator's to say (ADR-0147). The chart's default
// LoadBalancer would also publish the entry points that a workload cluster never offers outside,
// the plain-HTTP web among them, so those are taken off the Service.
func TestRender_AnExistingClusterPublishesOnlyTheTenantEntryPoints(t *testing.T) {
	in := k3sInput()
	in.Distribution = clusterconfig.DistributionExisting
	files := mustRender(t, in)

	serviceType, ports := servicePorts(t, files["traefik"])

	if serviceType != "LoadBalancer" || !slices.Equal(ports, []string{"apps", "appshttp"}) {
		t.Errorf("Service = %s %v, want the chart's LoadBalancer with apps and appshttp only", serviceType, ports)
	}
	got := parse(t, files["traefik"])
	upstream := got["traefik"].(map[string]any)
	for _, key := range []string{"service", "updateStrategy"} {
		if _, ok := upstream[key]; ok {
			t.Errorf("traefik.%s is set for an existing cluster", key)
		}
	}
	if strings.Contains(string(files["traefik"]), "hostPort") {
		t.Errorf("a host port is set for an existing cluster:\n%s", files["traefik"])
	}
	want := parse(t, mustRender(t, k3sInput())["traefik"])
	for _, key := range []string{"tracing", "volumes"} {
		if !reflect.DeepEqual(upstream[key], want["traefik"].(map[string]any)[key]) {
			t.Errorf("traefik.%s = %v, want what a k3s cluster gets", key, upstream[key])
		}
	}
	if got["publicDomain"] != want["publicDomain"] || !reflect.DeepEqual(got["webTLS"], want["webTLS"]) {
		t.Errorf("publicDomain or webTLS differ: %v", got)
	}
}

func TestRender_MarksEveryFileAsGenerated(t *testing.T) {
	for name, doc := range mustRender(t, k3sInput()) {
		if !strings.HasPrefix(string(doc), "# Generated by ") {
			t.Errorf("%s does not say it is generated:\n%s", name, doc)
		}
	}
}

func TestRender_RefusesIncompleteInput(t *testing.T) {
	for what, change := range map[string]func(*Input){
		"id":              func(in *Input) { in.ID = "" },
		"arch":            func(in *Input) { in.Arch = "" },
		"tenant domain":   func(in *Input) { in.TenantDomain = "" },
		"platform domain": func(in *Input) { in.PlatformDomain = "" },
		"distribution":    func(in *Input) { in.Distribution = "" },
		`"kubeadm"`:       func(in *Input) { in.Distribution = "kubeadm" },
	} {
		in := k3sInput()
		change(&in)

		if _, err := Render(in); err == nil || !strings.Contains(err.Error(), what) {
			t.Errorf("without the %s: error = %v", what, err)
		}
	}
}

func TestFromConfig_TakesBothDomains(t *testing.T) {
	cfg := clusterconfig.Config{
		ID: "w3", Arch: "amd64", Domain: "tenants.test", Distribution: clusterconfig.DistributionExisting,
		Platform: clusterconfig.Platform{Domain: "platform.test"},
	}

	got := FromConfig(cfg)

	want := Input{ID: "w3", Arch: "amd64", TenantDomain: "tenants.test", PlatformDomain: "platform.test", Distribution: clusterconfig.DistributionExisting}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("FromConfig = %+v, want %+v", got, want)
	}
}

// On the Platform's workload entry point S3 is served only when the object
// store shares the Platform's cluster; a separate Storage cluster has one
// entrance, the public one.
func TestRender_TheLogArchiveFollowsWhereS3Is(t *testing.T) {
	for name, tc := range map[string]struct {
		separate bool
		want     string
	}{
		"co-located": {false, "s3Endpoint: https://s3.mc.example.com:8002"},
		"separate":   {true, "s3Endpoint: https://s3.mc.example.com\n"},
	} {
		t.Run(name, func(t *testing.T) {
			in := k3sInput()
			in.SeparateStorage = tc.separate

			got := string(mustRender(t, in)["build-controller"])

			if !strings.Contains(got, tc.want) {
				t.Errorf("build-controller lacks %q:\n%s", tc.want, got)
			}
		})
	}
}

// Each entrance says which cluster the network has to open it on.
func TestPlatformEntrances_ServedByTheDedicatedClusters(t *testing.T) {
	var s3, nats []string
	for _, e := range PlatformEntrances(Dedicated{Storage: true, NATS: true}) {
		switch e.Name {
		case "s3":
			s3 = append(s3, e.On+" "+e.Address("p.test"))
		case "nats":
			nats = append(nats, e.On+" "+e.Address("p.test"))
		}
	}
	if !slices.Equal(s3, []string{"storage s3.p.test:443"}) || !slices.Equal(nats, []string{"nats nats.p.test:4222"}) {
		t.Errorf("s3 %v, nats %v", s3, nats)
	}
}

func TestPlatformEntrances_AreThePlatformsWithoutDedicatedClusters(t *testing.T) {
	for _, e := range PlatformEntrances(Dedicated{}) {
		if e.On != "platform" {
			t.Errorf("%s is on %q", e.Address("p.test"), e.On)
		}
	}
}

// join refuses to run over values that set what it generates, so wire.sh writes those into the
// generated layer of the tree join reads, <valuesDir>/<id>/.
func TestJoinAcceptsTheValuesDirectoryWireShWrites(t *testing.T) {
	dir := t.TempDir()
	shell(t, `for c in platform w1; do mkdir -p `+dir+`/$c; done
MC_GENERATED_DIR=`+dir+`/platform/generated mc_render_cluster platform `+dir+`/platform/values mc.example.com amd64 w1=amd64=https://issuer
MC_EGRESS_PORT_LIMITS=$(mc_egress_port_limits 203.0.113.1 203.0.113.2) MC_GENERATED_DIR=`+dir+`/w1/generated \
	mc_render_cluster w1 `+dir+`/w1/values mc.example.com amd64
MC_CLUSTER_CIDRS="203.0.113.1/32 203.0.113.2/32" MC_GENERATED_DIR=`+dir+`/nats/generated \
	mc_render_data_cluster nats nats `+dir+`/nats/values 10.0.0.1/32`)
	raw, err := os.ReadFile("../../../../deploy/dev/cluster/stack-values/kube-clusters.tsv")
	if err != nil {
		t.Fatal(err)
	}
	var releases []string
	for line := range strings.Lines(string(raw)) {
		if f := strings.Fields(line); len(f) >= 3 && !strings.HasPrefix(f[0], "#") {
			releases = append(releases, f[0])
		}
	}

	if err := PlatformLayerConflicts(dir, releases, false); err != nil {
		t.Errorf("the Platform's layers: %v", err)
	}
	if err := NATSLayerConflicts(dir); err != nil {
		t.Errorf("the NATS cluster's layers: %v", err)
	}
	if got := readFile(t, filepath.Join(dir, "nats", "generated", "nats-tenant.yaml")); !strings.Contains(string(got), "clusterClientCIDRs: [203.0.113.1/32, 203.0.113.2/32]") {
		t.Errorf("generated nats values = %s", got)
	}
	if err := EgressLimitConflicts(dir, "w1"); err != nil {
		t.Errorf("w1's layers: %v", err)
	}
	for _, file := range []string{"platform/generated/project-admin.yaml", "platform/generated/iam-admin.yaml",
		"platform/generated/" + releases[0] + ".yaml", "w1/generated/orchestrator.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, file)); err != nil {
			t.Error(err)
		}
	}
}
