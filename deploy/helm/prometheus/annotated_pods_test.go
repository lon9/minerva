package prometheuschart

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const annotatedPodsJob = "annotated-pods"

func annotatedPodsScrape(cfg prometheusConfig) (scrapeConfig, bool) {
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName == annotatedPodsJob {
			return sc, true
		}
	}
	return scrapeConfig{}, false
}

func TestPrometheusChart_ScrapesPodsThatOptInByAnnotation(t *testing.T) {
	sc, ok := annotatedPodsScrape(renderPrometheusConfig(t))
	if !ok {
		t.Fatalf("scrape_configs has no %s job by default", annotatedPodsJob)
	}
	if len(sc.KubernetesSDConfigs) != 1 || sc.KubernetesSDConfigs[0].Role != "pod" {
		t.Fatalf("kubernetes_sd_configs = %+v, want one role: pod", sc.KubernetesSDConfigs)
	}
	keeps := map[string]string{}
	replaces := map[string]string{}
	for _, rc := range sc.RelabelConfigs {
		switch {
		case rc.Action == "keep" && len(rc.SourceLabels) == 1:
			keeps[rc.SourceLabels[0]] = rc.Regex
		case (rc.Action == "" || rc.Action == "replace") && rc.TargetLabel != "":
			replaces[rc.TargetLabel] = rc.SourceLabels[len(rc.SourceLabels)-1]
		}
	}
	if keeps["__meta_kubernetes_pod_annotation_paas_dev_scrape"] != "true" {
		t.Errorf("scrape annotation keep = %q, want true", keeps["__meta_kubernetes_pod_annotation_paas_dev_scrape"])
	}
	if keeps["__meta_kubernetes_pod_phase"] != "Running" {
		t.Errorf("phase keep = %q, want Running (finished Pods would sit at up == 0)", keeps["__meta_kubernetes_pod_phase"])
	}
	if replaces["__address__"] != "__meta_kubernetes_pod_annotation_paas_dev_scrape_port" {
		t.Errorf("__address__ port comes from %q, want the paas.dev/scrape-port annotation", replaces["__address__"])
	}
	if replaces["job"] != "__meta_kubernetes_pod_label_app" {
		t.Errorf("job label comes from %q, want the app label so each service has its own job", replaces["job"])
	}
}

// Third-party Pods (cert-manager, Traefik, Flagger, Cilium) already carry prometheus.io/scrape.
// Following that convention would scrape them a second time without their keepMetrics filter
// (ADR-0099 4.), so the job opts in by minerva's own paas.dev/ annotations only.
func TestPrometheusChart_AnnotatedPodsIgnoresTheThirdPartyPrometheusIoConvention(t *testing.T) {
	sc, ok := annotatedPodsScrape(renderPrometheusConfig(t))
	if !ok {
		t.Fatalf("scrape_configs has no %s job", annotatedPodsJob)
	}
	for _, rc := range sc.RelabelConfigs {
		for _, l := range rc.SourceLabels {
			if strings.Contains(l, "prometheus_io") {
				t.Errorf("relabel source %q follows the prometheus.io convention third-party Pods already use", l)
			}
		}
	}
}

func TestPrometheusChart_AnnotatedPodsJobCanBeDisabled(t *testing.T) {
	if _, ok := annotatedPodsScrape(renderPrometheusConfig(t, "--set=annotatedPods.enabled=false")); ok {
		t.Fatalf("scrape_configs has %s although annotatedPods.enabled=false", annotatedPodsJob)
	}
}

func TestPrometheusChart_AnnotatedPodsJobNeedsPodDiscoveryRBAC(t *testing.T) {
	role := renderOne[clusterRole](t, "ClusterRole",
		"--set=iamNodeAgent.enabled=false", "--set=cadvisor.enabled=false", "--set=traefik.enabled=false")
	for _, r := range role.Rules {
		for _, res := range r.Resources {
			if res == "pods" {
				return
			}
		}
	}
	t.Fatal("ClusterRole has no pods rule although annotatedPods is the only Pod discovery job on")
}

// scrapedByAnnotation lists the processes that serve /metrics but have no static scrapeTargets
// entry, with the Deployment that must carry the paas.dev/scrape annotations and the Helm
// expression (or literal) of the port /metrics is served on. The *-admin services serve it on
// their tenant HTTP listener; the controllers and workers on a dedicated metrics port.
var scrapedByAnnotation = []struct {
	chart, file, port string
}{
	// These six were static scrapeTargets (a Service DNS name): a service this stack does not
	// install then sat at up == 0 for good, and a Service spreads each scrape over its replicas.
	{"iam-authz", "deployment.yaml", ".Values.listen.httpPort"},
	{"iam-admin", "deployment.yaml", ".Values.listen.httpPort"},
	{"project-admin", "deployment.yaml", ".Values.listen.httpPort"},
	{"application-admin", "deployment.yaml", ".Values.listen.httpPort"},
	{"routing-admin", "deployment.yaml", ".Values.service.httpPort"},
	{"metering-admin", "deployment.yaml", ".Values.service.httpPort"},
	{"ai-admin", "deployment.yaml", ".Values.service.httpPort"},
	{"secret-admin", "deployment.yaml", ".Values.service.httpPort"},
	// Already serve /metrics on their HTTP listener (observability.NewServiceMux).
	{"application-webhook", "deployment.yaml", ".Values.service.port"},
	{"workload-auth", "deployment.yaml", "$a.service.httpPort"},
	// A dedicated listener: its tenant and operator listeners are reachable through Traefik.
	{"mcp-adapter", "deployment.yaml", ".Values.service.metricsPort"},
	{"audit-admin", "deployment.yaml", ".Values.listen.httpPort"},
	{"audit-writer", "deployment.yaml", ".Values.service.metricsPort"},
	{"build-admin", "deployment.yaml", ".Values.listen.httpPort"},
	{"build-controller", "deployment.yaml", ".Values.metrics.port"},
	{"config-admin", "deployment.yaml", ".Values.listen.httpPort"},
	{"database-admin", "deployment.yaml", ".Values.service.httpPort"},
	{"kv-admin", "deployment.yaml", ".Values.service.httpPort"},
	{"function", "admin-deployment.yaml", "$a.service.httpPort"},
	{"function", "dispatcher-deployment.yaml", "$d.metricsPort"},
	{"notification-admin", "deployment.yaml", ".Values.listen.httpPort"},
	{"notification-worker", "deployment.yaml", ".Values.metricsPort"},
	{"organization-admin", "deployment.yaml", ".Values.listen.httpPort"},
	{"pubsub-admin", "deployment.yaml", ".Values.service.httpPort"},
	// registry-admin serves /metrics on the internal (operator) listener, not the public token one.
	{"registry-admin", "deployment.yaml", ".Values.service.operatorPort"},
	{"release-admin", "deployment.yaml", ".Values.listen.httpPort"},
	{"routing-controller", "deployment.yaml", ".Values.metrics.port"},
	{"storage-admin", "deployment.yaml", ".Values.listen.httpPort"},
	{"storage-controller", "deployment.yaml", ".Values.metrics.port"},
	{"workloadobs-admin", "deployment.yaml", ".Values.listen.httpPort"},
}

func TestServiceCharts_OptInToAnnotationScraping(t *testing.T) {
	for _, c := range scrapedByAnnotation {
		t.Run(c.chart+"/"+c.file, func(t *testing.T) {
			path := filepath.Join("..", c.chart, "templates", c.file)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			port := `"\{\{ ` + regexp.QuoteMeta(c.port) + ` \}\}"`
			want := regexp.MustCompile(`(?s)\n  template:\n    metadata:\n.*?      annotations:\n` +
				`        paas\.dev/scrape: "true"\n` +
				`        paas\.dev/scrape-port: ` + port + `\n`)
			if !want.Match(raw) {
				t.Errorf("%s: Pod template lacks paas.dev/scrape: \"true\" and paas.dev/scrape-port for %s", path, c.port)
			}
		})
	}
}

// requireScrapedByAnnotation fails unless the chart is in scrapedByAnnotation (whose rows
// TestServiceCharts_OptInToAnnotationScraping checks against the Pod template) and the
// annotated-pods job is on by default, so a rule that reads the chart's series has data.
func requireScrapedByAnnotation(t *testing.T, chart string) {
	t.Helper()
	if _, ok := annotatedPodsScrape(renderPrometheusConfig(t)); !ok {
		t.Fatalf("%s is scraped by annotation but the %s job is off by default", chart, annotatedPodsJob)
	}
	for _, c := range scrapedByAnnotation {
		if c.chart == chart {
			return
		}
	}
	t.Errorf("%s is not in scrapedByAnnotation, so nothing scrapes it", chart)
}

// Only the targets that need a keepMetrics filter (or are not minerva Pods) stay static; a
// service listed here that the stack does not install would sit at up == 0 for good.
func TestPrometheusChart_StaticTargetsAreOnlyThoseThatNeedAFilterOrAreNotServices(t *testing.T) {
	cfg := renderPrometheusConfig(t)
	want := map[string]bool{"cert-manager": true, "kube-state-metrics": true, "victorialogs": true, "alertmanager": true}
	for _, sc := range cfg.ScrapeConfigs {
		if len(sc.StaticConfigs) == 0 {
			continue
		}
		if !want[sc.JobName] {
			t.Errorf("job %s is a static target, want it scraped by annotation", sc.JobName)
		}
		delete(want, sc.JobName)
	}
	for job := range want {
		t.Errorf("static job %s is missing", job)
	}
}
