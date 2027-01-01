// Package traefikchart guards the control plane's Traefik chart (ADR-0096,
// ADR-0097): the entryPoints are the platform's contract, the internal one
// must never reach the public Service, and the file-provider config shipped
// to the pods is exactly deploy/helm/traefik/dynamic/*.yml. The tests need helm and, for
// the first run, the cached/reachable traefik repository, because the
// upstream chart is a dependency (charts/ is not committed).
package traefikchart

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"
)

type object struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Data map[string]string `yaml:"data"`
	Spec struct {
		Type  string `yaml:"type"`
		Ports []struct {
			Name       string `yaml:"name"`
			Port       int    `yaml:"port"`
			TargetPort any    `yaml:"targetPort"`
		} `yaml:"ports"`
		Selector map[string]any `yaml:"selector"`
		Ingress  []struct {
			From  []map[string]any `yaml:"from"`
			Ports []struct {
				Port int `yaml:"port"`
			} `yaml:"ports"`
		} `yaml:"ingress"`
		Template struct {
			Spec struct {
				Containers []struct {
					Args []string `yaml:"args"`
				} `yaml:"containers"`
				TopologySpreadConstraints []struct {
					MaxSkew           int    `yaml:"maxSkew"`
					TopologyKey       string `yaml:"topologyKey"`
					WhenUnsatisfiable string `yaml:"whenUnsatisfiable"`
				} `yaml:"topologySpreadConstraints"`
			} `yaml:"spec"`
		} `yaml:"template"`
		Controller  string   `yaml:"controller"`
		EntryPoints []string `yaml:"entryPoints"`
		Routes      []struct {
			Match    string `yaml:"match"`
			Priority int    `yaml:"priority"`
		} `yaml:"routes"`
		DefaultCertificate struct {
			SecretName string `yaml:"secretName"`
		} `yaml:"defaultCertificate"`
		Certificates []struct {
			SecretName string `yaml:"secretName"`
		} `yaml:"certificates"`
		MinVersion string `yaml:"minVersion"`
		ClientAuth struct {
			SecretNames    []string `yaml:"secretNames"`
			ClientAuthType string   `yaml:"clientAuthType"`
		} `yaml:"clientAuth"`
	} `yaml:"spec"`
}

// tempRoot holds the chart copy for the whole test binary; TestMain removes it.
var tempRoot string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "traefik-chart-")
	if err != nil {
		panic(err)
	}
	tempRoot = dir
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// buildChartCopy copies the chart to tempRoot and builds its dependencies there, once. `helm
// dependency build` creates and removes tmpcharts-<pid> inside the chart it is given, and other
// packages' tests render deploy/helm/traefik at the same time: built in place, it makes their
// `helm template` fail with "lstat .../tmpcharts-<pid>: no such file or directory".
var buildChartCopy = sync.OnceValues(func() (string, error) {
	dir := filepath.Join(tempRoot, "traefik")
	if err := os.CopyFS(dir, os.DirFS(".")); err != nil {
		return "", fmt.Errorf("copy the chart: %w", err)
	}
	if out, err := exec.Command("helm", "dependency", "build", dir).CombinedOutput(); err != nil {
		return "", fmt.Errorf("helm dependency build: %w\n%s", err, out)
	}
	return dir, nil
})

// chartDir is the chart to render: a private copy with its dependencies built.
func chartDir(t *testing.T) string {
	t.Helper()
	dir, err := buildChartCopy()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func render(t *testing.T, set ...string) []object {
	t.Helper()
	args := append([]string{"template", "traefik", chartDir(t), "--namespace", "traefik", "--set", "webTLS.terminatedUpstream=true"}, set...)
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm %s: %v\nstderr: %s", strings.Join(args, " "), err, stderr.String())
	}
	dec := yaml.NewDecoder(&stdout)
	var objs []object
	for {
		var o object
		if err := dec.Decode(&o); err != nil {
			break
		}
		if o.Kind != "" {
			objs = append(objs, o)
		}
	}
	return objs
}

func find(t *testing.T, objs []object, kind, name string) object {
	t.Helper()
	for _, o := range objs {
		if o.Kind == kind && o.Metadata.Name == name {
			return o
		}
	}
	t.Fatalf("%s %q not rendered", kind, name)
	return object{}
}

func portNames(o object) map[string]int {
	m := map[string]int{}
	for _, p := range o.Spec.Ports {
		m[p.Name] = p.Port
	}
	return m
}

func TestPublicServiceNeverCarriesTheInternalEntryPoint(t *testing.T) {
	objs := render(t)

	public := portNames(find(t, objs, "Service", "traefik"))
	if _, ok := public["internal"]; ok {
		t.Fatalf("public Service exposes the internal entryPoint: %v", public)
	}
	for name, want := range map[string]int{"web": 8000, "workload": 8002, "apps": 443, "appshttp": 80, "tenantnats": 4222} {
		if public[name] != want {
			t.Errorf("public Service port %s = %d, want %d (all: %v)", name, public[name], want, public)
		}
	}
	if public["metrics"] != 0 {
		t.Errorf("public Service exposes metrics: %v", public)
	}

	internal := find(t, objs, "Service", "traefik-internal")
	if internal.Spec.Type != "ClusterIP" {
		t.Errorf("internal Service type = %q, want ClusterIP", internal.Spec.Type)
	}
	if got := portNames(internal); len(got) != 1 || got["internal"] != 8001 {
		t.Errorf("internal Service ports = %v, want only internal:8001", got)
	}
}

func TestMetricsServiceIsClusterIPForPrometheus(t *testing.T) {
	svc := find(t, render(t), "Service", "traefik-metrics")
	// The chart leaves the type out since 43.3; the API server then makes it a ClusterIP.
	if svc.Spec.Type != "" && svc.Spec.Type != "ClusterIP" {
		t.Errorf("metrics Service type = %q, want ClusterIP", svc.Spec.Type)
	}
	if got := portNames(svc); got["metrics"] != 9100 {
		t.Errorf("metrics Service ports = %v, want metrics:9100", got)
	}
}

func TestTraefikArgsFixTheEntryPointsAndTenantIsolation(t *testing.T) {
	d := find(t, render(t), "Deployment", "traefik")
	args := strings.Join(d.Spec.Template.Spec.Containers[0].Args, "\n")
	for _, want := range []string{
		"--entryPoints.internal.address=:8001/tcp",
		"--entryPoints.workload.address=:8002/tcp",
		"--entryPoints.tenantnats.address=:9422/tcp",
		"--entryPoints.apps.address=:9443/tcp",
		"--entryPoints.apps.http.middlewares=traefik-apps-default@kubernetescrd",
		"--providers.file.directory=/etc/traefik/dynamic",
		"--providers.kubernetesingress.ingressClass=acme-solver",
		"--metrics.prometheus.addServicesLabels=true",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("Traefik args lack %q\n%s", want, args)
		}
	}
	if strings.Contains(args, "entryPoints.appshttp.http.redirections") {
		t.Errorf("appshttp must not redirect at the entryPoint level (it would bounce the ACME challenge, ADR-0105)\n%s", args)
	}
	// false is Traefik's default, so the chart emits no flag for it.
	if strings.Contains(strings.ToLower(args), "allowcrossnamespace=true") {
		t.Error("allowCrossNamespace must stay false")
	}
}

// TestDynamicConfigIsExactlyDynamicDir fails when the chart's copy of the
// routers drifts from the files the router tests guard, or when a production
// file is left out. local/ is dev-only and must not ship.
func TestDynamicConfigIsExactlyDynamicDir(t *testing.T) {
	cm := find(t, render(t), "ConfigMap", "minerva-traefik-dynamic")

	matches, err := filepath.Glob("dynamic/*.yml")
	if err != nil || len(matches) == 0 {
		t.Fatalf("no deploy/helm/traefik/dynamic/*.yml found: %v", err)
	}
	if len(cm.Data) != len(matches) {
		t.Errorf("ConfigMap has %d files, dynamic/ has %d", len(cm.Data), len(matches))
	}
	for _, path := range matches {
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := cm.Data[filepath.Base(path)]
		if !ok {
			t.Errorf("%s missing from the ConfigMap", filepath.Base(path))
			continue
		}
		if strings.TrimSpace(got) != strings.TrimSpace(string(want)) {
			t.Errorf("%s differs from dynamic/", filepath.Base(path))
		}
	}
}

func TestDynamicConfigMapNameMatchesTheMountedVolume(t *testing.T) {
	raw, err := os.ReadFile("values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Name    string `yaml:"dynamicConfigMapName"`
		Traefik struct {
			Volumes []struct {
				Name string `yaml:"name"`
			} `yaml:"volumes"`
		} `yaml:"traefik"`
	}
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Traefik.Volumes) == 0 || v.Traefik.Volumes[0].Name != v.Name {
		t.Errorf("volume %v does not mount ConfigMap %q", v.Traefik.Volumes, v.Name)
	}
}

func TestAppsDefaultsMatchTheDevClusterManifests(t *testing.T) {
	objs := render(t)
	for _, name := range []string{"apps-ratelimit", "apps-ratelimit-host", "apps-body-limit", "apps-default"} {
		find(t, objs, "Middleware", name)
	}
	if got := find(t, objs, "TLSStore", "default").Spec.DefaultCertificate.SecretName; got != "apps-wildcard-tls" {
		t.Errorf("default certificate Secret = %q, want apps-wildcard-tls", got)
	}
}

func TestPlainHTTPRedirectIsTheLowestPriorityRouter(t *testing.T) {
	objs := render(t)
	find(t, objs, "Middleware", "redirect-https")
	ir := find(t, objs, "IngressRoute", "http-to-https")
	if ir.Metadata.Namespace != "traefik" {
		t.Errorf("IngressRoute namespace = %q, want traefik", ir.Metadata.Namespace)
	}
	if len(ir.Spec.EntryPoints) != 1 || ir.Spec.EntryPoints[0] != "appshttp" {
		t.Errorf("entryPoints = %v, want [appshttp]", ir.Spec.EntryPoints)
	}
	if len(ir.Spec.Routes) != 1 || ir.Spec.Routes[0].Priority != 1 || ir.Spec.Routes[0].Match != "HostRegexp(`.+`)" {
		t.Errorf("routes = %+v, want one HostRegexp(`.+`) route with priority 1", ir.Spec.Routes)
	}
}

func TestAcmeSolverIngressClassIsServedByTraefik(t *testing.T) {
	ic := find(t, render(t), "IngressClass", "acme-solver")
	if ic.Spec.Controller != "traefik.io/ingress-controller" {
		t.Errorf("controller = %q, want traefik.io/ingress-controller", ic.Spec.Controller)
	}
}

func TestNetworkPolicy(t *testing.T) {
	t.Run("internal and metrics are closed until peers are listed", func(t *testing.T) {
		np := find(t, render(t), "NetworkPolicy", "traefik-ingress")
		for _, rule := range np.Spec.Ingress {
			for _, p := range rule.Ports {
				if p.Port == 8001 || p.Port == 9100 {
					t.Errorf("port %d open: %+v", p.Port, rule)
				}
			}
		}
	})

	t.Run("listed peers get the internal entryPoint only", func(t *testing.T) {
		np := find(t, render(t,
			"--set-json", `networkPolicy.internalFrom=[{"namespaceSelector":{"matchLabels":{"kubernetes.io/metadata.name":"iam"}}}]`,
		), "NetworkPolicy", "traefik-ingress")
		var n int
		for _, rule := range np.Spec.Ingress {
			for _, p := range rule.Ports {
				if p.Port != 8001 {
					continue
				}
				n++
				if len(rule.From) != 1 || len(rule.Ports) != 1 {
					t.Errorf("internal rule = %+v", rule)
				}
			}
		}
		if n != 1 {
			t.Errorf("rules for 8001 = %d, want 1", n)
		}
	})

	t.Run("workload entryPoint is open to any source until workloadFrom is set", func(t *testing.T) {
		np := find(t, render(t), "NetworkPolicy", "traefik-ingress")
		var n int
		for _, rule := range np.Spec.Ingress {
			for _, p := range rule.Ports {
				if p.Port == 8002 {
					n++
					if len(rule.From) != 0 {
						t.Errorf("workload rule restricted by default: %+v", rule)
					}
				}
			}
		}
		if n != 1 {
			t.Errorf("rules for 8002 = %d, want 1", n)
		}
	})

	t.Run("workloadFrom limits only the workload entryPoint", func(t *testing.T) {
		np := find(t, render(t,
			"--set-json", `networkPolicy.workloadFrom=[{"ipBlock":{"cidr":"203.0.113.10/32"}},{"ipBlock":{"cidr":"203.0.113.11/32"}}]`,
		), "NetworkPolicy", "traefik-ingress")
		var workload, open int
		for _, rule := range np.Spec.Ingress {
			for _, p := range rule.Ports {
				switch p.Port {
				case 8002:
					workload++
					if len(rule.From) != 2 || len(rule.Ports) != 1 {
						t.Errorf("workload rule = %+v, want 2 peers and only port 8002", rule)
					}
				case 8000, 9422, 9443, 9080:
					open++
					if len(rule.From) != 0 {
						t.Errorf("port %d was restricted too: %+v", p.Port, rule)
					}
				}
			}
		}
		if workload != 1 {
			t.Errorf("rules for 8002 = %d, want 1", workload)
		}
		if open != 4 {
			t.Errorf("open public ports = %d, want 4 (web, tenantnats, apps, appshttp)", open)
		}
	})

	t.Run("can be disabled", func(t *testing.T) {
		for _, o := range render(t, "--set", "networkPolicy.enabled=false") {
			if o.Kind == "NetworkPolicy" {
				t.Fatal("NetworkPolicy rendered while disabled")
			}
		}
	})
}

// operatorHostRE picks the Host(`...`) names out of the production
// ServiceOperatorService routers.
var operatorHostRE = regexp.MustCompile("Host\\(`([^`]+)`\\)")

func TestOperatorEndpointsAreClusterDNSServices(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("dynamic", "service-operator-routers.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var hosts []string
	for _, m := range operatorHostRE.FindAllStringSubmatch(string(raw), -1) {
		hosts = append(hosts, m[1])
	}
	if len(hosts) == 0 {
		t.Fatal("no Host() rules found in service-operator-routers.yml")
	}
	sort.Strings(hosts)

	objs := render(t)
	internal := find(t, objs, "Service", "traefik-internal")
	for _, host := range hosts {
		name, ok := strings.CutSuffix(host, ".traefik.svc.cluster.local")
		if !ok {
			t.Errorf("router host %q is not a cluster DNS name in the traefik Namespace (ADR-0096 2.)", host)
			continue
		}
		svc := find(t, objs, "Service", name)
		if svc.Metadata.Namespace != "traefik" || svc.Spec.Type != "ClusterIP" {
			t.Errorf("Service %s: namespace %q type %q, want traefik ClusterIP", name, svc.Metadata.Namespace, svc.Spec.Type)
		}
		if got := portNames(svc); len(got) != 1 || got["internal"] != 8001 {
			t.Errorf("Service %s ports = %v, want only internal:8001", name, got)
		}
		for k, v := range internal.Spec.Selector {
			if svc.Spec.Selector[k] != v {
				t.Errorf("Service %s selector %v does not select the Traefik pods (%v)", name, svc.Spec.Selector, internal.Spec.Selector)
				break
			}
		}
	}
}

func TestOperatorServicesNeverJoinThePublicService(t *testing.T) {
	for _, o := range render(t) {
		if o.Kind == "Service" && o.Metadata.Name == "traefik" {
			continue
		}
		if o.Kind == "Service" && strings.HasSuffix(o.Metadata.Name, "-operator") && o.Spec.Type != "ClusterIP" {
			t.Errorf("Service %s is %s, want ClusterIP", o.Metadata.Name, o.Spec.Type)
		}
	}
}

// The Function gateway (ADR-0108, S9): fninternal is a cluster-only entryPoint
// reached through traefik-fn-internal, which the Orchestrator's per-Function
// ExternalName Services point at. It must never appear on the public Service.
func TestFunctionInternalEntryPoint(t *testing.T) {
	objs := render(t)

	t.Run("entryPoint is declared on 9082", func(t *testing.T) {
		d := find(t, objs, "Deployment", "traefik")
		args := strings.Join(d.Spec.Template.Spec.Containers[0].Args, "\n")
		if !strings.Contains(args, "--entryPoints.fninternal.address=:9082/tcp") {
			t.Errorf("Traefik args lack the fninternal entryPoint\n%s", args)
		}
	})

	t.Run("gateway Service is ClusterIP 80 to 9082 and selects Traefik", func(t *testing.T) {
		svc := find(t, objs, "Service", "traefik-fn-internal")
		if svc.Metadata.Namespace != "traefik" || svc.Spec.Type != "ClusterIP" {
			t.Errorf("namespace %q type %q, want traefik ClusterIP", svc.Metadata.Namespace, svc.Spec.Type)
		}
		if len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0].Port != 80 {
			t.Fatalf("ports = %+v, want one port 80", svc.Spec.Ports)
		}
		if got := svc.Spec.Ports[0].TargetPort; got != "fninternal" {
			t.Errorf("targetPort = %v, want fninternal", got)
		}
		internal := find(t, objs, "Service", "traefik-internal")
		for k, v := range internal.Spec.Selector {
			if svc.Spec.Selector[k] != v {
				t.Errorf("selector %v does not select the Traefik pods (%v)", svc.Spec.Selector, internal.Spec.Selector)
				break
			}
		}
	})

	t.Run("public Service never carries it", func(t *testing.T) {
		if _, ok := portNames(find(t, objs, "Service", "traefik"))["fninternal"]; ok {
			t.Error("public Service exposes fninternal")
		}
		if _, ok := portNames(find(t, objs, "Service", "traefik-internal"))["fninternal"]; ok {
			t.Error("control-plane internal Service exposes fninternal")
		}
	})

	t.Run("NetworkPolicy opens 9082 only to the configured peers", func(t *testing.T) {
		np := find(t, objs, "NetworkPolicy", "traefik-ingress")
		for _, p := range np.Spec.Ingress[0].Ports {
			if p.Port == 9082 {
				t.Error("9082 open to any source")
			}
		}
		var found bool
		for _, rule := range np.Spec.Ingress[1:] {
			for _, p := range rule.Ports {
				if p.Port == 9082 {
					found = len(rule.From) > 0
				}
			}
		}
		if !found {
			t.Errorf("no ingress rule with peers for 9082: %+v", np.Spec.Ingress)
		}
	})

	// Its routes carry no authentication: a Pod outside every Environment could call any Function.
	t.Run("only Environments and the trigger dispatcher reach it by default", func(t *testing.T) {
		raw, err := os.ReadFile("values.yaml")
		if err != nil {
			t.Fatal(err)
		}
		var v struct {
			NetworkPolicy struct {
				From []map[string]any `yaml:"functionInternalFrom"`
			} `yaml:"networkPolicy"`
		}
		if err := yaml.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		want := []map[string]any{
			{"namespaceSelector": map[string]any{"matchExpressions": []any{map[string]any{"key": "paas.dev/project-id", "operator": "Exists"}}}},
			{
				"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": "function"}},
				"podSelector":       map[string]any{"matchLabels": map[string]any{"app": "function-trigger-dispatcher"}},
			},
		}
		if !reflect.DeepEqual(v.NetworkPolicy.From, want) {
			t.Errorf("functionInternalFrom = %v, want %v", v.NetworkPolicy.From, want)
		}
	})

	t.Run("empty peers close it", func(t *testing.T) {
		np := find(t, render(t, "--set-json", `networkPolicy.functionInternalFrom=[]`), "NetworkPolicy", "traefik-ingress")
		for _, rule := range np.Spec.Ingress {
			for _, p := range rule.Ports {
				if p.Port == 9082 {
					t.Errorf("9082 still open: %+v", rule)
				}
			}
		}
	})
}

// docs/architecture/scalability-design.md 4.1: Traefik scales out with replicas only. The
// objects are off by default (one replica must stay drainable) and the
// upstream chart renders them when asked.
func TestScalingObjectsAreOffByDefault(t *testing.T) {
	for _, o := range render(t) {
		if o.Kind == "HorizontalPodAutoscaler" || o.Kind == "PodDisruptionBudget" {
			t.Errorf("%s %q rendered by default", o.Kind, o.Metadata.Name)
		}
	}
}

func TestScalingObjectsRenderWhenEnabled(t *testing.T) {
	objs := render(t,
		"--set", "traefik.autoscaling.enabled=true",
		"--set", "traefik.autoscaling.minReplicas=2",
		"--set", "traefik.autoscaling.maxReplicas=6",
		"--set", "traefik.podDisruptionBudget.enabled=true",
		"--set", "traefik.podDisruptionBudget.minAvailable=1",
		"--set", "traefik.resources.requests.cpu=100m",
	)
	find(t, objs, "HorizontalPodAutoscaler", "traefik")
	find(t, objs, "PodDisruptionBudget", "traefik")
}

func TestPodsSpreadAcrossNodesBestEffort(t *testing.T) {
	dep := find(t, render(t), "Deployment", "traefik")
	got := dep.Spec.Template.Spec.TopologySpreadConstraints
	keys := map[string]bool{}
	for _, c := range got {
		if c.WhenUnsatisfiable != "ScheduleAnyway" {
			t.Errorf("%s: %s would block scheduling on a small cluster", c.TopologyKey, c.WhenUnsatisfiable)
		}
		keys[c.TopologyKey] = true
	}
	if !keys["kubernetes.io/hostname"] || len(keys) != 1 {
		t.Errorf("spread over %v, want the nodes only: a node without a zone label would be ignored", keys)
	}
}

// TestWorkloadEntryPointTerminatesTLSItself: the mTLS routes on the workload entryPoint
// (iam-authz, OTLP) verify client certificates in Traefik, so the load balancer in front must be
// L4 and Traefik must hold the server certificate. Terminating TLS at the entryPoint also makes
// Traefik send X-Forwarded-Proto: https, which Hydra's tlsTermination requires.
func TestWorkloadEntryPointTerminatesTLSItself(t *testing.T) {
	d := find(t, render(t), "Deployment", "traefik")
	args := strings.Join(d.Spec.Template.Spec.Containers[0].Args, "\n")
	if !strings.Contains(args, "--entryPoints.workload.http.tls=true") {
		t.Errorf("workload entryPoint does not terminate TLS\n%s", args)
	}
	if strings.Contains(args, "--entryPoints.internal.http.tls=true") || strings.Contains(args, "--entryPoints.web.http.tls=true") {
		t.Errorf("only apps and workload terminate TLS at the entryPoint\n%s", args)
	}
}

// TestWorkloadMTLSSecretsAreReadByTraefik: the server pair and the client CA are two Secrets,
// matching what cert-manager issues (deploy/cluster/cert-manager/workload-mtls.yaml). Traefik reads
// them through the Kubernetes CRD provider (TLSStore, TLSOption), which watches Secrets: a rotated
// certificate or CA is served within seconds, without a restart. Mounting them as files and naming
// the paths in the file provider does not rotate (verified on kind, 2026-11-08).
func TestWorkloadMTLSSecretsAreReadByTraefik(t *testing.T) {
	objs := render(t)

	store := find(t, objs, "TLSStore", "default")
	if len(store.Spec.Certificates) != 1 || store.Spec.Certificates[0].SecretName != "minerva-workload-mtls" {
		t.Errorf("TLSStore certificates = %+v, want [minerva-workload-mtls] (SNI-selected; the apps wildcard stays the default)", store.Spec.Certificates)
	}
	if got := store.Spec.DefaultCertificate.SecretName; got != "apps-wildcard-tls" {
		t.Errorf("default certificate = %q: the workload certificate must not replace the apps wildcard", got)
	}

	for _, name := range []string{"workload-iam-authz-mtls", "workload-otlp-mtls"} {
		o := find(t, objs, "TLSOption", name)
		if o.Metadata.Namespace != "traefik" {
			t.Errorf("%s namespace = %q: the routers refer to it as traefik-%s@kubernetescrd", name, o.Metadata.Namespace, name)
		}
		if got := o.Spec.ClientAuth.SecretNames; len(got) != 1 || got[0] != "minerva-workload-client-ca" {
			t.Errorf("%s clientAuth.secretNames = %v, want [minerva-workload-client-ca] (only the client CA, never the server CA)", name, got)
		}
		if got := o.Spec.ClientAuth.ClientAuthType; got != "RequireAndVerifyClientCert" {
			t.Errorf("%s clientAuthType = %q (VerifyClientCertIfGiven lets a client without a certificate in)", name, got)
		}
		if got := o.Spec.MinVersion; got != "VersionTLS13" {
			t.Errorf("%s minVersion = %q, want VersionTLS13", name, got)
		}
	}
}

// TestWorkloadMTLSSecretsAreNotMountedAsFiles: a mounted copy would be a second source that
// looks live but is never re-read.
func TestWorkloadMTLSSecretsAreNotMountedAsFiles(t *testing.T) {
	cmd := exec.Command("helm", "template", "traefik", chartDir(t), "--namespace", "traefik", "--set", "webTLS.terminatedUpstream=true")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\n%s", err, stderr.String())
	}
	for _, bad := range []string{"/etc/traefik/workload-mtls", "/etc/traefik/workload-client-ca"} {
		if strings.Contains(stdout.String(), bad) {
			t.Errorf("rendered chart still references %q", bad)
		}
	}
}

// The web entryPoint serves plain HTTP; a release must say that a load balancer in front
// terminates TLS instead of leaving it as an unstated assumption (OPS-09, REQ-9).
func TestWebEntryPointTLSTerminationMustBeDeclared(t *testing.T) {
	// Arrange
	helm := func(set ...string) (string, error) {
		args := append([]string{"template", "traefik", chartDir(t), "--namespace", "traefik"}, set...)
		cmd := exec.Command("helm", args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		_, err := cmd.Output()
		return stderr.String(), err
	}

	// Act
	undeclaredOut, undeclaredErr := helm()
	_, declaredErr := helm("--set", "webTLS.terminatedUpstream=true")

	// Assert
	if undeclaredErr == nil {
		t.Fatal("rendered without webTLS.terminatedUpstream")
	}
	if !strings.Contains(undeclaredOut, "webTLS.terminatedUpstream") {
		t.Errorf("error does not name the value: %s", undeclaredOut)
	}
	if declaredErr != nil {
		t.Errorf("failed with webTLS.terminatedUpstream=true: %v", declaredErr)
	}
}

// A deployment can add dynamic files of its own next to the shipped ones (the
// Kind stack routes its local S3 host this way) without editing dynamic/.
func TestExtraDynamicConfigIsAddedToTheConfigMap(t *testing.T) {
	// Arrange / Act
	cm := find(t, render(t, `--set-string`, `extraDynamicConfig.local-extra\.yml=http: {}`), "ConfigMap", "minerva-traefik-dynamic")

	// Assert
	if got := strings.TrimSpace(cm.Data["local-extra.yml"]); got != "http: {}" {
		t.Errorf("local-extra.yml = %q, want the value from extraDynamicConfig", got)
	}
	matches, _ := filepath.Glob("dynamic/*.yml")
	if len(cm.Data) != len(matches)+1 {
		t.Errorf("ConfigMap has %d files, want the %d shipped plus the extra one", len(cm.Data), len(matches))
	}
}

// The shipped routers name their public hosts under minerva.example; an installation with its own
// domain would match none of them.
func TestPublicDomainReplacesThePlaceholderHostsInTheDynamicConfig(t *testing.T) {
	// Arrange
	render := func(sets ...string) string {
		args := []string{"template", "traefik", chartDir(t), "--namespace", "traefik", "--set", "webTLS.terminatedUpstream=true", "--show-only", "templates/dynamic-config.yaml"}
		for _, s := range sets {
			args = append(args, "--set", s)
		}
		out, err := exec.Command("helm", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("helm template: %v\n%s", err, out)
		}
		return string(out)
	}
	hosts := regexp.MustCompile(`Host(?:SNI)?\(` + "`" + `([a-z0-9.-]+)` + "`" + `\)`)
	publicHosts := func(rendered string) (got []string) {
		for _, m := range hosts.FindAllStringSubmatch(rendered, -1) {
			if !strings.HasSuffix(m[1], ".svc.cluster.local") {
				got = append(got, m[1])
			}
		}
		return got
	}

	// Act
	byDefault := publicHosts(render())
	replaced := publicHosts(render("publicDomain=mc.example.net"))

	// Assert
	if len(byDefault) == 0 || len(byDefault) != len(replaced) {
		t.Fatalf("hosts: %v by default, %v replaced", byDefault, replaced)
	}
	for i, host := range replaced {
		if !strings.HasSuffix(host, ".mc.example.net") || host != strings.Replace(byDefault[i], "minerva.example", "mc.example.net", 1) {
			t.Errorf("host %q was rendered as %q", byDefault[i], host)
		}
	}
}

// A later values file cannot delete a key an earlier one set (Helm drops a null only against the
// chart's own defaults), so a null entry means "no such file". The OCI installation layers over
// the dev stack's values and removes its Kind-only router this way.
func TestExtraDynamicConfigSkipsAnEntrySetToNull(t *testing.T) {
	// Arrange
	override := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(override, []byte("extraDynamicConfig:\n  gone.yml: null\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	cm := find(t, render(t, "--set-string", `extraDynamicConfig.gone\.yml=http: {}`, "--set-string", `extraDynamicConfig.kept\.yml=http: {}`, "-f", override, "--set", `extraDynamicConfig.dropped\.yml=null`), "ConfigMap", "minerva-traefik-dynamic")

	// Assert
	if _, ok := cm.Data["dropped.yml"]; ok {
		t.Errorf("a null entry became the file dropped.yml: %q", cm.Data["dropped.yml"])
	}
	if _, ok := cm.Data["kept.yml"]; !ok {
		t.Error("kept.yml is missing")
	}
}

// The public S3 route and the workload one must always reach the same object store: pointing only
// one at a new store would leave the other's traffic on the old one.
func TestStorageS3UpstreamIsOneValueForBothS3Routes(t *testing.T) {
	const def = "http://seaweedfs-s3.paas-storage.svc.cluster.local:8333"
	const shared = "https://s3.storage.example:8333"
	const own = "https://own.storage.example:8333"
	render := func(sets ...string) string {
		args := []string{"template", "traefik", chartDir(t), "--namespace", "traefik", "--set", "webTLS.terminatedUpstream=true", "--show-only", "templates/dynamic-config.yaml"}
		for _, s := range sets {
			args = append(args, "--set", s)
		}
		out, err := exec.Command("helm", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("helm template: %v\n%s", err, out)
		}
		return string(out)
	}
	tests := []struct {
		name string
		sets []string
		want string
	}{
		{"default", nil, def},
		{"shared global", []string{"global.storage.internalS3Endpoint=" + shared}, shared},
		{"own wins", []string{"global.storage.internalS3Endpoint=" + shared, "storageS3Upstream=" + own}, own},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := render(tc.sets...)
			if got := strings.Count(out, `url: "`+tc.want+`"`); got != 2 {
				t.Errorf("%d S3 upstreams use %s, want 2 (storage-s3 and workload-storage-s3)", got, tc.want)
			}
			for _, other := range []string{def, shared, own} {
				if other != tc.want && strings.Contains(out, other) {
					t.Errorf("%s remains beside %s", other, tc.want)
				}
			}
		})
	}
}

// A dedicated NATS cluster takes Tenant NATS traffic straight from its own load
// balancer (ADR-0150), so the Platform's Traefik must not listen for it. Setting
// ports.tenantnats.enabled=false is the one switch: the entryPoint, the Service port, the
// NetworkPolicy allowance and the SNI router all go with it.
func TestTenantNATSCanBeLeftToADedicatedCluster(t *testing.T) {
	// Arrange
	objs := render(t, "--set", "traefik.ports.tenantnats.enabled=false")

	// Act
	args := strings.Join(find(t, objs, "Deployment", "traefik").Spec.Template.Spec.Containers[0].Args, "\n")
	public := portNames(find(t, objs, "Service", "traefik"))
	cm := find(t, objs, "ConfigMap", "minerva-traefik-dynamic")
	np := find(t, objs, "NetworkPolicy", "traefik-ingress")

	// Assert
	if strings.Contains(args, "tenantnats") {
		t.Errorf("the tenantnats entryPoint is still configured\n%s", args)
	}
	if _, ok := public["tenantnats"]; ok {
		t.Errorf("public Service still exposes tenantnats: %v", public)
	}
	if _, ok := cm.Data["tenant-nats-routers.yml"]; ok {
		t.Error("the tenant-nats router file is still rendered")
	}
	for _, rule := range np.Spec.Ingress {
		for _, p := range rule.Ports {
			if p.Port == 9422 {
				t.Errorf("port 9422 is still open: %+v", rule)
			}
		}
	}
}

func TestTenantNATSIsServedByDefault(t *testing.T) {
	cm := find(t, render(t), "ConfigMap", "minerva-traefik-dynamic")

	if _, ok := cm.Data["tenant-nats-routers.yml"]; !ok {
		t.Error("tenant-nats-routers.yml missing by default")
	}
}
