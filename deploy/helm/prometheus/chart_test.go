// Package prometheuschart holds the Helm chart for Prometheus's production
// Deployment/Service/PersistentVolumeClaim (docs/observability-
// implementation-todo.md Phase 8; metrics backend decided in
// docs/design/observability-design.md 1章/10章) and a test that guards its scrape
// wiring, persistence, and deliberately fixed single-replica posture
// (mirrors deploy/helm/jaeger/chart_test.go's rationale: Prometheus's local
// TSDB is a single-process store, same non-horizontally-scalable
// constraint as Jaeger's Badger).
package prometheuschart

import (
	"bytes"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type resourceList struct {
	CPU    string `yaml:"cpu"`
	Memory string `yaml:"memory"`
}

type resourceRequirements struct {
	Requests resourceList `yaml:"requests"`
	Limits   resourceList `yaml:"limits"`
}

type volumeMount struct {
	Name      string `yaml:"name"`
	MountPath string `yaml:"mountPath"`
}

type container struct {
	Name            string               `yaml:"name"`
	Image           string               `yaml:"image"`
	Args            []string             `yaml:"args"`
	Resources       resourceRequirements `yaml:"resources"`
	VolumeMounts    []volumeMount        `yaml:"volumeMounts"`
	SecurityContext struct {
		AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
	} `yaml:"securityContext"`
}

type volume struct {
	Name                  string `yaml:"name"`
	PersistentVolumeClaim *struct {
		ClaimName string `yaml:"claimName"`
	} `yaml:"persistentVolumeClaim"`
	ConfigMap *struct {
		Name string `yaml:"name"`
	} `yaml:"configMap"`
}

type deployment struct {
	Kind string `yaml:"kind"`
	Spec struct {
		Replicas int `yaml:"replicas"`
		Strategy struct {
			Type string `yaml:"type"`
		} `yaml:"strategy"`
		Template struct {
			Metadata struct {
				Labels map[string]string `yaml:"labels"`
			} `yaml:"metadata"`
			Spec struct {
				SecurityContext struct {
					RunAsNonRoot *bool  `yaml:"runAsNonRoot"`
					RunAsUser    *int64 `yaml:"runAsUser"`
					FSGroup      *int64 `yaml:"fsGroup"`
				} `yaml:"securityContext"`
				ServiceAccountName string      `yaml:"serviceAccountName"`
				Containers         []container `yaml:"containers"`
				Volumes            []volume    `yaml:"volumes"`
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
			Name string `yaml:"name"`
			Port int    `yaml:"port"`
		} `yaml:"ports"`
	} `yaml:"spec"`
}

type pvc struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		AccessModes []string `yaml:"accessModes"`
		Resources   struct {
			Requests struct {
				Storage string `yaml:"storage"`
			} `yaml:"requests"`
		} `yaml:"resources"`
	} `yaml:"spec"`
}

type configMap struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Data struct {
		Config string `yaml:"prometheus.yml"`
	} `yaml:"data"`
}

type scrapeConfig struct {
	JobName        string `yaml:"job_name"`
	ScrapeInterval string `yaml:"scrape_interval"`
	StaticConfigs  []struct {
		Targets []string `yaml:"targets"`
	} `yaml:"static_configs"`
	MetricRelabelConfigs []struct {
		SourceLabels []string `yaml:"source_labels"`
		Regex        string   `yaml:"regex"`
		Action       string   `yaml:"action"`
	} `yaml:"metric_relabel_configs"`
	MetricsPath         string              `yaml:"metrics_path"`
	HonorLabels         bool                `yaml:"honor_labels"`
	Params              map[string][]string `yaml:"params"`
	Scheme              string              `yaml:"scheme"`
	KubernetesSDConfigs []struct {
		Role string `yaml:"role"`
	} `yaml:"kubernetes_sd_configs"`
	Authorization struct {
		CredentialsFile string `yaml:"credentials_file"`
	} `yaml:"authorization"`
	TLSConfig struct {
		CAFile             string `yaml:"ca_file"`
		InsecureSkipVerify bool   `yaml:"insecure_skip_verify"`
	} `yaml:"tls_config"`
	RelabelConfigs []struct {
		SourceLabels []string `yaml:"source_labels"`
		Regex        string   `yaml:"regex"`
		Action       string   `yaml:"action"`
		TargetLabel  string   `yaml:"target_label"`
		Replacement  string   `yaml:"replacement"`
	} `yaml:"relabel_configs"`
}

type prometheusConfig struct {
	ScrapeConfigs []scrapeConfig `yaml:"scrape_configs"`
}

// baseSetArgs gives the chart the receiver it refuses to render without (Alertmanager is on by
// default, and an Alertmanager with nowhere to send is how alerts stayed unseen before OPS-04).
// Tests that look at the receiver itself use renderTemplateRaw.
var baseSetArgs = []string{
	"--set", "alertmanager.receiver.type=discord",
	"--set", "alertmanager.receiver.webhookSecret.name=alertmanager-webhook",
}

func renderTemplate(t *testing.T, extraSetArgs ...string) string {
	t.Helper()
	return renderTemplateRaw(t, append(append([]string{}, baseSetArgs...), extraSetArgs...)...)
}

func renderTemplateRaw(t *testing.T, setArgs ...string) string {
	t.Helper()
	args := append([]string{"template", "prometheus", "."}, setArgs...)
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\nstderr: %s", err, stderr.String())
	}
	return stdout.String()
}

func kindOf(doc []byte) string {
	var probe struct {
		Kind string `yaml:"kind"`
	}
	_ = yaml.Unmarshal(doc, &probe)
	return probe.Kind
}

// isAlertmanagerDoc reports whether a manifest belongs to the Alertmanager that ships in this
// chart, so renderOne keeps returning Prometheus's own Deployment, Service and ConfigMap.
func isAlertmanagerDoc(doc []byte) bool {
	var probe struct {
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
	}
	_ = yaml.Unmarshal(doc, &probe)
	return strings.HasPrefix(probe.Metadata.Name, "alertmanager")
}

func renderOne[T any](t *testing.T, kind string, extraSetArgs ...string) T {
	t.Helper()
	for _, doc := range bytes.Split([]byte(renderTemplate(t, extraSetArgs...)), []byte("\n---\n")) {
		if kindOf(doc) != kind || isAlertmanagerDoc(doc) {
			continue
		}
		var v T
		if err := yaml.Unmarshal(doc, &v); err != nil {
			t.Fatalf("unmarshal %s manifest: %v\nmanifest:\n%s", kind, err, doc)
		}
		return v
	}
	t.Fatalf("no %s found in rendered chart", kind)
	var zero T
	return zero
}

func renderPrometheusConfig(t *testing.T, extraSetArgs ...string) prometheusConfig {
	t.Helper()
	cm := renderOne[configMap](t, "ConfigMap", extraSetArgs...)
	var cfg prometheusConfig
	if err := yaml.Unmarshal([]byte(cm.Data.Config), &cfg); err != nil {
		t.Fatalf("unmarshal embedded prometheus.yml: %v\nprometheus.yml:\n%s", err, cm.Data.Config)
	}
	return cfg
}

// TestPrometheusChart_IsFixedAtOneReplicaWithNoValuesKnob guards Prometheus's
// local TSDB being a single-process store closed over one instance, not
// horizontally scalable (mirrors ADR-0040's Badger reasoning for the Jaeger
// chart): a second replica scraping independently would produce two
// divergent, incomplete datasets rather than scale collection, so this
// chart deliberately hardcodes replicas:1 with no values.yaml override.
func TestPrometheusChart_IsFixedAtOneReplicaWithNoValuesKnob(t *testing.T) {
	d := renderOne[deployment](t, "Deployment", "--set=replicaCount=5")
	if d.Spec.Replicas != 1 {
		t.Fatalf("spec.replicas = %d, want 1 regardless of --set=replicaCount (Prometheus's local TSDB doesn't horizontally scale)", d.Spec.Replicas)
	}
}

// TestPrometheusChart_ContainerUsesConfiguredImage guards basic templating
// correctness: image repository/tag must come from values.
func TestPrometheusChart_ContainerUsesConfiguredImage(t *testing.T) {
	d := renderOne[deployment](t, "Deployment", "--set=image.repository=example.com/prometheus", "--set=image.tag=v9.9.9")
	containers := d.Spec.Template.Spec.Containers
	if len(containers) != 1 {
		t.Fatalf("len(containers) = %d, want 1", len(containers))
	}
	if want := "example.com/prometheus:v9.9.9"; containers[0].Image != want {
		t.Fatalf("image = %q, want %q", containers[0].Image, want)
	}
}

// TestPrometheusChart_UsesPersistentVolumeForTSDB guards that the
// container's TSDB storage path (--storage.tsdb.path) is backed by the
// PersistentVolumeClaim this chart creates, or scraped history would
// silently live only in the container's writable layer and vanish on pod
// restart/reschedule (mirrors deploy/helm/jaeger/chart_test.go's Badger
// persistence test).
func TestPrometheusChart_UsesPersistentVolumeForTSDB(t *testing.T) {
	d := renderOne[deployment](t, "Deployment")
	p := renderOne[pvc](t, "PersistentVolumeClaim")

	var mountPath string
	var claimVolumeName string
	for _, v := range d.Spec.Template.Spec.Volumes {
		if v.PersistentVolumeClaim != nil && v.PersistentVolumeClaim.ClaimName == p.Metadata.Name {
			claimVolumeName = v.Name
		}
	}
	if claimVolumeName == "" {
		t.Fatalf("no pod volume references PersistentVolumeClaim %q", p.Metadata.Name)
	}
	for _, vm := range d.Spec.Template.Spec.Containers[0].VolumeMounts {
		if vm.Name == claimVolumeName {
			mountPath = vm.MountPath
		}
	}
	if mountPath == "" {
		t.Fatal("container does not mount the PVC-backed volume")
	}

	var tsdbPathArg string
	for _, a := range d.Spec.Template.Spec.Containers[0].Args {
		const prefix = "--storage.tsdb.path="
		if len(a) > len(prefix) && a[:len(prefix)] == prefix {
			tsdbPathArg = a[len(prefix):]
		}
	}
	if tsdbPathArg == "" {
		t.Fatal("container args are missing --storage.tsdb.path")
	}
	if tsdbPathArg != mountPath {
		t.Errorf("--storage.tsdb.path=%q, want it to equal the PVC mountPath %q", tsdbPathArg, mountPath)
	}
}

// TestPrometheusChart_PVCRequestsConfiguredStorageSize guards that the PVC
// size actually comes from values.yaml, not a hardcoded literal that values
// changes wouldn't affect.
func TestPrometheusChart_PVCRequestsConfiguredStorageSize(t *testing.T) {
	p := renderOne[pvc](t, "PersistentVolumeClaim", "--set=persistence.size=10Gi")
	if want := "10Gi"; p.Spec.Resources.Requests.Storage != want {
		t.Errorf("pvc storage request = %q, want %q", p.Spec.Resources.Requests.Storage, want)
	}
	found := false
	for _, m := range p.Spec.AccessModes {
		if m == "ReadWriteOnce" {
			found = true
		}
	}
	if !found {
		t.Errorf("pvc accessModes = %v, want to include ReadWriteOnce", p.Spec.AccessModes)
	}
}

// TestPrometheusChart_ScrapeConfigIncludesConfiguredTargets guards that
// values.scrapeTargets is actually rendered into scrape_configs - declaring
// a target in values without it reaching the rendered config would mean
// that service silently isn't scraped.
func TestPrometheusChart_ScrapeConfigIncludesConfiguredTargets(t *testing.T) {
	cfg := renderPrometheusConfig(t,
		"--set=scrapeTargets[0].job=example-service",
		"--set=scrapeTargets[0].target=example-service.example.svc.cluster.local:9999",
	)
	found := false
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName != "example-service" {
			continue
		}
		if len(sc.StaticConfigs) > 0 && len(sc.StaticConfigs[0].Targets) > 0 && sc.StaticConfigs[0].Targets[0] == "example-service.example.svc.cluster.local:9999" {
			found = true
		}
	}
	if !found {
		t.Errorf("scrape_configs = %+v, want to include job %q targeting %q", cfg.ScrapeConfigs, "example-service", "example-service.example.svc.cluster.local:9999")
	}
}

// TestPrometheusChart_ScrapesTraefikMetricsFasterThanFlaggerInterval guards
// ADR-0071: Flagger's built-in queries read Traefik's per-service metrics, and
// the Canary analysis interval is 30s, so the scrape interval must be well
// below it (spike plan item 5/7) - the global 15s would leave one sample.
func TestPrometheusChart_ScrapesTraefikMetricsFasterThanFlaggerInterval(t *testing.T) {
	cfg := renderPrometheusConfig(t)

	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName != "traefik" {
			continue
		}
		if sc.ScrapeInterval != "5s" {
			t.Errorf("traefik scrape_interval = %q, want 5s", sc.ScrapeInterval)
		}
		return
	}
	t.Fatalf("scrape_configs = %+v, want a traefik job", cfg.ScrapeConfigs)
}

// TestPrometheusChart_ScrapesEveryTraefikPodNotTheService guards OPS-07 (CF-29): Traefik's
// request counters are per Pod. Scraping the traefik-metrics Service sends each scrape to one
// replica, so with two replicas the series flips between two counters and rate() reads the
// difference as a reset. The job therefore discovers Pods, on the metrics port.
func TestPrometheusChart_ScrapesEveryTraefikPodNotTheService(t *testing.T) {
	var sc scrapeConfig
	for _, c := range renderPrometheusConfig(t).ScrapeConfigs {
		if c.JobName == "traefik" {
			sc = c
		}
	}
	if len(sc.StaticConfigs) != 0 {
		t.Errorf("traefik static_configs = %+v, want none: a Service address hides the replicas", sc.StaticConfigs)
	}
	if len(sc.KubernetesSDConfigs) != 1 || sc.KubernetesSDConfigs[0].Role != "pod" {
		t.Fatalf("kubernetes_sd_configs = %+v, want one role: pod", sc.KubernetesSDConfigs)
	}
	keeps := map[string]string{}
	replaces := map[string]bool{}
	for _, rc := range sc.RelabelConfigs {
		switch {
		case rc.Action == "keep" && len(rc.SourceLabels) == 1:
			keeps[rc.SourceLabels[0]] = rc.Regex
		case (rc.Action == "" || rc.Action == "replace") && rc.TargetLabel != "":
			replaces[rc.TargetLabel] = true
		}
	}
	if keeps["__meta_kubernetes_namespace"] != "traefik" {
		t.Errorf("namespace keep = %q, want traefik", keeps["__meta_kubernetes_namespace"])
	}
	if keeps["__meta_kubernetes_pod_label_app_kubernetes_io_name"] != "traefik" {
		t.Errorf("name label keep = %q, want traefik", keeps["__meta_kubernetes_pod_label_app_kubernetes_io_name"])
	}
	if keeps["__meta_kubernetes_pod_container_port_number"] != "9100" {
		t.Errorf("port keep = %q, want the metrics port 9100", keeps["__meta_kubernetes_pod_container_port_number"])
	}
	if !replaces["pod"] {
		t.Errorf("relabel_configs = %+v, want the pod name copied to the pod label so replicas stay distinguishable", sc.RelabelConfigs)
	}
}

func TestPrometheusChart_TraefikPodJobCanBeDisabledAndNeedsPodDiscoveryRBAC(t *testing.T) {
	off := []string{"--set=traefik.enabled=false"}
	for _, c := range renderPrometheusConfig(t, off...).ScrapeConfigs {
		if c.JobName == "traefik" {
			t.Fatalf("scrape_configs has a traefik job although traefik.enabled=false")
		}
	}
	// Every other Pod-discovery job is off, so only the Traefik job can ask for pods.
	role := renderOne[clusterRole](t, "ClusterRole", "--set=iamNodeAgent.enabled=false",
		"--set=cadvisor.enabled=false", "--set=annotatedPods.enabled=false")
	var verbs []string
	for _, r := range role.Rules {
		for _, res := range r.Resources {
			if res == "pods" {
				verbs = r.Verbs
			}
		}
	}
	if strings.Join(verbs, ",") != "get,list,watch" {
		t.Errorf("verbs on pods = %v, want get,list,watch", verbs)
	}
}

// TestPrometheusChart_RunsAsNonRoot guards this repo's general
// defense-in-depth posture (mirrored from the other charts).
func TestPrometheusChart_RunsAsNonRoot(t *testing.T) {
	d := renderOne[deployment](t, "Deployment")
	podSC := d.Spec.Template.Spec.SecurityContext
	if podSC.RunAsNonRoot == nil || !*podSC.RunAsNonRoot {
		t.Fatal("pod securityContext.runAsNonRoot is not true")
	}
	containerSC := d.Spec.Template.Spec.Containers[0].SecurityContext
	if containerSC.AllowPrivilegeEscalation == nil || *containerSC.AllowPrivilegeEscalation {
		t.Fatal("container securityContext.allowPrivilegeEscalation is not false")
	}
}

// The prom/prometheus image declares its user as the name "nobody", which the kubelet
// cannot verify is non-root, so runAsNonRoot alone leaves the Pod stuck in
// CreateContainerConfigError (found on kind-minerva-dev, 2026-10-06). A numeric runAsUser fixes
// that, and fsGroup makes the PVC writable by that user.
func TestPrometheusChart_RunsAsANumericNonRootUserThatCanWriteTheTSDBVolume(t *testing.T) {
	d := renderOne[deployment](t, "Deployment")
	podSC := d.Spec.Template.Spec.SecurityContext
	if podSC.RunAsUser == nil || *podSC.RunAsUser == 0 {
		t.Fatalf("pod securityContext.runAsUser = %v, want a numeric non-zero user", podSC.RunAsUser)
	}
	if podSC.FSGroup == nil || *podSC.FSGroup != *podSC.RunAsUser {
		t.Fatalf("pod securityContext.fsGroup = %v, want it to match runAsUser %d so the TSDB volume is writable", podSC.FSGroup, *podSC.RunAsUser)
	}
}

// TestPrometheusChart_SetsResourceRequestsAndLimits guards the 2026-09-09
// resource-minimization architecture decision.
func TestPrometheusChart_SetsResourceRequestsAndLimits(t *testing.T) {
	d := renderOne[deployment](t, "Deployment")
	res := d.Spec.Template.Spec.Containers[0].Resources
	if res.Requests.CPU == "" || res.Requests.Memory == "" {
		t.Fatalf("resources.requests not set: %+v", res.Requests)
	}
	if res.Limits.CPU == "" || res.Limits.Memory == "" {
		t.Fatalf("resources.limits not set: %+v", res.Limits)
	}
}

// TestPrometheusChart_ServiceExposesUIPortAndSelectsDeploymentPods guards
// that the Service both routes to this Deployment's pods and exposes the
// UI/API port (9090) operators and any remote-read/federation caller need.
func TestPrometheusChart_ServiceExposesUIPortAndSelectsDeploymentPods(t *testing.T) {
	d := renderOne[deployment](t, "Deployment")
	s := renderOne[service](t, "Service")

	if want := "prometheus"; s.Metadata.Name != want {
		t.Fatalf("service name = %q, want %q", s.Metadata.Name, want)
	}
	podLabels := d.Spec.Template.Metadata.Labels
	if len(s.Spec.Selector) == 0 {
		t.Fatal("service has no selector")
	}
	for k, v := range s.Spec.Selector {
		if podLabels[k] != v {
			t.Fatalf("service selector %s=%s does not match pod label %s=%q", k, v, k, podLabels[k])
		}
	}
	found := false
	for _, p := range s.Spec.Ports {
		if p.Port == 9090 {
			found = true
		}
	}
	if !found {
		t.Error("service is missing port 9090")
	}
}

// TestPrometheusChart_LoadsProjectUsageRules guards ADR-0087's wiring: the
// recording rules must be rendered into the ConfigMap, mounted at the path
// rule_files globs, and kube-state-metrics (their source) must be scraped.
func TestPrometheusChart_LoadsProjectUsageRules(t *testing.T) {
	out := renderTemplate(t)
	for _, want := range []string{
		"/etc/prometheus/rules/*.yml",
		"project-usage-rules.yml: |",
		"record: paas:project_cpu_requests_cores",
		"record: paas:project_memory_requests_bytes",
		"record: paas:usage_rules_heartbeat",
		"mountPath: /etc/prometheus/rules/project-usage-rules.yml",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart is missing %q", want)
		}
	}
	cfg := renderPrometheusConfig(t)
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName == "kube-state-metrics" {
			return
		}
	}
	t.Error("scrape_configs has no kube-state-metrics job")
}

// TestPrometheusChart_LoadsOrphanResourceAlert guards ADR-0082's orphan
// report wiring: application-admin must be scraped (it exports
// paas_orphan_resources{kind}) and the alert rule must be rendered, mounted
// where rule_files globs, so a non-zero count is surfaced instead of only
// sitting in a gauge.
func TestPrometheusChart_LoadsOrphanResourceAlert(t *testing.T) {
	out := renderTemplate(t)
	for _, want := range []string{
		"orphan-resource-alerts.yml: |",
		"alert: PaasOrphanResources",
		"paas_orphan_resources",
		"mountPath: /etc/prometheus/rules/orphan-resource-alerts.yml",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart is missing %q", want)
		}
	}
	requireScrapedByAnnotation(t, "application-admin")
}

// TestPrometheusChart_LoadsRoutingAlerts guards the Routing Service's alerting
// (routing-service-design.md 運用): routing-admin (minerva_routing_*) and
// cert-manager (ACME and certificate expiry of the cd-* Certificates) must be
// scraped, and the rules rendered and mounted where rule_files globs.
func TestPrometheusChart_LoadsRoutingAlerts(t *testing.T) {
	out := renderTemplate(t)
	for _, want := range []string{
		"routing-alerts.yml: |",
		"alert: RoutingDomainsFailed",
		"alert: RoutingDomainsStuckProvisioning",
		"alert: RoutingDNSResolutionFailing",
		"alert: RoutingCertificateExpiringSoon",
		"alert: RoutingACMEErrors",
		"mountPath: /etc/prometheus/rules/routing-alerts.yml",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart is missing %q", want)
		}
	}
	requireScrapedByAnnotation(t, "routing-admin")
	cfg := renderPrometheusConfig(t)
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName == "cert-manager" {
			return
		}
	}
	t.Error("scrape_configs has no cert-manager job")
}

// TestPrometheusChart_LoadsMeteringAlerts guards the Metering Service's
// alerting (metering-service-design.md 運用): metering-admin
// (minerva_metering_collection_*) must be scraped, and the rules rendered and
// mounted where rule_files globs.
func TestPrometheusChart_LoadsMeteringAlerts(t *testing.T) {
	out := renderTemplate(t)
	for _, want := range []string{
		"metering-alerts.yml: |",
		"alert: MeteringCollectionLagging",
		"alert: MeteringRollupLagging",
		"alert: MeteringCollectionFailing",
		"alert: MeteringCollectionGap",
		"alert: MeteringCollectionMetricsMissing",
		"mountPath: /etc/prometheus/rules/metering-alerts.yml",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart is missing %q", want)
		}
	}
	requireScrapedByAnnotation(t, "metering-admin")
}

// TestPrometheusChart_LoadsEtcdQuotaAlert guards ADR-0082's etcd capacity
// alert: the rule must be rendered and mounted where rule_files globs, and an
// etcd job must be scraped, otherwise the 70% alert has no data to fire on.
func TestPrometheusChart_LoadsEtcdQuotaAlert(t *testing.T) {
	out := renderTemplate(t)
	for _, want := range []string{
		"etcd-quota-alerts.yml: |",
		"alert: PaasEtcdDatabaseNearQuota",
		"etcd_server_quota_backend_bytes",
		"mountPath: /etc/prometheus/rules/etcd-quota-alerts.yml",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart is missing %q", want)
		}
	}
	cfg := renderPrometheusConfig(t, "--set=etcd.enabled=true")
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName == "etcd" {
			return
		}
	}
	t.Error("scrape_configs has no etcd job with etcd.enabled=true")
}

// TestPrometheusChart_EtcdJobIsOffByDefaultAndScrapesTheConfiguredTarget guards the etcd
// scrape being opt-in: kubeadm serves etcd's metrics on loopback only and a managed control
// plane hides etcd, so a default target is a Service that does not exist and sits at
// up == 0 for good (ScrapeTargetDown). Only an environment that made etcd reachable turns it on.
func TestPrometheusChart_EtcdJobIsOffByDefaultAndScrapesTheConfiguredTarget(t *testing.T) {
	for _, sc := range renderPrometheusConfig(t).ScrapeConfigs {
		if sc.JobName == "etcd" {
			t.Fatal("scrape_configs has an etcd job although etcd.enabled defaults to false")
		}
	}
	cfg := renderPrometheusConfig(t, "--set=etcd.enabled=true", "--set=etcd.target=etcd-metrics.example:2379")
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName != "etcd" {
			continue
		}
		if len(sc.StaticConfigs) != 1 || len(sc.StaticConfigs[0].Targets) != 1 || sc.StaticConfigs[0].Targets[0] != "etcd-metrics.example:2379" {
			t.Errorf("static_configs = %+v, want the configured etcd.target", sc.StaticConfigs)
		}
		return
	}
	t.Error("scrape_configs has no etcd job with etcd.enabled=true")
}

// TestPrometheusChart_LoadsVictoriaLogsDiskAlerts guards ADR-0079's disk
// alerts (70% warning, 85% critical): the rule must be rendered and mounted
// where rule_files globs, and VictoriaLogs scraped keeping only the two disk
// series the rule reads, otherwise the alert has no data to fire on.
func TestPrometheusChart_LoadsVictoriaLogsDiskAlerts(t *testing.T) {
	out := renderTemplate(t)
	for _, want := range []string{
		"victorialogs-disk-alerts.yml: |",
		"alert: PaasVictoriaLogsDiskNearFull",
		"alert: PaasVictoriaLogsDiskCritical",
		"mountPath: /etc/prometheus/rules/victorialogs-disk-alerts.yml",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart is missing %q", want)
		}
	}
	cfg := renderPrometheusConfig(t)
	var found bool
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName == "victorialogs" {
			found = true
		}
	}
	if !found {
		t.Fatal("scrape_configs has no victorialogs job")
	}
	kept := keptMetrics(t, cfg, "victorialogs")
	if kept == nil {
		t.Fatal("victorialogs keeps every series; it must keep only the disk ones")
	}
	for _, name := range []string{"vl_free_disk_space_bytes", "vl_total_disk_space_bytes"} {
		if !kept.MatchString(name) {
			t.Errorf("victorialogs scrape drops %s, which the disk alert reads", name)
		}
	}
	if kept.MatchString("vl_data_size_bytes") {
		t.Error("victorialogs scrape keeps vl_data_size_bytes; only the disk series are read")
	}
}

// keptMetrics returns the compiled "keep" regex of a job's
// metric_relabel_configs, or nil when the job keeps everything.
func keptMetrics(t *testing.T, cfg prometheusConfig, job string) *regexp.Regexp {
	t.Helper()
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName != job {
			continue
		}
		for _, rc := range sc.MetricRelabelConfigs {
			if rc.Action != "keep" || len(rc.SourceLabels) != 1 || rc.SourceLabels[0] != "__name__" {
				continue
			}
			re, err := regexp.Compile("^(?:" + rc.Regex + ")$")
			if err != nil {
				t.Fatalf("job %s: keep regex %q: %v", job, rc.Regex, err)
			}
			return re
		}
		return nil
	}
	t.Fatalf("no scrape job %q", job)
	return nil
}

// TestPrometheusChart_KeepMetricsRendersMetricRelabelKeep guards ADR-0099 4.:
// a target's keepMetrics becomes a keep rule on __name__, and a target
// without it keeps every series.
func TestPrometheusChart_KeepMetricsRendersMetricRelabelKeep(t *testing.T) {
	cfg := renderPrometheusConfig(t,
		"--set=scrapeTargets[0].job=example-service",
		"--set=scrapeTargets[0].target=example.example.svc.cluster.local:9999",
		"--set=scrapeTargets[0].keepMetrics=example_one|example_two_.*",
		"--set=scrapeTargets[1].job=unfiltered",
		"--set=scrapeTargets[1].target=unfiltered.example.svc.cluster.local:9999",
	)

	re := keptMetrics(t, cfg, "example-service")
	if re == nil || !re.MatchString("example_one") || !re.MatchString("example_two_total") || re.MatchString("example_three") {
		t.Errorf("example-service keep regex = %v, want it to keep example_one/example_two_* only", re)
	}
	if got := keptMetrics(t, cfg, "unfiltered"); got != nil {
		t.Errorf("unfiltered keep regex = %v, want none", got)
	}
}

// TestPrometheusChart_KubeStateMetricsDropsPodPhasesThatHoldNoResources guards
// ADR-0123 Phase 0 M5: the usage rules only ever read the Running phase, and
// dropping the other four cuts a Pod's kube_pod_status_phase series from five
// to one. Only that one metric is thinned; the replica counts workloadobs reads
// are not.
func TestPrometheusChart_KubeStateMetricsDropsPodPhasesThatHoldNoResources(t *testing.T) {
	cfg := renderPrometheusConfig(t)

	var drop *regexp.Regexp
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName != "kube-state-metrics" {
			continue
		}
		for _, rc := range sc.MetricRelabelConfigs {
			if rc.Action != "drop" || len(rc.SourceLabels) != 2 || rc.SourceLabels[1] != "phase" {
				continue
			}
			if rc.SourceLabels[0] != "__name__" {
				t.Fatalf("drop rule source_labels = %v, want [__name__ phase]", rc.SourceLabels)
			}
			drop = regexp.MustCompile("^(?:" + rc.Regex + ")$")
		}
	}
	if drop == nil {
		t.Fatal("kube-state-metrics job has no drop rule for non-Running pod phases")
	}
	for _, phase := range []string{"Pending", "Succeeded", "Failed", "Unknown"} {
		if !drop.MatchString("kube_pod_status_phase;" + phase) {
			t.Errorf("phase %s is kept, want it dropped", phase)
		}
	}
	for _, kept := range []string{"kube_pod_status_phase;Running", "kube_pod_labels;", "kube_namespace_labels;", "kube_pod_container_resource_requests;"} {
		if drop.MatchString(kept) {
			t.Errorf("%q is dropped, want it kept", kept)
		}
	}
}

// TestPrometheusChart_KubeStateMetricsDropsUnavailableReplicasOfTenantNamespaces guards
// DeploymentReplicasUnavailable (rules/target-down-alerts.yml) against ADR-0099 4.: it only
// watches the platform's own Deployments, so the family is dropped for env-* namespaces,
// where it would add a series per tenant Deployment for nothing that reads it.
func TestPrometheusChart_KubeStateMetricsDropsUnavailableReplicasOfTenantNamespaces(t *testing.T) {
	cfg := renderPrometheusConfig(t)

	var drop *regexp.Regexp
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName != "kube-state-metrics" {
			continue
		}
		for _, rc := range sc.MetricRelabelConfigs {
			if rc.Action == "drop" && len(rc.SourceLabels) == 2 && rc.SourceLabels[1] == "namespace" {
				if rc.SourceLabels[0] != "__name__" {
					t.Fatalf("drop rule source_labels = %v, want [__name__ namespace]", rc.SourceLabels)
				}
				drop = regexp.MustCompile("^(?:" + rc.Regex + ")$")
			}
		}
	}
	if drop == nil {
		t.Fatal("kube-state-metrics job has no drop rule on [__name__ namespace]")
	}
	if !drop.MatchString("kube_deployment_status_replicas_unavailable;env-ba69e325") {
		t.Error("unavailable replicas of a tenant namespace are kept, want them dropped")
	}
	if !drop.MatchString("kube_cronjob_status_last_successful_time;env-ba69e325") {
		t.Error("CronJob freshness of a tenant namespace is kept, want it dropped (the backup alerts read platform namespaces)")
	}
	if drop.MatchString("kube_cronjob_status_last_successful_time;kube-system") {
		t.Error("CronJob freshness of kube-system is dropped, EtcdSnapshotStale reads it")
	}
	if !drop.MatchString("kube_cronjob_created;env-ba69e325") {
		t.Error("CronJob creation time of a tenant namespace is kept, want it dropped")
	}
	for _, kept := range []string{
		"kube_cronjob_created;kube-system",
		"kube_deployment_status_replicas_unavailable;storage",
		"kube_deployment_status_replicas_ready;env-ba69e325",
		"kube_pod_labels;env-ba69e325",
	} {
		if drop.MatchString(kept) {
			t.Errorf("%q is dropped, want it kept", kept)
		}
	}
}

// TestPrometheusChart_DefaultsKeepOnlySeriesTheWorkloadAnalysisReads guards
// ADR-0099 4.: at 50,000 Applications an unfiltered Traefik or
// kube-state-metrics scrape produces millions of series, so the defaults keep
// only what workloadobs, Flagger and the project-usage rules read.
func TestPrometheusChart_DefaultsKeepOnlySeriesTheWorkloadAnalysisReads(t *testing.T) {
	cfg := renderPrometheusConfig(t)

	cases := []struct {
		job  string
		keep []string
		drop []string
	}{
		{
			job: "traefik",
			keep: []string{
				"traefik_service_requests_total",
				"traefik_service_request_duration_seconds_bucket",
				"traefik_router_requests_total",
				"traefik_router_request_duration_seconds_bucket",
			},
			drop: []string{
				// Nothing reads the histogram's _sum/_count (latency quantiles
				// come from the buckets); they are a quarter of the per-backend
				// series, and labeldrop cannot thin series instead because
				// dropping method/protocol collides them (see values.yaml).
				"traefik_service_request_duration_seconds_sum",
				"traefik_service_request_duration_seconds_count",
				"traefik_router_request_duration_seconds_sum",
				"traefik_router_request_duration_seconds_count",
				"traefik_service_request_duration_seconds_created",
				"traefik_service_requests_bytes_total",
				"traefik_service_open_connections",
				"traefik_entrypoint_requests_total",
				"go_goroutines",
			},
		},
		{
			job: "kube-state-metrics",
			keep: []string{
				"kube_namespace_labels",
				"kube_pod_labels",
				"kube_pod_status_phase",
				"kube_pod_container_resource_requests",
				"kube_deployment_status_replicas_ready",
				"kube_deployment_status_replicas_unavailable",
				"kube_cronjob_status_last_successful_time",
				"kube_cronjob_created",
			},
			drop: []string{
				"kube_pod_info",
				"kube_pod_container_status_waiting_reason",
				"kube_deployment_spec_replicas",
			},
		},
	}
	for _, tc := range cases {
		re := keptMetrics(t, cfg, tc.job)
		if re == nil {
			t.Errorf("job %s has no keep rule, want only the series the analysis reads", tc.job)
			continue
		}
		for _, m := range tc.keep {
			if !re.MatchString(m) {
				t.Errorf("job %s drops %s, want it kept", tc.job, m)
			}
		}
		for _, m := range tc.drop {
			if re.MatchString(m) {
				t.Errorf("job %s keeps %s, want it dropped", tc.job, m)
			}
		}
	}
}

const (
	cadvisorJob          = "kubelet-cadvisor"
	serviceAccountDir    = "/var/run/secrets/kubernetes.io/serviceaccount"
	cadvisorMetricsPath  = "/metrics/cadvisor"
	tenantNamespaceRegex = "env-.+"
)

func cadvisorScrape(t *testing.T, cfg prometheusConfig) scrapeConfig {
	t.Helper()
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName == cadvisorJob {
			return sc
		}
	}
	t.Fatalf("scrape_configs has no %s job", cadvisorJob)
	return scrapeConfig{}
}

// TestPrometheusChart_ScrapesCAdvisorThroughTheKubeletWithServiceAccountAuth
// guards ADR-0099 3.: workloadobs's CPU and memory metrics read cAdvisor, which
// only the kubelet serves, over TLS and behind the Kubernetes API's authn.
func TestPrometheusChart_ScrapesCAdvisorThroughTheKubeletWithServiceAccountAuth(t *testing.T) {
	sc := cadvisorScrape(t, renderPrometheusConfig(t))

	if len(sc.KubernetesSDConfigs) != 1 || sc.KubernetesSDConfigs[0].Role != "node" {
		t.Errorf("kubernetes_sd_configs = %+v, want one role: node", sc.KubernetesSDConfigs)
	}
	if sc.Scheme != "https" || sc.MetricsPath != cadvisorMetricsPath {
		t.Errorf("scheme/metrics_path = %q %q, want https %s", sc.Scheme, sc.MetricsPath, cadvisorMetricsPath)
	}
	if sc.Authorization.CredentialsFile != serviceAccountDir+"/token" {
		t.Errorf("credentials_file = %q, want the ServiceAccount token", sc.Authorization.CredentialsFile)
	}
	if sc.TLSConfig.CAFile != serviceAccountDir+"/ca.crt" {
		t.Errorf("tls ca_file = %q, want the ServiceAccount CA (no insecure_skip_verify)", sc.TLSConfig.CAFile)
	}
}

// TestPrometheusChart_CAdvisorTLSVerificationIsOnlyRelaxedByAnExplicitValue
// guards the kind dev cluster workaround: kind's kubelet serves a certificate
// signed by its own CA with only a hostname SAN, so verifying it against the
// ServiceAccount CA fails for every node IP. Skipping verification is opt-in
// (cadvisor.insecureSkipVerify) and never the default.
func TestPrometheusChart_CAdvisorTLSVerificationIsOnlyRelaxedByAnExplicitValue(t *testing.T) {
	// Arrange / Act
	def := cadvisorScrape(t, renderPrometheusConfig(t))
	relaxed := cadvisorScrape(t, renderPrometheusConfig(t, "--set=cadvisor.insecureSkipVerify=true"))

	// Assert
	if def.TLSConfig.InsecureSkipVerify {
		t.Error("insecure_skip_verify is on by default, want verification against the ServiceAccount CA")
	}
	if !relaxed.TLSConfig.InsecureSkipVerify {
		t.Error("cadvisor.insecureSkipVerify=true did not set insecure_skip_verify")
	}
	if relaxed.TLSConfig.CAFile != "" {
		t.Errorf("ca_file = %q alongside insecure_skip_verify, want none", relaxed.TLSConfig.CAFile)
	}
}

// TestPrometheusChart_CAdvisorKeepsOnlyTenantContainerCPUAndMemory guards the
// series count: cAdvisor emits dozens of families per container and per
// system Pod, so only the two families workloadobs reads, for tenant
// Environment namespaces and the Pod-level cgroup (empty image), may survive.
func TestPrometheusChart_CAdvisorKeepsOnlyTenantContainerCPUAndMemory(t *testing.T) {
	sc := cadvisorScrape(t, renderPrometheusConfig(t))

	var names, namespaces, images *regexp.Regexp
	for _, rc := range sc.MetricRelabelConfigs {
		re := regexp.MustCompile("^(?:" + rc.Regex + ")$")
		switch {
		case rc.Action == "keep" && len(rc.SourceLabels) == 1 && rc.SourceLabels[0] == "__name__":
			names = re
		case rc.Action == "keep" && len(rc.SourceLabels) == 1 && rc.SourceLabels[0] == "namespace":
			namespaces = re
		case rc.Action == "keep" && len(rc.SourceLabels) == 1 && rc.SourceLabels[0] == "image":
			images = re
		}
	}
	if names == nil || namespaces == nil || images == nil {
		t.Fatalf("relabel configs = %+v, want a keep on __name__, a keep on namespace and a keep on image", sc.MetricRelabelConfigs)
	}
	for _, n := range []string{"container_cpu_usage_seconds_total", "container_memory_working_set_bytes"} {
		if !names.MatchString(n) {
			t.Errorf("name keep regex drops %s", n)
		}
	}
	for _, n := range []string{"container_memory_usage_bytes", "container_cpu_cfs_throttled_seconds_total", "container_network_receive_bytes_total"} {
		if names.MatchString(n) {
			t.Errorf("name keep regex keeps %s, want only CPU usage and working set", n)
		}
	}
	if !namespaces.MatchString("env-0f2c") || namespaces.MatchString("kube-system") || namespaces.MatchString("environment") {
		t.Errorf("namespace keep regex %q must match env-<id> only", namespaces)
	}
	// Only the Pod-level cgroup (empty image) survives. Under gVisor the
	// kubelet's cAdvisor emits no series per application container at all
	// (only the Pod cgroup and the pause sandbox), and elsewhere the per-
	// container series would double count the Pod aggregate.
	if !images.MatchString("") || images.MatchString("registry.k8s.io/pause:3.10") || images.MatchString("nginx:1.27") {
		t.Errorf("image keep regex %q must match the empty image only", images)
	}
}

func TestPrometheusChart_CAdvisorJobCanBeDisabled(t *testing.T) {
	cfg := renderPrometheusConfig(t, "--set=cadvisor.enabled=false")
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName == cadvisorJob {
			t.Fatalf("scrape_configs has %s although cadvisor.enabled=false", cadvisorJob)
		}
	}
}

type clusterRole struct {
	Rules []struct {
		APIGroups []string `yaml:"apiGroups"`
		Resources []string `yaml:"resources"`
		Verbs     []string `yaml:"verbs"`
	} `yaml:"rules"`
}

// TestPrometheusChart_GrantsOnlyWhatTheKubeletScrapeNeeds guards least
// privilege: node discovery and the kubelet's authorized /metrics/cadvisor,
// nothing else, bound to the ServiceAccount the Deployment runs as.
func TestPrometheusChart_GrantsOnlyWhatTheKubeletScrapeNeeds(t *testing.T) {
	role := renderOne[clusterRole](t, "ClusterRole", "--set=iamNodeAgent.enabled=false", "--set=annotatedPods.enabled=false", "--set=traefik.enabled=false")

	got := map[string]map[string]bool{}
	for _, r := range role.Rules {
		if len(r.APIGroups) != 1 || r.APIGroups[0] != "" {
			t.Errorf("rule apiGroups = %v, want the core group only", r.APIGroups)
		}
		for _, res := range r.Resources {
			if got[res] == nil {
				got[res] = map[string]bool{}
			}
			for _, v := range r.Verbs {
				got[res][v] = true
			}
		}
	}
	want := map[string][]string{"nodes": {"get", "list", "watch"}, "nodes/metrics": {"get"}}
	if len(got) != len(want) {
		t.Errorf("ClusterRole resources = %v, want exactly %v", got, want)
	}
	for res, verbs := range want {
		if len(got[res]) != len(verbs) {
			t.Errorf("verbs on %s = %v, want %v", res, got[res], verbs)
		}
		for _, v := range verbs {
			if !got[res][v] {
				t.Errorf("ClusterRole lacks %s on %s", v, res)
			}
		}
	}

	d := renderOne[deployment](t, "Deployment")
	if d.Spec.Template.Spec.ServiceAccountName != "prometheus" {
		t.Errorf("serviceAccountName = %q, want prometheus", d.Spec.Template.Spec.ServiceAccountName)
	}
	binding := renderOne[struct {
		Subjects []struct {
			Kind string `yaml:"kind"`
			Name string `yaml:"name"`
		} `yaml:"subjects"`
	}](t, "ClusterRoleBinding")
	if len(binding.Subjects) != 1 || binding.Subjects[0].Kind != "ServiceAccount" || binding.Subjects[0].Name != "prometheus" {
		t.Errorf("binding subjects = %+v, want the prometheus ServiceAccount", binding.Subjects)
	}
}

const knativeJob = "knative-queue-proxy"

func knativeScrape(t *testing.T, cfg prometheusConfig) (scrapeConfig, bool) {
	t.Helper()
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName == knativeJob {
			return sc, true
		}
	}
	return scrapeConfig{}, false
}

// TestPrometheusChart_KnativeJobIsOffByDefault guards that a cluster without
// Knative (PLATFORM_KNATIVE_ENABLED off) gets neither the Pod scrape job nor the
// pods RBAC it needs.
func TestPrometheusChart_KnativeJobIsOffByDefault(t *testing.T) {
	if _, ok := knativeScrape(t, renderPrometheusConfig(t)); ok {
		t.Fatalf("scrape_configs has %s although knativeFunctions.enabled defaults to false", knativeJob)
	}
	role := renderOne[clusterRole](t, "ClusterRole", "--set=iamNodeAgent.enabled=false", "--set=annotatedPods.enabled=false", "--set=traefik.enabled=false")
	for _, r := range role.Rules {
		for _, res := range r.Resources {
			if res == "pods" {
				t.Errorf("ClusterRole grants pods although knativeFunctions is disabled")
			}
		}
	}
}

// TestPrometheusChart_KnativeJobLabelsQueueProxySeriesWithTheFunction guards
// the contract services/workloadobs/query.go's functionPromQuery relies on:
// kn_serving_invocation_duration_seconds_* carries no Function label, so the Pod
// job must copy namespace and paas.dev/workload-id onto the series, and only
// scrape Function Pods in tenant Environment namespaces.
func TestPrometheusChart_KnativeJobLabelsQueueProxySeriesWithTheFunction(t *testing.T) {
	sc, ok := knativeScrape(t, renderPrometheusConfig(t, "--set=knativeFunctions.enabled=true"))
	if !ok {
		t.Fatalf("scrape_configs has no %s job with knativeFunctions.enabled=true", knativeJob)
	}
	if len(sc.KubernetesSDConfigs) != 1 || sc.KubernetesSDConfigs[0].Role != "pod" {
		t.Fatalf("kubernetes_sd_configs = %+v, want one role: pod", sc.KubernetesSDConfigs)
	}
	keeps := map[string]string{}
	targets := map[string]string{}
	for _, rc := range sc.RelabelConfigs {
		switch {
		case rc.Action == "keep" && len(rc.SourceLabels) == 1:
			keeps[rc.SourceLabels[0]] = rc.Regex
		case rc.Action == "" || rc.Action == "replace":
			if len(rc.SourceLabels) == 1 {
				targets[rc.TargetLabel] = rc.SourceLabels[0]
			}
		}
	}
	if re := regexp.MustCompile("^(?:" + keeps["__meta_kubernetes_namespace"] + ")$"); !re.MatchString("env-0f2c") || re.MatchString("knative-serving") {
		t.Errorf("namespace keep regex %q must match env-<id> only", keeps["__meta_kubernetes_namespace"])
	}
	if keeps["__meta_kubernetes_pod_label_paas_dev_workload_kind"] != "function" {
		t.Errorf("workload-kind keep = %q, want function", keeps["__meta_kubernetes_pod_label_paas_dev_workload_kind"])
	}
	if keeps["__meta_kubernetes_pod_container_port_number"] != "9091" {
		t.Errorf("port keep = %q, want the queue-proxy metrics port 9091", keeps["__meta_kubernetes_pod_container_port_number"])
	}
	if targets["namespace"] != "__meta_kubernetes_namespace" {
		t.Errorf("namespace label comes from %q, want the Pod namespace", targets["namespace"])
	}
	if targets["workload_id"] != "__meta_kubernetes_pod_label_paas_dev_workload_id" {
		t.Errorf("workload_id comes from %q, want the paas.dev/workload-id Pod label", targets["workload_id"])
	}
}

// TestPrometheusChart_KnativeJobKeepsOnlyTheInvocationDurationFamilies guards the
// series count: the queue-proxy emits several histograms per Pod, and only the
// buckets and count of kn_serving_invocation_duration_seconds are read.
func TestPrometheusChart_KnativeJobKeepsOnlyTheInvocationDurationFamilies(t *testing.T) {
	sc, _ := knativeScrape(t, renderPrometheusConfig(t, "--set=knativeFunctions.enabled=true"))
	var names *regexp.Regexp
	for _, rc := range sc.MetricRelabelConfigs {
		if rc.Action == "keep" && len(rc.SourceLabels) == 1 && rc.SourceLabels[0] == "__name__" {
			names = regexp.MustCompile("^(?:" + rc.Regex + ")$")
		}
	}
	if names == nil {
		t.Fatalf("metric_relabel_configs = %+v, want a keep on __name__", sc.MetricRelabelConfigs)
	}
	for _, n := range []string{"kn_serving_invocation_duration_seconds_bucket", "kn_serving_invocation_duration_seconds_count"} {
		if !names.MatchString(n) {
			t.Errorf("name keep regex drops %s", n)
		}
	}
	for _, n := range []string{"kn_serving_invocation_duration_seconds_sum", "http_server_request_duration_seconds_bucket", "target_info"} {
		if names.MatchString(n) {
			t.Errorf("name keep regex keeps %s", n)
		}
	}
}

func TestPrometheusChart_KnativeJobAddsPodDiscoveryToTheClusterRole(t *testing.T) {
	role := renderOne[clusterRole](t, "ClusterRole", "--set=knativeFunctions.enabled=true")
	var verbs []string
	for _, r := range role.Rules {
		for _, res := range r.Resources {
			if res == "pods" {
				verbs = r.Verbs
			}
		}
	}
	if strings.Join(verbs, ",") != "get,list,watch" {
		t.Errorf("verbs on pods = %v, want get,list,watch", verbs)
	}
}

const cnpgJob = "cnpg-postgres"

func cnpgScrape(cfg prometheusConfig) (scrapeConfig, bool) {
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName == cnpgJob {
			return sc, true
		}
	}
	return scrapeConfig{}, false
}

func TestPrometheusChart_CloudNativePGJobIsOffByDefault(t *testing.T) {
	if _, ok := cnpgScrape(renderPrometheusConfig(t)); ok {
		t.Fatalf("scrape_configs has %s although cloudnativePG.enabled defaults to false", cnpgJob)
	}
}

// TestPrometheusChart_CloudNativePGJobLabelsExporterSeriesWithTheDatabase guards the
// contract services/database/usage_prometheus.go relies on: every series carries the
// Pod's namespace, the Database id (the cnpg.io/cluster label) and the instance role,
// and only instance Pods of tenant Environment namespaces on the exporter port are scraped.
func TestPrometheusChart_CloudNativePGJobLabelsExporterSeriesWithTheDatabase(t *testing.T) {
	sc, ok := cnpgScrape(renderPrometheusConfig(t, "--set=cloudnativePG.enabled=true"))
	if !ok {
		t.Fatalf("scrape_configs has no %s job with cloudnativePG.enabled=true", cnpgJob)
	}
	if len(sc.KubernetesSDConfigs) != 1 || sc.KubernetesSDConfigs[0].Role != "pod" {
		t.Fatalf("kubernetes_sd_configs = %+v, want one role: pod", sc.KubernetesSDConfigs)
	}
	keeps := map[string]string{}
	targets := map[string]string{}
	for _, rc := range sc.RelabelConfigs {
		switch {
		case rc.Action == "keep" && len(rc.SourceLabels) == 1:
			keeps[rc.SourceLabels[0]] = rc.Regex
		case rc.Action == "" || rc.Action == "replace":
			if len(rc.SourceLabels) == 1 {
				targets[rc.TargetLabel] = rc.SourceLabels[0]
			}
		}
	}
	if re := regexp.MustCompile("^(?:" + keeps["__meta_kubernetes_namespace"] + ")$"); !re.MatchString("env-0f2c") || re.MatchString("cnpg-system") {
		t.Errorf("namespace keep regex %q must match env-<id> only", keeps["__meta_kubernetes_namespace"])
	}
	if keeps["__meta_kubernetes_pod_label_cnpg_io_podRole"] != "instance" {
		t.Errorf("podRole keep = %q, want instance", keeps["__meta_kubernetes_pod_label_cnpg_io_podRole"])
	}
	if keeps["__meta_kubernetes_pod_container_port_number"] != "9187" {
		t.Errorf("port keep = %q, want the exporter port 9187", keeps["__meta_kubernetes_pod_container_port_number"])
	}
	for label, source := range map[string]string{
		"namespace":   "__meta_kubernetes_namespace",
		"database_id": "__meta_kubernetes_pod_label_cnpg_io_cluster",
		"role":        "__meta_kubernetes_pod_label_cnpg_io_instanceRole",
		"pod":         "__meta_kubernetes_pod_name",
	} {
		if targets[label] != source {
			t.Errorf("%s comes from %q, want %q", label, targets[label], source)
		}
	}
}

// TestPrometheusChart_CloudNativePGJobKeepsOnlyTheSeriesGetUsageReads guards the series
// count: the exporter emits hundreds of series per Pod and only these two are read.
func TestPrometheusChart_CloudNativePGJobKeepsOnlyTheSeriesGetUsageReads(t *testing.T) {
	sc, _ := cnpgScrape(renderPrometheusConfig(t, "--set=cloudnativePG.enabled=true"))
	var names *regexp.Regexp
	for _, rc := range sc.MetricRelabelConfigs {
		if rc.Action == "keep" && len(rc.SourceLabels) == 1 && rc.SourceLabels[0] == "__name__" {
			names = regexp.MustCompile("^(?:" + rc.Regex + ")$")
		}
	}
	if names == nil {
		t.Fatalf("metric_relabel_configs = %+v, want a keep on __name__", sc.MetricRelabelConfigs)
	}
	for _, n := range []string{"cnpg_pg_database_size_bytes", "cnpg_backends_total"} {
		if !names.MatchString(n) {
			t.Errorf("name keep regex drops %s", n)
		}
	}
	for _, n := range []string{"cnpg_pg_stat_database_xact_commit", "cnpg_collector_up", "go_goroutines"} {
		if names.MatchString(n) {
			t.Errorf("name keep regex keeps %s", n)
		}
	}
}

func TestPrometheusChart_CloudNativePGJobAddsPodDiscoveryToTheClusterRole(t *testing.T) {
	role := renderOne[clusterRole](t, "ClusterRole", "--set=cloudnativePG.enabled=true")
	var verbs []string
	for _, r := range role.Rules {
		for _, res := range r.Resources {
			if res == "pods" {
				verbs = r.Verbs
			}
		}
	}
	if strings.Join(verbs, ",") != "get,list,watch" {
		t.Errorf("verbs on pods = %v, want get,list,watch", verbs)
	}
}

// TestPrometheusChart_PlatformPostgresJobCoversEveryListedNamespace: the filer metadata Postgres
// lives outside the platform Postgres' namespace, and its stale backup must alert as well (OPS-04).
func TestPrometheusChart_PlatformPostgresJobCoversEveryListedNamespace(t *testing.T) {
	cfg := renderPrometheusConfig(t, "--set=cloudnativePG.enabled=true",
		"--set=cloudnativePG.platformNamespaces={postgres,paas-storage}")
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName != "platform-postgres" {
			continue
		}
		for _, rc := range sc.RelabelConfigs {
			if rc.Action != "keep" || len(rc.SourceLabels) != 1 || rc.SourceLabels[0] != "__meta_kubernetes_namespace" {
				continue
			}
			re := regexp.MustCompile("^(?:" + rc.Regex + ")$")
			if !re.MatchString("postgres") || !re.MatchString("paas-storage") || re.MatchString("env-0f2c") {
				t.Fatalf("namespace keep regex = %q, want postgres and paas-storage only", rc.Regex)
			}
			return
		}
		t.Fatal("platform-postgres has no keep on the namespace")
	}
	t.Fatal("no platform-postgres job")
}

const nodeAgentJob = "iam-nodeagent"

func nodeAgentScrape(cfg prometheusConfig) (scrapeConfig, bool) {
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName == nodeAgentJob {
			return sc, true
		}
	}
	return scrapeConfig{}, false
}

// TestPrometheusChart_NodeAgentIsScrapedPerPodNotThroughAService guards that the
// DaemonSet (no Service) is discovered per Pod: a static DNS target would resolve
// to a single node's agent and silently skip the rest.
func TestPrometheusChart_NodeAgentIsScrapedPerPodNotThroughAService(t *testing.T) {
	sc, ok := nodeAgentScrape(renderPrometheusConfig(t))
	if !ok {
		t.Fatalf("scrape_configs has no %s job by default", nodeAgentJob)
	}
	if len(sc.StaticConfigs) != 0 {
		t.Errorf("static_configs = %+v, want none (Pod discovery only)", sc.StaticConfigs)
	}
	if len(sc.KubernetesSDConfigs) != 1 || sc.KubernetesSDConfigs[0].Role != "pod" {
		t.Fatalf("kubernetes_sd_configs = %+v, want one role: pod", sc.KubernetesSDConfigs)
	}
	keeps := map[string]string{}
	targets := map[string]string{}
	for _, rc := range sc.RelabelConfigs {
		switch {
		case rc.Action == "keep" && len(rc.SourceLabels) == 1:
			keeps[rc.SourceLabels[0]] = rc.Regex
		case rc.Action == "" || rc.Action == "replace":
			if len(rc.SourceLabels) == 1 {
				targets[rc.TargetLabel] = rc.SourceLabels[0]
			}
		}
	}
	if keeps["__meta_kubernetes_namespace"] != "iam" {
		t.Errorf("namespace keep = %q, want iam", keeps["__meta_kubernetes_namespace"])
	}
	if keeps["__meta_kubernetes_pod_label_app"] != "iam-nodeagent" {
		t.Errorf("app label keep = %q, want iam-nodeagent", keeps["__meta_kubernetes_pod_label_app"])
	}
	if keeps["__meta_kubernetes_pod_container_port_number"] != "8085" {
		t.Errorf("port keep = %q, want the metrics port 8085", keeps["__meta_kubernetes_pod_container_port_number"])
	}
	if targets["node"] != "__meta_kubernetes_pod_node_name" {
		t.Errorf("node label comes from %q, want the Pod's node name", targets["node"])
	}
}

func TestPrometheusChart_NodeAgentJobCanBeDisabled(t *testing.T) {
	if _, ok := nodeAgentScrape(renderPrometheusConfig(t, "--set=iamNodeAgent.enabled=false")); ok {
		t.Fatalf("scrape_configs has %s although iamNodeAgent.enabled=false", nodeAgentJob)
	}
}

func TestPrometheusChart_NodeAgentJobAddsPodDiscoveryToTheClusterRole(t *testing.T) {
	role := renderOne[clusterRole](t, "ClusterRole")
	var verbs []string
	for _, r := range role.Rules {
		for _, res := range r.Resources {
			if res == "pods" {
				verbs = r.Verbs
			}
		}
	}
	if strings.Join(verbs, ",") != "get,list,watch" {
		t.Errorf("verbs on pods = %v, want get,list,watch", verbs)
	}
}

// TestPrometheusChart_ConfigChangeRollsThePod guards the Pod picking up a changed scrape
// config: Prometheus reads prometheus.yml only at start and the chart has no reload sidecar,
// so without a config checksum on the Pod template a `helm upgrade` that adds a job leaves
// the running server on the old config (found on the kind stack: the cnpg-postgres job was in
// the ConfigMap but never scraped, so Database usage stayed unmeasured).
func TestPrometheusChart_ConfigChangeRollsThePod(t *testing.T) {
	checksum := func(extra ...string) string {
		out := string(renderNamed(t, "Deployment", "prometheus", extra...))
		m := regexp.MustCompile(`checksum/config:\s*"?([0-9a-f]{64})"?`).FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("Pod template has no checksum/config annotation")
		}
		return m[1]
	}
	if checksum() == checksum("--set=cloudnativePG.enabled=true") {
		t.Fatal("checksum/config did not change when the scrape config changed")
	}
}

const orchestratorJob = "orchestrator"

func orchestratorScrape(cfg prometheusConfig) (scrapeConfig, bool) {
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName == orchestratorJob {
			return sc, true
		}
	}
	return scrapeConfig{}, false
}

func TestPrometheusChart_OrchestratorJobIsOffByDefault(t *testing.T) {
	if _, ok := orchestratorScrape(renderPrometheusConfig(t)); ok {
		t.Fatalf("scrape_configs has %s although orchestrator.enabled defaults to false", orchestratorJob)
	}
}

// TestPrometheusChart_OrchestratorJobScrapesOnlyTheOrchestratorMetricsPort guards the source of
// paas_crd_objects, which rules/function-revision-alerts.yml reads. The orchestrator has no Service,
// so it is discovered per Pod, in its own namespace, on the metrics port.
func TestPrometheusChart_OrchestratorJobScrapesOnlyTheOrchestratorMetricsPort(t *testing.T) {
	sc, ok := orchestratorScrape(renderPrometheusConfig(t, "--set=orchestrator.enabled=true"))
	if !ok {
		t.Fatalf("scrape_configs has no %s job with orchestrator.enabled=true", orchestratorJob)
	}
	if len(sc.KubernetesSDConfigs) != 1 || sc.KubernetesSDConfigs[0].Role != "pod" {
		t.Fatalf("kubernetes_sd_configs = %+v, want one role: pod", sc.KubernetesSDConfigs)
	}
	keeps := map[string]string{}
	for _, rc := range sc.RelabelConfigs {
		if rc.Action == "keep" && len(rc.SourceLabels) == 1 {
			keeps[rc.SourceLabels[0]] = rc.Regex
		}
	}
	if keeps["__meta_kubernetes_namespace"] != "paas-system" {
		t.Errorf("namespace keep = %q, want paas-system", keeps["__meta_kubernetes_namespace"])
	}
	if keeps["__meta_kubernetes_pod_label_app"] != "orchestrator" {
		t.Errorf("app label keep = %q, want orchestrator", keeps["__meta_kubernetes_pod_label_app"])
	}
	if keeps["__meta_kubernetes_pod_container_port_number"] != "9091" {
		t.Errorf("port keep = %q, want the metrics port 9091", keeps["__meta_kubernetes_pod_container_port_number"])
	}
	var names *regexp.Regexp
	for _, rc := range sc.MetricRelabelConfigs {
		if rc.Action == "keep" && len(rc.SourceLabels) == 1 && rc.SourceLabels[0] == "__name__" {
			names = regexp.MustCompile("^(?:" + rc.Regex + ")$")
		}
	}
	if names == nil || !names.MatchString("paas_crd_objects") || names.MatchString("controller_runtime_reconcile_total") {
		t.Errorf("metric_relabel_configs = %+v, want a keep on __name__ that passes only paas_crd_objects", sc.MetricRelabelConfigs)
	}
}

func TestPrometheusChart_OrchestratorJobAddsPodDiscoveryToTheClusterRole(t *testing.T) {
	// The other Pod-discovery jobs are off, so only the orchestrator job can ask for pods.
	role := renderOne[clusterRole](t, "ClusterRole", "--set=orchestrator.enabled=true",
		"--set=iamNodeAgent.enabled=false", "--set=knativeFunctions.enabled=false", "--set=cloudnativePG.enabled=false", "--set=traefik.enabled=false")
	var verbs []string
	for _, r := range role.Rules {
		for _, res := range r.Resources {
			if res == "pods" {
				verbs = r.Verbs
			}
		}
	}
	if strings.Join(verbs, ",") != "get,list,watch" {
		t.Errorf("verbs on pods = %v, want get,list,watch", verbs)
	}
}

// TestPrometheusChart_LoadsFunctionRevisionAlerts guards that the leak alerts are rendered and mounted
// where rule_files globs; without the mount Prometheus never loads them.
func TestPrometheusChart_LoadsFunctionRevisionAlerts(t *testing.T) {
	out := renderTemplate(t)
	for _, want := range []string{
		"function-revision-alerts.yml: |",
		"alert: FunctionRevisionsLeaking",
		"alert: FunctionVersionsLeaking",
		"mountPath: /etc/prometheus/rules/function-revision-alerts.yml",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart is missing %q", want)
		}
	}
}

// TestPrometheusChart_LoadsSeaweedFSDiskAlerts guards the SeaweedFS disk alerts (OPS-04): the
// rule must be rendered and mounted where rule_files globs.
func TestPrometheusChart_LoadsSeaweedFSDiskAlerts(t *testing.T) {
	out := renderTemplate(t)
	for _, want := range []string{
		"seaweedfs-disk-alerts.yml: |",
		"alert: SeaweedFSVolumeDiskNearFull",
		"alert: SeaweedFSVolumeDiskCritical",
		"alert: SeaweedFSVolumesReadOnly",
		"alert: SeaweedFSVolumeCopyDamaged",
		"alert: SeaweedFSVolumesUnderReplicated",
		"mountPath: /etc/prometheus/rules/seaweedfs-disk-alerts.yml",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart is missing %q", want)
		}
	}
}

// TestPrometheusChart_LoadsTenantNATSStorageAlerts guards the Tenant NATS reservation alerts:
// past its JetStream budget new Topics stop becoming ACTIVE, with nothing else firing.
func TestPrometheusChart_LoadsTenantNATSStorageAlerts(t *testing.T) {
	out := renderTemplate(t)
	for _, want := range []string{
		"tenant-nats-storage-alerts.yml: |",
		"alert: TenantNATSStorageReservedHigh",
		"alert: TenantNATSStorageReservedCritical",
		"max by (server) (minerva_pubsub_nats_storage_reserved_ratio)",
		"mountPath: /etc/prometheus/rules/tenant-nats-storage-alerts.yml",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart is missing %q", want)
		}
	}
}

// OPS-04: the platform Postgres (not a tenant Database) is scraped for backup freshness only.
func TestPrometheusChart_PlatformPostgresJobKeepsOnlyBackupFreshnessSeries(t *testing.T) {
	cfg := renderPrometheusConfig(t, "--set=cloudnativePG.enabled=true")
	var sc scrapeConfig
	found := false
	for _, c := range cfg.ScrapeConfigs {
		if c.JobName == "platform-postgres" {
			sc, found = c, true
		}
	}
	if !found {
		t.Fatal("scrape_configs has no platform-postgres job with cloudnativePG.enabled=true")
	}
	keeps := map[string]string{}
	for _, rc := range sc.RelabelConfigs {
		if rc.Action == "keep" && len(rc.SourceLabels) == 1 {
			keeps[rc.SourceLabels[0]] = rc.Regex
		}
	}
	if keeps["__meta_kubernetes_namespace"] != "postgres" {
		t.Errorf("namespace keep = %q, want postgres", keeps["__meta_kubernetes_namespace"])
	}
	if keeps["__meta_kubernetes_pod_container_port_number"] != "9187" {
		t.Errorf("port keep = %q, want 9187", keeps["__meta_kubernetes_pod_container_port_number"])
	}
	var names *regexp.Regexp
	for _, rc := range sc.MetricRelabelConfigs {
		if rc.Action == "keep" && len(rc.SourceLabels) == 1 && rc.SourceLabels[0] == "__name__" {
			names = regexp.MustCompile("^(?:" + rc.Regex + ")$")
		}
	}
	if names == nil {
		t.Fatal("no keep on __name__")
	}
	for _, n := range []string{
		"barman_cloud_cloudnative_pg_io_last_available_backup_timestamp",
		"barman_cloud_cloudnative_pg_io_last_failed_backup_timestamp",
		"cnpg_pg_stat_archiver_last_archived_time",
		"cnpg_pg_stat_archiver_last_failed_time",
	} {
		if !names.MatchString(n) {
			t.Errorf("name keep drops %s", n)
		}
	}
	if names.MatchString("cnpg_pg_database_size_bytes") {
		t.Error("name keep must not keep the GetUsage series for the platform database")
	}
}

// The pooler's exporter is another port on another kind of Pod, so it needs its own job. Without it
// PlatformPostgresPoolerWaiting has no series to read and never fires.
func TestPrometheusChart_ScrapesThePlatformPoolersForWaitingClientsOnly(t *testing.T) {
	// Arrange / Act
	cfg := renderPrometheusConfig(t, "--set=cloudnativePG.enabled=true",
		"--set=cloudnativePG.platformNamespaces={postgres,paas-storage}")

	// Assert
	for _, c := range cfg.ScrapeConfigs {
		if c.JobName != "platform-postgres-pooler" {
			continue
		}
		keeps := map[string]string{}
		for _, rc := range c.RelabelConfigs {
			if rc.Action == "keep" && len(rc.SourceLabels) == 1 {
				keeps[rc.SourceLabels[0]] = rc.Regex
			}
		}
		for label, want := range map[string]string{
			"__meta_kubernetes_namespace":                 "postgres|paas-storage",
			"__meta_kubernetes_pod_label_cnpg_io_podRole": "pooler",
			"__meta_kubernetes_pod_container_port_number": "9127",
			// A stopped node leaves finished Pods behind; they would sit at up == 0.
			"__meta_kubernetes_pod_phase": "Running",
		} {
			if keeps[label] != want {
				t.Errorf("keep on %s = %q, want %q", label, keeps[label], want)
			}
		}
		if len(c.MetricRelabelConfigs) != 1 || c.MetricRelabelConfigs[0].Regex != "cnpg_pgbouncer_pools_(maxwait|cl_waiting)" {
			t.Errorf("metric keep = %+v", c.MetricRelabelConfigs)
		}
		return
	}
	t.Fatal("no platform-postgres-pooler job with cloudnativePG.enabled=true")
}

func TestPrometheusChart_PlatformPostgresJobIsOffByDefault(t *testing.T) {
	for _, c := range renderPrometheusConfig(t).ScrapeConfigs {
		if c.JobName == "platform-postgres" {
			t.Fatal("platform-postgres job present although cloudnativePG.enabled defaults to false")
		}
	}
}

// The data volume is ReadWriteOnce and the store is single-process, so a rolling
// update would start a second instance against the same data and never finish.
func TestPrometheusChart_StopsTheOldPodBeforeStartingTheNewOne(t *testing.T) {
	d := renderOne[deployment](t, "Deployment")
	if d.Spec.Strategy.Type != "Recreate" {
		t.Errorf("strategy = %q, want Recreate", d.Spec.Strategy.Type)
	}
}
