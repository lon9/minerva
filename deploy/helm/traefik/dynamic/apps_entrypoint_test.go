// The tenant-facing "apps" entryPoint (ADR-0080) is a separate surface from
// the control-plane web/internal entryPoints: HTTPS only, a platform-wide
// default rate/body limit, no ForwardAuth, and IngressRoutes may not cross
// namespaces. These tests pin those decisions in deploy/dev/traefik/apps/.
package traefik

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	appsNamespace         = "traefik"
	appsDefaultMiddleware = "apps-default"
	appsWildcardSecret    = "apps-wildcard-tls"
)

type appsHelmValues struct {
	Providers struct {
		KubernetesCRD struct {
			Enabled             bool  `yaml:"enabled"`
			AllowCrossNamespace *bool `yaml:"allowCrossNamespace"`
		} `yaml:"kubernetesCRD"`
		KubernetesIngress struct {
			Enabled      bool   `yaml:"enabled"`
			IngressClass string `yaml:"ingressClass"`
		} `yaml:"kubernetesIngress"`
	} `yaml:"providers"`
	Ports map[string]struct {
		Port        int `yaml:"port"`
		ExposedPort int `yaml:"exposedPort"`
		HTTP        struct {
			TLS struct {
				Enabled bool `yaml:"enabled"`
			} `yaml:"tls"`
			Middlewares  []string `yaml:"middlewares"`
			Redirections struct {
				EntryPoint struct {
					To     string `yaml:"to"`
					Scheme string `yaml:"scheme"`
				} `yaml:"entryPoint"`
			} `yaml:"redirections"`
		} `yaml:"http"`
	} `yaml:"ports"`
}

type k8sObject struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec map[string]any `yaml:"spec"`
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

func loadAppsValues(t *testing.T) appsHelmValues {
	t.Helper()
	var v appsHelmValues
	if err := yaml.Unmarshal(readFile(t, "../../../dev/traefik/apps/values.yaml"), &v); err != nil {
		t.Fatalf("unmarshal apps/values.yaml: %v", err)
	}
	return v
}

func loadYAMLDocs(t *testing.T, path string) []k8sObject {
	t.Helper()
	dec := yaml.NewDecoder(strings.NewReader(string(readFile(t, path))))
	var docs []k8sObject
	for {
		var o k8sObject
		err := dec.Decode(&o)
		if err != nil {
			break
		}
		if o.Kind != "" {
			docs = append(docs, o)
		}
	}
	return docs
}

// The ACME HTTP-01 solver Ingresses of custom domains (ADR-0105) are the only
// Ingress objects Traefik may read; any other class stays ignored.
func TestAppsValues_KubernetesIngressProviderIsLimitedToTheAcmeSolverClass(t *testing.T) {
	v := loadAppsValues(t)
	ing := v.Providers.KubernetesIngress
	if !ing.Enabled || ing.IngressClass != "acme-solver" {
		t.Errorf("providers.kubernetesIngress = %+v, want enabled with ingressClass acme-solver", ing)
	}
}

func TestAppsIngressClass_AcmeSolverIsServedByTraefik(t *testing.T) {
	docs := loadYAMLDocs(t, "../../../dev/traefik/apps/acme-solver-ingressclass.yaml")
	if len(docs) != 1 || docs[0].Kind != "IngressClass" || docs[0].Metadata.Name != "acme-solver" {
		t.Fatalf("objects = %+v, want one IngressClass acme-solver", docs)
	}
	if got := docs[0].Spec["controller"]; got != "traefik.io/ingress-controller" {
		t.Errorf("controller = %v, want traefik.io/ingress-controller", got)
	}
}

func TestAppsValues_DisallowsCrossNamespaceIngressRoutes(t *testing.T) {
	v := loadAppsValues(t)
	if !v.Providers.KubernetesCRD.Enabled {
		t.Error("providers.kubernetesCRD.enabled = false, want true")
	}
	if cn := v.Providers.KubernetesCRD.AllowCrossNamespace; cn == nil || *cn {
		t.Error("providers.kubernetesCRD.allowCrossNamespace must be explicitly false (ADR-0080)")
	}
}

func TestAppsValues_AppsEntryPointServesTLSOn443WithDefaultMiddleware(t *testing.T) {
	apps, ok := loadAppsValues(t).Ports["apps"]
	if !ok {
		t.Fatal("ports.apps is missing")
	}
	if apps.ExposedPort != 443 {
		t.Errorf("ports.apps.exposedPort = %d, want 443", apps.ExposedPort)
	}
	if !apps.HTTP.TLS.Enabled {
		t.Error("ports.apps.http.tls.enabled = false, want true")
	}
	want := appsNamespace + "-" + appsDefaultMiddleware + "@kubernetescrd"
	found := false
	for _, m := range apps.HTTP.Middlewares {
		found = found || m == want
		if strings.Contains(strings.ToLower(m), "forwardauth") || strings.Contains(m, "minerva-") {
			t.Errorf("apps entryPoint must not carry control-plane middleware %q (no ForwardAuth, ADR-0080)", m)
		}
	}
	if !found {
		t.Errorf("ports.apps.http.middlewares = %v, want to contain %q", apps.HTTP.Middlewares, want)
	}
}

// The plain-HTTP redirect must not be an entryPoint-level redirection: that
// one runs before routing and would also bounce the ACME HTTP-01 challenge
// path of a custom domain's certificate to HTTPS (ADR-0105, spike S1).
func TestAppsValues_PlainHTTPEntryPointHasNoEntryPointLevelRedirect(t *testing.T) {
	v := loadAppsValues(t)
	plain, ok := v.Ports["appshttp"]
	if !ok {
		t.Fatal("ports.appshttp is missing")
	}
	if plain.ExposedPort != 80 {
		t.Errorf("ports.appshttp.exposedPort = %d, want 80", plain.ExposedPort)
	}
	if r := plain.HTTP.Redirections.EntryPoint; r.To != "" || r.Scheme != "" {
		t.Errorf("appshttp has an entryPoint-level redirect %+v; use the lowest-priority router in apps/http-redirect.yaml (ADR-0105)", r)
	}
}

// Everything on appshttp that no other router claims redirects to HTTPS. The
// priority is 1 so the ACME solver Ingress (whose priority is its rule length)
// always wins for /.well-known/acme-challenge/.
func TestAppsHTTPRedirect_LowestPriorityRouterRedirectsToHTTPS(t *testing.T) {
	byKind := map[string]k8sObject{}
	for _, o := range loadYAMLDocs(t, "../../../dev/traefik/apps/http-redirect.yaml") {
		if o.Metadata.Namespace != appsNamespace {
			t.Errorf("%s/%s in namespace %q, want %q", o.Kind, o.Metadata.Name, o.Metadata.Namespace, appsNamespace)
		}
		byKind[o.Kind] = o
	}

	mw, ok := byKind["Middleware"]
	if !ok {
		t.Fatal("redirect Middleware is missing")
	}
	rs, _ := mw.Spec["redirectScheme"].(map[string]any)
	if rs["scheme"] != "https" || rs["permanent"] != true {
		t.Errorf("redirectScheme = %v, want {scheme: https, permanent: true}", rs)
	}

	ir, ok := byKind["IngressRoute"]
	if !ok {
		t.Fatal("redirect IngressRoute is missing")
	}
	if eps, _ := ir.Spec["entryPoints"].([]any); len(eps) != 1 || eps[0] != "appshttp" {
		t.Errorf("entryPoints = %v, want only [appshttp]", ir.Spec["entryPoints"])
	}
	routes, _ := ir.Spec["routes"].([]any)
	if len(routes) != 1 {
		t.Fatalf("routes = %d, want 1", len(routes))
	}
	route := routes[0].(map[string]any)
	if route["match"] != "HostRegexp(`.+`)" {
		t.Errorf("match = %v, want HostRegexp(`.+`)", route["match"])
	}
	if route["priority"] != 1 {
		t.Errorf("priority = %v, want 1 (below every solver Ingress)", route["priority"])
	}
	mws, _ := route["middlewares"].([]any)
	if len(mws) != 1 || mws[0].(map[string]any)["name"] != mw.Metadata.Name {
		t.Errorf("middlewares = %v, want [%s]", route["middlewares"], mw.Metadata.Name)
	}
}

func TestAppsMiddlewares_DefaultChainRateLimitsAndCapsRequestBody(t *testing.T) {
	byName := map[string]k8sObject{}
	for _, o := range loadYAMLDocs(t, "../../../dev/traefik/apps/middlewares.yaml") {
		if o.Kind != "Middleware" || o.Metadata.Namespace != appsNamespace {
			t.Errorf("unexpected object %s/%s in namespace %q", o.Kind, o.Metadata.Name, o.Metadata.Namespace)
		}
		byName[o.Metadata.Name] = o
	}

	chain, ok := byName[appsDefaultMiddleware]
	if !ok {
		t.Fatalf("Middleware %q is missing", appsDefaultMiddleware)
	}
	var members []string
	if c, ok := chain.Spec["chain"].(map[string]any); ok {
		for _, m := range c["middlewares"].([]any) {
			members = append(members, m.(map[string]any)["name"].(string))
		}
	}

	var hasRate, hasBody bool
	for _, name := range members {
		m, ok := byName[name]
		if !ok {
			t.Errorf("chain member %q is not defined in apps/middlewares.yaml", name)
			continue
		}
		if rl, ok := m.Spec["rateLimit"].(map[string]any); ok {
			hasRate = rl["average"].(int) > 0 && rl["burst"].(int) > 0
		}
		if b, ok := m.Spec["buffering"].(map[string]any); ok {
			n, _ := b["maxRequestBodyBytes"].(int)
			hasBody = n > 0
		}
		if _, ok := m.Spec["forwardAuth"]; ok {
			t.Errorf("chain member %q is a forwardAuth; the apps entryPoint is public by default", name)
		}
	}
	if !hasRate {
		t.Error("default chain has no rateLimit with positive average/burst")
	}
	if !hasBody {
		t.Error("default chain has no buffering.maxRequestBodyBytes > 0")
	}
}

func TestAppsTLSStore_DefaultCertificateIsTheWildcardSecret(t *testing.T) {
	docs := loadYAMLDocs(t, "../../../dev/traefik/apps/tlsstore.yaml")
	if len(docs) != 1 {
		t.Fatalf("got %d objects, want exactly 1 TLSStore", len(docs))
	}
	s := docs[0]
	if s.Kind != "TLSStore" || s.Metadata.Name != "default" || s.Metadata.Namespace != appsNamespace {
		t.Fatalf("object = %s %s/%s, want TLSStore traefik/default", s.Kind, s.Metadata.Namespace, s.Metadata.Name)
	}
	dc, _ := s.Spec["defaultCertificate"].(map[string]any)
	if dc["secretName"] != appsWildcardSecret {
		t.Errorf("defaultCertificate.secretName = %v, want %q", dc["secretName"], appsWildcardSecret)
	}
}

// TestAppsValues_ContainerPortsAvoidTheChartsOwnListeners guards against the
// container ports colliding inside the one Traefik process: the upstream chart
// already listens on 8080 (traefik admin/ping), 8000 (web), 8443 (websecure)
// and 9100 (metrics), and a clash crash-loops the pod ("address already in
// use"), which a real-cluster run found.
func TestAppsValues_ContainerPortsAvoidTheChartsOwnListeners(t *testing.T) {
	v := loadAppsValues(t)

	chartDefaults := map[int]string{8080: "traefik", 8000: "web", 8443: "websecure", 9100: "metrics"}
	seen := map[int]string{}
	for _, name := range []string{"apps", "appshttp"} {
		p := v.Ports[name].Port
		if owner, taken := chartDefaults[p]; taken {
			t.Errorf("ports.%s.port = %d collides with the chart's %s entryPoint", name, p, owner)
		}
		if other, dup := seen[p]; dup {
			t.Errorf("ports.%s.port = %d duplicates ports.%s", name, p, other)
		}
		seen[p] = name
	}
}

// TestAppsMiddlewares_DefaultChainCapsEachHostAsAWhole guards the noisy-neighbor
// cap: the per-IP limit alone lets many clients drive one tenant app's traffic
// without bound, so the shared Traefik and node are spent on it. A rateLimit
// keyed on the request host bounds every app (default or custom domain)
// independently of how many clients it has.
func TestAppsMiddlewares_DefaultChainCapsEachHostAsAWhole(t *testing.T) {
	byName := map[string]k8sObject{}
	for _, o := range loadYAMLDocs(t, "../../../dev/traefik/apps/middlewares.yaml") {
		byName[o.Metadata.Name] = o
	}

	var perHost bool
	for _, m := range byName[appsDefaultMiddleware].Spec["chain"].(map[string]any)["middlewares"].([]any) {
		rl, ok := byName[m.(map[string]any)["name"].(string)].Spec["rateLimit"].(map[string]any)
		if !ok {
			continue
		}
		sc, _ := rl["sourceCriterion"].(map[string]any)
		if host, _ := sc["requestHost"].(bool); host {
			perHost = rl["average"].(int) > 0 && rl["burst"].(int) > 0
		}
	}
	if !perHost {
		t.Error("default chain has no rateLimit with sourceCriterion.requestHost and positive average/burst")
	}
}
