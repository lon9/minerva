// Package natstenantchart holds the Helm chart that deploys the Tenant NATS
// cluster (ADR-0106: operator mode, one Account per Project) and a test that
// guards the settings the cluster's safety depends on.
package natstenantchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"image.repository":          "registry.example/nats",
	"image.tag":                 "2.11.0-alpine",
	"authSecretName":            "nats-tenant-auth",
	"storage.size":              "20Gi",
	"storage.storageClassName":  "fast",
	"tls.secretName":            "nats-tenant-tls",
	"reloader.image.repository": "registry.example/nats-server-config-reloader",
	"reloader.image.tag":        "0.25.0",
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name        string            `yaml:"name"`
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	Data map[string]string `yaml:"data"`
	Spec struct {
		Replicas int `yaml:"replicas"`
		Ingress  []struct {
			From  []map[string]any `yaml:"from"`
			Ports []struct {
				Port int `yaml:"port"`
			} `yaml:"ports"`
		} `yaml:"ingress"`
		ClusterIP   string   `yaml:"clusterIP"`
		Type        string   `yaml:"type"`
		LBSources   []string `yaml:"loadBalancerSourceRanges"`
		ServiceName string   `yaml:"serviceName"`
		Ports       []struct {
			Name string `yaml:"name"`
			Port int    `yaml:"port"`
		} `yaml:"ports"`
		VolumeClaimTemplates []struct {
			Spec struct {
				StorageClassName string `yaml:"storageClassName"`
				Resources        struct {
					Requests map[string]string `yaml:"requests"`
				} `yaml:"resources"`
			} `yaml:"spec"`
		} `yaml:"volumeClaimTemplates"`
		Template struct {
			Metadata struct {
				Annotations map[string]string `yaml:"annotations"`
			} `yaml:"metadata"`
			Spec struct {
				ShareProcessNamespace *bool `yaml:"shareProcessNamespace"`
				SecurityContext       struct {
					RunAsNonRoot *bool `yaml:"runAsNonRoot"`
				} `yaml:"securityContext"`
				Containers []struct {
					Name    string   `yaml:"name"`
					Image   string   `yaml:"image"`
					Command []string `yaml:"command"`
					Args    []string `yaml:"args"`
					Ports   []struct {
						Name     string `yaml:"name"`
						HostPort int    `yaml:"hostPort"`
					} `yaml:"ports"`
					VolumeMounts []struct {
						Name      string `yaml:"name"`
						MountPath string `yaml:"mountPath"`
						ReadOnly  bool   `yaml:"readOnly"`
					} `yaml:"volumeMounts"`
					SecurityContext struct {
						AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
						ReadOnlyRootFilesystem   *bool `yaml:"readOnlyRootFilesystem"`
					} `yaml:"securityContext"`
				} `yaml:"containers"`
				Volumes []struct {
					Name   string `yaml:"name"`
					Secret *struct {
						SecretName string `yaml:"secretName"`
					} `yaml:"secret"`
				} `yaml:"volumes"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "nats-tenant", ".", "--namespace", "pubsub"}
	for k, v := range sets {
		args = append(args, "--set", k+"="+v)
	}
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stderr.String(), err
	}
	return stdout.String(), nil
}

func baseSets() map[string]string {
	out := make(map[string]string, len(requiredSets))
	for k, v := range requiredSets {
		out[k] = v
	}
	return out
}

func render(t *testing.T, sets map[string]string) []k8sObject {
	t.Helper()
	out, err := helmTemplate(sets)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	var objs []k8sObject
	for _, doc := range strings.Split(out, "\n---") {
		if strings.TrimSpace(doc) == "" {
			continue
		}
		var o k8sObject
		if err := yaml.Unmarshal([]byte(doc), &o); err != nil {
			t.Fatalf("unmarshal %q: %v", doc, err)
		}
		if o.Kind != "" {
			objs = append(objs, o)
		}
	}
	return objs
}

func find(t *testing.T, objs []k8sObject, kind string) k8sObject {
	t.Helper()
	for _, o := range objs {
		if o.Kind == kind {
			return o
		}
	}
	t.Fatalf("no %s rendered", kind)
	return k8sObject{}
}

func TestFailsWithoutEachRequiredValue(t *testing.T) {
	for key := range requiredSets {
		t.Run(key, func(t *testing.T) {
			// Arrange
			sets := baseSets()
			delete(sets, key)

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatalf("rendered without %s", key)
			}
			if !strings.Contains(out, "required") {
				t.Errorf("error does not explain the missing value: %s", out)
			}
		})
	}
}

func TestRunsThreeReplicasByDefaultWithPersistentStorage(t *testing.T) {
	// Arrange / Act
	sts := find(t, render(t, baseSets()), "StatefulSet")

	// Assert
	if sts.Spec.Replicas != 3 {
		t.Errorf("replicas = %d, want 3: JetStream R3 streams need a 3-node quorum (ADR-0090)", sts.Spec.Replicas)
	}
	if len(sts.Spec.VolumeClaimTemplates) != 1 {
		t.Fatalf("want one volumeClaimTemplate for the JetStream store and JWT resolver, got %d", len(sts.Spec.VolumeClaimTemplates))
	}
	claim := sts.Spec.VolumeClaimTemplates[0].Spec
	if claim.Resources.Requests["storage"] != "20Gi" || claim.StorageClassName != "fast" {
		t.Errorf("claim = %+v, want 20Gi on class fast", claim)
	}
}

func TestConfigKeepsJetStreamDurableAndResolverDeletable(t *testing.T) {
	// Arrange / Act
	conf := find(t, render(t, baseSets()), "ConfigMap").Data["nats.conf"]

	// Assert
	for _, want := range []string{
		"sync_interval: always", // acknowledged messages must survive a crash (ADR-0045 Decision 2)
		"allow_delete: true",    // PurgeProject removes Accounts (ADR-0106)
		"type: full",
		// nats-server joins an include path onto the config's directory even
		// when it is absolute (real kind cluster, 2026-10-12), so the path
		// must be relative to /etc/nats-config.
		`include "../nats-auth/auth.conf"`,
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("nats.conf is missing %q:\n%s", want, conf)
		}
	}
}

func TestRoutesNameEveryReplicaThroughTheHeadlessService(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	conf := find(t, objs, "ConfigMap").Data["nats.conf"]

	// Assert
	for _, i := range []string{"0", "1", "2"} {
		want := "nats://nats-tenant-" + i + ".nats-tenant-headless.pubsub.svc:6222"
		if !strings.Contains(conf, want) {
			t.Errorf("route %q missing:\n%s", want, conf)
		}
	}
	var headless bool
	for _, o := range objs {
		if o.Kind == "Service" && o.Spec.ClusterIP == "None" {
			headless = true
		}
	}
	if !headless {
		t.Error("a headless Service is needed for stable per-pod DNS names")
	}
}

func TestAuthMaterialComesFromAnExistingSecretReadOnly(t *testing.T) {
	// Arrange / Act
	spec := find(t, render(t, baseSets()), "StatefulSet").Spec.Template.Spec

	// Assert
	var vol bool
	for _, v := range spec.Volumes {
		if v.Secret != nil && v.Secret.SecretName == "nats-tenant-auth" {
			vol = true
		}
	}
	var ro bool
	for _, m := range spec.Containers[0].VolumeMounts {
		if m.MountPath == "/etc/nats-auth" {
			ro = m.ReadOnly
		}
	}
	if !vol || !ro {
		t.Errorf("operator JWT / system account material must be a read-only mount of the existing Secret (volume=%v ro=%v)", vol, ro)
	}
}

func TestRunsNonRootWithReadOnlyRootFilesystem(t *testing.T) {
	// Arrange / Act
	spec := find(t, render(t, baseSets()), "StatefulSet").Spec.Template.Spec
	c := spec.Containers[0]

	// Assert
	if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
		t.Error("pod must set runAsNonRoot")
	}
	if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Error("container must disable privilege escalation")
	}
	if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
		t.Error("container must use a read-only root filesystem")
	}
}

func TestClientTLSIsOnlyOffWhenInsecureIsExplicitlyAllowed(t *testing.T) {
	// Arrange
	on := find(t, render(t, baseSets()), "ConfigMap").Data["nats.conf"]
	sets := baseSets()
	delete(sets, "tls.secretName")
	sets["tls.allowInsecure"] = "true"

	// Act
	off := find(t, render(t, sets), "ConfigMap").Data["nats.conf"]

	// Assert
	if !strings.Contains(on, "tls {") || !strings.Contains(on, "/etc/nats-tls/tls.crt") {
		t.Errorf("TLS block missing when tls.secretName is set:\n%s", on)
	}
	if strings.Contains(off, "tls {") {
		t.Error("TLS block must be absent when tls.allowInsecure replaces the secret")
	}
}

func TestInsecureFlagCannotBeCombinedWithASecret(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["tls.allowInsecure"] = "true"

	// Act
	_, err := helmTemplate(sets)

	// Assert
	if err == nil {
		t.Fatal("rendered with both tls.secretName and tls.allowInsecure")
	}
}

// Traefik routes the public NATS port by SNI (ADR-0046 Decision 6), so a Tenant
// client must be able to open with TLS first. "auto" also keeps accepting the
// INFO-first clients inside the cluster (pubsub-admin).
func TestClientTLSAcceptsTLSFirstClientsWithoutBreakingInfoFirstOnes(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["tls.secretName"] = "nats-tenant-tls"

	// Act
	conf := find(t, render(t, sets), "ConfigMap").Data["nats.conf"]

	// Assert
	if !strings.Contains(conf, "handshake_first: auto") {
		t.Errorf("tls block lacks handshake_first: auto:\n%s", conf)
	}
}

func ingressPorts(rule struct {
	From  []map[string]any `yaml:"from"`
	Ports []struct {
		Port int `yaml:"port"`
	} `yaml:"ports"`
}) []int {
	var ports []int
	for _, p := range rule.Ports {
		ports = append(ports, p.Port)
	}
	return ports
}

func TestNetworkPolicyLimitsRoutesAndMonitorToPeersAndAdmin(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.clientFrom[0].namespaceSelector.matchLabels.kubernetes\\.io/metadata\\.name"] = "traefik"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	byPort := map[int]int{}
	for _, rule := range np.Spec.Ingress {
		for _, p := range ingressPorts(rule) {
			byPort[p] = len(rule.From)
		}
	}
	if byPort[4222] != 2 {
		t.Errorf("client port 4222 must admit only the configured peers and pubsub-admin, got %v", byPort)
	}
	for _, p := range []int{6222, 8222} {
		if byPort[p] != 2 {
			t.Errorf("port %d must admit only nats-tenant pods and pubsub-admin, got %v", p, byPort)
		}
	}
}

func TestNetworkPolicyCanBeDisabled(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.enabled"] = "false"

	// Act
	objs := render(t, sets)

	// Assert
	for _, o := range objs {
		if o.Kind == "NetworkPolicy" {
			t.Fatal("NetworkPolicy rendered although disabled")
		}
	}
}

// A lone server that lists itself as its only route waits for routing forever, so
// JetStream never gets a meta leader (real kind cluster, 2026-10-30: every API call
// answered 503 "JetStream system temporarily unavailable").
func TestSingleReplicaRunsStandaloneWithoutAClusterBlock(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["replicas"] = "1"

	// Act
	conf := find(t, render(t, sets), "ConfigMap").Data["nats.conf"]

	// Assert
	if strings.Contains(conf, "cluster {") || strings.Contains(conf, "routes:") {
		t.Errorf("a single replica must not define a cluster:\n%s", conf)
	}
	if !strings.Contains(conf, "jetstream {") {
		t.Errorf("JetStream must stay on:\n%s", conf)
	}
}

// nats-server reads its certificate once. Without a reload it keeps serving the
// old one after cert-manager renews the Secret, until the Pod restarts.
func TestAReloaderSignalsTheServerWhenTheCertificateChanges(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	sts := find(t, objs, "StatefulSet").Spec.Template.Spec
	conf := find(t, objs, "ConfigMap").Data["nats.conf"]

	// Assert
	if sts.ShareProcessNamespace == nil || !*sts.ShareProcessNamespace {
		t.Error("the reloader cannot signal nats-server without shareProcessNamespace")
	}
	if len(sts.Containers) != 2 {
		t.Fatalf("containers = %d, want nats and the reloader", len(sts.Containers))
	}
	if !strings.Contains(conf, `pid_file: "/var/run/nats/nats.pid"`) {
		t.Errorf("nats.conf writes no pid file for the reloader:\n%s", conf)
	}
	reloader := sts.Containers[1]
	got := strings.Join(append(reloader.Command, reloader.Args...), " ")
	if want := "nats-server-config-reloader -P /var/run/nats/nats.pid -config /etc/nats-tls/tls.crt -config /etc/nats-tls/tls.key"; got != want {
		t.Errorf("reloader runs %q, want %q", got, want)
	}
	mounts := map[string]bool{}
	for _, m := range reloader.VolumeMounts {
		mounts[m.MountPath] = true
	}
	for _, path := range []string{"/etc/nats-tls", "/var/run/nats"} {
		if !mounts[path] {
			t.Errorf("the reloader does not mount %s", path)
		}
	}
	// Signalling a process needs the same user, no extra privilege.
	sc := reloader.SecurityContext
	if sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation || sc.ReadOnlyRootFilesystem == nil || !*sc.ReadOnlyRootFilesystem {
		t.Errorf("reloader securityContext is not hardened: %+v", sc)
	}
}

func TestAPlaintextClusterRunsNoReloader(t *testing.T) {
	// Arrange
	sets := baseSets()
	delete(sets, "tls.secretName")
	delete(sets, "reloader.image.repository")
	delete(sets, "reloader.image.tag")
	sets["tls.allowInsecure"] = "true"

	// Act
	sts := find(t, render(t, sets), "StatefulSet").Spec.Template.Spec

	// Assert
	if len(sts.Containers) != 1 || sts.ShareProcessNamespace != nil {
		t.Errorf("containers = %d, shareProcessNamespace = %v, want nats alone", len(sts.Containers), sts.ShareProcessNamespace)
	}
}

func findNamed(t *testing.T, objs []k8sObject, kind, name string) k8sObject {
	t.Helper()
	for _, o := range objs {
		if o.Kind == kind && o.Metadata.Name == name {
			return o
		}
	}
	t.Fatalf("no %s %q rendered", kind, name)
	return k8sObject{}
}

func TestClientServiceIsClusterIPByDefault(t *testing.T) {
	svc := findNamed(t, render(t, baseSets()), "Service", "nats-tenant")

	if svc.Spec.Type != "" && svc.Spec.Type != "ClusterIP" {
		t.Errorf("type = %q, want ClusterIP", svc.Spec.Type)
	}
	if len(svc.Spec.LBSources) != 0 || len(svc.Metadata.Annotations) != 0 {
		t.Errorf("no load balancer settings expected by default: %+v", svc)
	}
}

func TestClientServiceCanBeALoadBalancerLimitedToSourceRanges(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["service.type"] = "LoadBalancer"
	sets["service.loadBalancerSourceRanges[0]"] = "10.20.0.0/16"
	sets["service.annotations.example\\.com/lb-scheme"] = "internal"

	// Act
	svc := findNamed(t, render(t, sets), "Service", "nats-tenant")

	// Assert
	if svc.Spec.Type != "LoadBalancer" {
		t.Errorf("type = %q", svc.Spec.Type)
	}
	if len(svc.Spec.LBSources) != 1 || svc.Spec.LBSources[0] != "10.20.0.0/16" {
		t.Errorf("loadBalancerSourceRanges = %v", svc.Spec.LBSources)
	}
	if svc.Metadata.Annotations["example.com/lb-scheme"] != "internal" {
		t.Errorf("annotations = %v", svc.Metadata.Annotations)
	}
}

func TestHeadlessServiceNeverBecomesALoadBalancer(t *testing.T) {
	sets := baseSets()
	sets["service.type"] = "LoadBalancer"

	svc := findNamed(t, render(t, sets), "Service", "nats-tenant-headless")

	if svc.Spec.Type != "" || svc.Spec.ClusterIP != "None" {
		t.Errorf("headless Service must stay headless: %+v", svc.Spec)
	}
}

// With no pubsub-admin in the cluster (a dedicated NATS cluster) the client
// port is opened by clientFrom alone. An empty "from" would admit everyone, so
// the rule must disappear instead of rendering empty.
func TestWithoutAdminPeersTheClientPortAdmitsOnlyClientFrom(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.adminFrom"] = "null"
	sets["networkPolicy.clientFrom[0].ipBlock.cidr"] = "203.0.113.0/24"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	byPort := map[int][]map[string]any{}
	for _, rule := range np.Spec.Ingress {
		for _, p := range ingressPorts(rule) {
			byPort[p] = rule.From
		}
	}
	if from := byPort[4222]; len(from) != 1 || from[0]["ipBlock"] == nil {
		t.Errorf("client port must admit only the ipBlock, got %v", from)
	}
	for _, p := range []int{6222, 8222} {
		if from := byPort[p]; len(from) != 1 || from[0]["podSelector"] == nil {
			t.Errorf("port %d must admit only the replicas, got %v", p, from)
		}
	}
}

func TestWithoutAnyClientPeersNoRuleOpensTheClientPort(t *testing.T) {
	sets := baseSets()
	sets["networkPolicy.adminFrom"] = "null"

	np := find(t, render(t, sets), "NetworkPolicy")

	for _, rule := range np.Spec.Ingress {
		for _, p := range ingressPorts(rule) {
			if p == 4222 {
				t.Errorf("a rule for 4222 with from=%v would admit every source", rule.From)
			}
		}
	}
}

func metricsSets() map[string]string {
	sets := baseSets()
	sets["metrics.enabled"] = "true"
	sets["metrics.image.repository"] = "registry.example/prometheus-nats-exporter"
	sets["metrics.image.tag"] = "0.17.3"
	return sets
}

func TestNoMetricsExporterByDefault(t *testing.T) {
	objs := render(t, baseSets())
	sts := find(t, objs, "StatefulSet").Spec.Template

	for _, c := range sts.Spec.Containers {
		if c.Name == "metrics" {
			t.Error("the exporter must be opt-in")
		}
	}
	if _, ok := sts.Metadata.Annotations["paas.dev/scrape"]; ok {
		t.Error("pods must not be annotated for scraping without the exporter")
	}
}

func TestAMetricsExporterReadsTheLocalMonitorPortAndIsAnnotatedForScraping(t *testing.T) {
	// Arrange / Act
	tpl := find(t, render(t, metricsSets()), "StatefulSet").Spec.Template

	// Assert
	var exporter *struct{ args string }
	for _, c := range tpl.Spec.Containers {
		if c.Name != "metrics" {
			continue
		}
		exporter = &struct{ args string }{strings.Join(append(c.Command, c.Args...), " ")}
		if c.Image != "registry.example/prometheus-nats-exporter:0.17.3" {
			t.Errorf("exporter image = %q", c.Image)
		}
		sc := c.SecurityContext
		if sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation || sc.ReadOnlyRootFilesystem == nil || !*sc.ReadOnlyRootFilesystem {
			t.Errorf("exporter securityContext is not hardened: %+v", sc)
		}
	}
	if exporter == nil {
		t.Fatal("no metrics container")
	}
	for _, want := range []string{"-varz", "-jsz=all", "-port 7777", "http://localhost:8222"} {
		if !strings.Contains(exporter.args, want) {
			t.Errorf("exporter args %q lack %q", exporter.args, want)
		}
	}
	if got := tpl.Metadata.Annotations["paas.dev/scrape"]; got != "true" {
		t.Errorf("paas.dev/scrape = %q, want true", got)
	}
	if got := tpl.Metadata.Annotations["paas.dev/scrape-port"]; got != "7777" {
		t.Errorf("paas.dev/scrape-port = %q, want 7777", got)
	}
}

func TestMetricsRequireTheExporterImage(t *testing.T) {
	for _, key := range []string{"metrics.image.repository", "metrics.image.tag"} {
		t.Run(key, func(t *testing.T) {
			sets := metricsSets()
			delete(sets, key)

			if out, err := helmTemplate(sets); err == nil {
				t.Errorf("rendered without %s:\n%s", key, out)
			}
		})
	}
}

func TestTheMetricsPortAdmitsOnlyTheConfiguredScrapers(t *testing.T) {
	// Arrange
	sets := metricsSets()
	sets["networkPolicy.metricsFrom[0].namespaceSelector.matchLabels.kubernetes\\.io/metadata\\.name"] = "monitoring"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	var from []map[string]any
	for _, rule := range np.Spec.Ingress {
		for _, p := range ingressPorts(rule) {
			if p == 7777 {
				from = rule.From
			}
		}
	}
	if len(from) != 1 || from[0]["namespaceSelector"] == nil {
		t.Errorf("metrics port must admit only the configured scraper, got %v", from)
	}
}

func TestNoRuleOpensTheMetricsPortWithoutScrapers(t *testing.T) {
	np := find(t, render(t, metricsSets()), "NetworkPolicy")

	for _, rule := range np.Spec.Ingress {
		for _, p := range ingressPorts(rule) {
			if p == 7777 {
				t.Errorf("a rule for 7777 with from=%v would admit every source", rule.From)
			}
		}
	}
}

func clientHostPort(t *testing.T, sets map[string]string) int {
	t.Helper()
	for _, c := range find(t, render(t, sets), "StatefulSet").Spec.Template.Spec.Containers {
		for _, p := range c.Ports {
			if c.Name == "nats" && p.Name == "client" {
				return p.HostPort
			}
		}
	}
	t.Fatal("no client port on the nats container")
	return 0
}

func TestClientPortTakesNoHostPortByDefault(t *testing.T) {
	if got := clientHostPort(t, baseSets()); got != 0 {
		t.Errorf("client hostPort = %d, want none", got)
	}
}

// A single-node NATS cluster without a load balancer (deploy/infra/vultr) publishes the client port
// on the node itself. Only the client port: routes and monitoring stay inside the cluster.
func TestClientPortCanBePublishedOnTheNode(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["hostPort"] = "4222"

	// Act
	objs := render(t, sets)

	// Assert
	if got := clientHostPort(t, sets); got != 4222 {
		t.Errorf("client hostPort = %d, want 4222", got)
	}
	for _, c := range find(t, objs, "StatefulSet").Spec.Template.Spec.Containers {
		for _, p := range c.Ports {
			if p.Name != "client" && p.HostPort != 0 {
				t.Errorf("%s/%s takes host port %d", c.Name, p.Name, p.HostPort)
			}
		}
	}
}

// `clusters join` adds the addresses of the clusters' nodes under its own key, beside whatever
// the operator lists, since a values layer replaces a list as a whole.
func TestNetworkPolicyAdmitsTheClusterClientCIDRsBesideClientFrom(t *testing.T) {
	// Arrange: nothing else opens the client port.
	sets := baseSets()
	sets["networkPolicy.adminFrom"] = "null"
	sets["networkPolicy.clusterClientCIDRs[0]"] = "203.0.113.10/32"

	// Act
	alone := find(t, render(t, sets), "NetworkPolicy")
	sets["networkPolicy.clientFrom[0].ipBlock.cidr"] = "10.0.0.5/32"
	beside := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	for want, np := range map[int]k8sObject{1: alone, 2: beside} {
		peers := 0
		for _, rule := range np.Spec.Ingress {
			for _, p := range ingressPorts(rule) {
				if p == 4222 {
					peers = len(rule.From)
				}
			}
		}
		if peers != want {
			t.Errorf("client port peers = %d, want %d", peers, want)
		}
	}
}
