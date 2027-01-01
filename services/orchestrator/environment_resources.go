package orchestrator

import (
	"net/netip"
	"regexp"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	quotaName      = "tenant-quota"
	limitRangeName = "tenant-defaults"
	nameLabelKey   = "kubernetes.io/metadata.name"
	// Rootless BuildKit Build Pods (services/build) cannot satisfy PSS restricted
	// (setuid newuidmap needs privilege escalation), so the namespace enforces
	// baseline and audit/warn stay at restricted. deploy/cluster/admission holds the
	// restricted rules baseline lacks and makes the Build Pod's `build` container
	// the only exception.
	podSecurityEnforceLevel = "baseline"
	podSecurityReportLevel  = "restricted"
)

// Non-routable ranges tenants may never reach over the internet egress rule
// (ADR-0081 3.): RFC1918, link-local (cloud metadata), CGNAT, IPv6 ULA/link-local.
var builtinDenyCIDRs = []string{
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "100.64.0.0/10",
	"fc00::/7", "fe80::/10",
}

func buildNamespace(env *paasv1beta1.Environment, cfg Config) *corev1.Namespace {
	labels := map[string]string{paasv1beta1.LabelProjectID: env.Spec.ProjectID}
	for _, mode := range []string{"enforce", "audit", "warn"} {
		level := podSecurityReportLevel
		if mode == "enforce" {
			level = podSecurityEnforceLevel
		}
		labels["pod-security.kubernetes.io/"+mode] = level
		labels["pod-security.kubernetes.io/"+mode+"-version"] = cfg.PodSecurityVersion
	}
	return &corev1.Namespace{
		Name:   paasv1beta1.NamespaceName(env.Spec.EnvironmentID),
		Labels: labels}
}

func namespaceSelector(name string) *metav1.LabelSelector {
	return &metav1.LabelSelector{MatchLabels: map[string]string{nameLabelKey: name}}
}

func tcpPort(port int32) networkingv1.NetworkPolicyPort {
	p := corev1.ProtocolTCP
	v := intstr.FromInt32(port)
	return networkingv1.NetworkPolicyPort{Protocol: &p, Port: &v}
}

func newPolicy(ns, name string, types ...networkingv1.PolicyType) *networkingv1.NetworkPolicy {
	return &networkingv1.NetworkPolicy{
		Name: name, Namespace: ns,
		Spec: networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{}, PolicyTypes: types},
	}
}

// nonBuildPods selects every Pod except a Build Pod. A Build Pod runs
// tenant-controlled RUN steps and third-party install scripts next to the
// Environment's running workloads, so it is kept out of same-Namespace traffic
// and out of Traefik ingress (ADR-0070). NetworkPolicies only add allowances, so
// the exclusion has to be in the allowing policies' selectors, not a new deny.
func nonBuildPods() metav1.LabelSelector {
	return metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
		{Key: paasv1beta1.LabelBuildID, Operator: metav1.LabelSelectorOpDoesNotExist},
	}}
}

func buildNetworkPolicies(ns string, cfg Config) []*networkingv1.NetworkPolicy {
	ingress, egress := networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress

	defaultDeny := newPolicy(ns, defaultDenyPolicy, ingress, egress)

	fromTraefik := newPolicy(ns, "allow-ingress-from-traefik", ingress)
	fromTraefik.Spec.Ingress = []networkingv1.NetworkPolicyIngressRule{{
		From: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: namespaceSelector(cfg.TraefikNamespace)}},
	}}
	fromTraefik.Spec.PodSelector = nonBuildPods()

	sameNS := newPolicy(ns, "allow-same-namespace", ingress, egress)
	sameNS.Spec.PodSelector = nonBuildPods()
	peers := nonBuildPods()
	samePeer := []networkingv1.NetworkPolicyPeer{{PodSelector: &peers}}
	sameNS.Spec.Ingress = []networkingv1.NetworkPolicyIngressRule{{From: samePeer}}
	sameNS.Spec.Egress = []networkingv1.NetworkPolicyEgressRule{{To: samePeer}}

	udp, tcp := corev1.ProtocolUDP, corev1.ProtocolTCP
	dnsPort := intstr.FromInt32(53)
	dns := newPolicy(ns, "allow-egress-dns", egress)
	dns.Spec.Egress = []networkingv1.NetworkPolicyEgressRule{{
		To: []networkingv1.NetworkPolicyPeer{{
			NamespaceSelector: namespaceSelector("kube-system"),
			PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}},
		}},
		Ports: []networkingv1.NetworkPolicyPort{{Protocol: &udp, Port: &dnsPort}, {Protocol: &tcp, Port: &dnsPort}},
	}}

	internet := newPolicy(ns, "allow-egress-internet", egress)
	v4, v6 := splitDenyCIDRs(egressExcluded(cfg))
	internet.Spec.Egress = []networkingv1.NetworkPolicyEgressRule{
		{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0", Except: v4}}}},
		{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "::/0", Except: v6}}}},
	}

	storage := newPolicy(ns, "allow-egress-storage", egress)
	storage.Spec.PodSelector = nonBuildPods()
	storagePeers := []networkingv1.NetworkPolicyPeer{{
		NamespaceSelector: namespaceSelector(cfg.StorageNamespace),
		PodSelector:       &metav1.LabelSelector{MatchLabels: cfg.StoragePodLabels},
	}}
	for _, cidr := range cfg.StorageCIDRs {
		storagePeers = append(storagePeers, networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: cidr}})
	}
	storage.Spec.Egress = []networkingv1.NetworkPolicyEgressRule{{
		To:    storagePeers,
		Ports: []networkingv1.NetworkPolicyPort{tcpPort(cfg.StoragePort)},
	}}

	gateway := newPolicy(ns, "allow-egress-minerva-gateway", egress)
	gateway.Spec.Egress = []networkingv1.NetworkPolicyEgressRule{{
		To:    []networkingv1.NetworkPolicyPeer{{NamespaceSelector: namespaceSelector(cfg.TraefikNamespace)}},
		Ports: []networkingv1.NetworkPolicyPort{tcpPort(cfg.GatewayPort)},
	}}

	// A workload calls a public name of its own cluster. Where the node's interface holds the
	// public address, the CNI rewrites that address and 443 to Traefik's Pod, which the ipBlocks of
	// the internet and port-limited rules never match. This opens what the internet reaches anyway.
	apps := newPolicy(ns, "allow-egress-apps", egress)
	apps.Spec.PodSelector = nonBuildPods()
	apps.Spec.Egress = []networkingv1.NetworkPolicyEgressRule{{
		To:    []networkingv1.NetworkPolicyPeer{{NamespaceSelector: namespaceSelector(cfg.TraefikNamespace)}},
		Ports: []networkingv1.NetworkPolicyPort{tcpPort(appsPort), tcpPort(appsHTTPPort)},
	}}

	portLimited := buildEgressPortLimitedPolicy(ns, cfg.EgressPortLimits)

	policies := []*networkingv1.NetworkPolicy{defaultDeny, fromTraefik, sameNS, dns, internet, portLimited, storage, gateway, apps}
	if len(cfg.TenantNATSCIDRs) > 0 {
		policies = append(policies, buildTenantNATSPolicy(ns, cfg.TenantNATSCIDRs))
	}
	if cfg.registryEnabled() {
		registry := newPolicy(ns, "allow-egress-registry", egress)
		registry.Spec.Egress = []networkingv1.NetworkPolicyEgressRule{{
			To: []networkingv1.NetworkPolicyPeer{{
				NamespaceSelector: namespaceSelector(cfg.RegistryNamespace),
				PodSelector:       &metav1.LabelSelector{MatchLabels: cfg.RegistryPodLabels},
			}},
			Ports: []networkingv1.NetworkPolicyPort{tcpPort(cfg.RegistryPort)},
		}}
		policies = append(policies, registry)
	}
	if cfg.KnativeEnabled {
		policies = append(policies, buildKnativePolicies(ns, cfg)...)
	}
	excludeWorkspaces(policies)
	if cfg.WorkspacesEnabled {
		policies = append(policies, buildWorkspaceInternetPolicy(ns, internet, dns))
	}
	return policies
}

// appsPort and appsHTTPPort are Traefik's apps and appshttp entryPoints, the Pod ports behind 443
// and 80 of tenant Applications and Functions (deploy/helm/traefik/values.yaml).
const (
	appsPort     = 9443
	appsHTTPPort = 9080
)

// tenantNATSPort is the NATS client port a tenant's workload connects to.
const tenantNATSPort = 4222

// buildTenantNATSPolicy opens the NATS client port to a tenant NATS cluster that runs apart from
// this one and whose entrance lies inside the egress deny ranges. Without it default-deny and the
// internet rule's exclusions cut the Environment off from PubSub. Workloads only, like storage.
func buildTenantNATSPolicy(ns string, cidrs []string) *networkingv1.NetworkPolicy {
	p := newPolicy(ns, "allow-egress-tenant-nats", networkingv1.PolicyTypeEgress)
	p.Spec.PodSelector = nonBuildPods()
	peers := make([]networkingv1.NetworkPolicyPeer, 0, len(cidrs))
	for _, cidr := range cidrs {
		peers = append(peers, networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: cidr}})
	}
	p.Spec.Egress = []networkingv1.NetworkPolicyEgressRule{{
		To:    peers,
		Ports: []networkingv1.NetworkPolicyPort{tcpPort(tenantNATSPort)},
	}}
	return p
}

const (
	knativeServingNamespace = "knative-serving"
	// functionInternalPort is Traefik's fninternal entryPoint, which serves the
	// in-cluster Function URLs (function-design.md section 4).
	functionInternalPort = 9082
	// queueProxyMetricsPort is the queue-proxy's Prometheus port
	// (config-observability sets metrics.backend-destination to prometheus).
	queueProxyMetricsPort = 9091
)

// buildKnativePolicies adds what Knative needs on top of the ADR-0081 set. The
// activator (routing to queue-proxy) and the autoscaler (scraping it) live in
// knative-serving, so default-deny would otherwise cut every Function off. The
// egress to the internal Function URL is a CiliumNetworkPolicy instead
// (buildFunctionGatewayPolicy): it needs an L7 Host match.
func buildKnativePolicies(ns string, cfg Config) []*networkingv1.NetworkPolicy {
	fromKnative := newPolicy(ns, "allow-ingress-from-knative-serving", networkingv1.PolicyTypeIngress)
	fromKnative.Spec.Ingress = []networkingv1.NetworkPolicyIngressRule{{
		From: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: namespaceSelector(knativeServingNamespace)}},
	}}

	policies := []*networkingv1.NetworkPolicy{fromKnative}
	if cfg.PrometheusNamespace != "" {
		policies = append(policies, buildPrometheusScrapePolicy(ns, cfg.PrometheusNamespace))
	}
	return policies
}

// buildPrometheusScrapePolicy lets Prometheus scrape the queue-proxy metrics of
// Function Pods, and nothing else in the Environment.
func buildPrometheusScrapePolicy(ns, prometheusNamespace string) *networkingv1.NetworkPolicy {
	p := newPolicy(ns, "allow-ingress-from-prometheus", networkingv1.PolicyTypeIngress)
	p.Spec.PodSelector = metav1.LabelSelector{MatchLabels: map[string]string{"paas.dev/workload-kind": "function"}}
	p.Spec.Ingress = []networkingv1.NetworkPolicyIngressRule{{
		From:  []networkingv1.NetworkPolicyPeer{{NamespaceSelector: namespaceSelector(prometheusNamespace)}},
		Ports: []networkingv1.NetworkPolicyPort{tcpPort(queueProxyMetricsPort)},
	}}
	return p
}

// splitDenyCIDRs merges the built-in and configured deny ranges and splits them
// by address family, since an ipBlock's except entries must sit inside its CIDR.
func splitDenyCIDRs(configured []string) (v4, v6 []string) {
	for _, cidr := range append(append([]string{}, builtinDenyCIDRs...), configured...) {
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil {
			continue // Config.Validate rejects malformed entries at startup
		}
		if prefix.Addr().Is4() {
			v4 = append(v4, cidr)
		} else {
			v6 = append(v6, cidr)
		}
	}
	return v4, v6
}

// buildResourceQuota is the tenant base from config plus whatever the Databases
// in the Namespace need (databaseQuota), so CNPG can create their Pods and PVCs.
func buildResourceQuota(env *paasv1beta1.Environment, cfg Config, dbs []paasv1beta1.Database) *corev1.ResourceQuota {
	d := cfg.DefaultQuota
	o := env.Spec.Quota
	if o == nil {
		o = &paasv1beta1.EnvironmentQuota{}
	}
	hard := corev1.ResourceList{
		corev1.ResourceRequestsCPU:              resource.MustParse(firstNonEmpty(o.RequestsCPU, d.RequestsCPU)),
		corev1.ResourceRequestsMemory:           resource.MustParse(firstNonEmpty(o.RequestsMemory, d.RequestsMemory)),
		corev1.ResourceLimitsCPU:                resource.MustParse(firstNonEmpty(o.LimitsCPU, d.LimitsCPU)),
		corev1.ResourceLimitsMemory:             resource.MustParse(firstNonEmpty(o.LimitsMemory, d.LimitsMemory)),
		corev1.ResourceRequestsEphemeralStorage: resource.MustParse(firstNonEmpty(o.RequestsEphemeralStorage, d.RequestsEphemeralStorage)),
		corev1.ResourceLimitsEphemeralStorage:   resource.MustParse(firstNonEmpty(o.LimitsEphemeralStorage, d.LimitsEphemeralStorage)),
		corev1.ResourcePods:                     *resource.NewQuantity(int64(orDefault(o.Pods, d.Pods)), resource.DecimalSI),
		corev1.ResourceServices:                 *resource.NewQuantity(int64(orDefault(o.Services, d.Services)), resource.DecimalSI),
		corev1.ResourceSecrets:                  *resource.NewQuantity(int64(orDefault(o.Secrets, d.Secrets)), resource.DecimalSI),
		corev1.ResourceConfigMaps:               *resource.NewQuantity(int64(orDefault(o.ConfigMaps, d.ConfigMaps)), resource.DecimalSI),
		corev1.ResourcePersistentVolumeClaims:   resource.MustParse("0"),
		corev1.ResourceRequestsStorage:          resource.MustParse("0"),
	}
	addDatabaseQuota(hard, dbs)
	return &corev1.ResourceQuota{
		Name: quotaName, Namespace: paasv1beta1.NamespaceName(env.Spec.EnvironmentID),
		Spec: corev1.ResourceQuotaSpec{Hard: hard},
	}
}

// buildLimitRange gives containers default requests/limits so Pods that omit
// them are not rejected by the ResourceQuota above.
func buildLimitRange(ns string) *corev1.LimitRange {
	return &corev1.LimitRange{
		Name: limitRangeName, Namespace: ns,
		Spec: corev1.LimitRangeSpec{Limits: []corev1.LimitRangeItem{{
			Type: corev1.LimitTypeContainer,
			DefaultRequest: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("50m"),
				corev1.ResourceMemory: resource.MustParse("64Mi"),
				// Both ephemeral-storage quotas are tracked, so a container that
				// omits them would be rejected; the defaults also bound a Pod's
				// writable layer and emptyDirs by default.
				corev1.ResourceEphemeralStorage: resource.MustParse("128Mi"),
			},
			Default: corev1.ResourceList{
				corev1.ResourceCPU:              resource.MustParse("500m"),
				corev1.ResourceMemory:           resource.MustParse("512Mi"),
				corev1.ResourceEphemeralStorage: resource.MustParse("1Gi"),
			},
		}}},
	}
}

func firstNonEmpty(override, fallback string) string {
	if override != "" {
		return override
	}
	return fallback
}

func orDefault(override *int32, fallback int32) int32 {
	if override != nil {
		return *override
	}
	return fallback
}

// CiliumNetworkPolicyGVK identifies Cilium's CiliumNetworkPolicy. It is handled
// as unstructured so the Cilium API is not vendored; the CNI is Cilium in
// production (DES-04), and an Environment of a Knative-enabled cluster without the
// CRD does not become Ready.
var CiliumNetworkPolicyGVK = schema.GroupVersionKind{Group: "cilium.io", Version: "v2", Kind: "CiliumNetworkPolicy"}

// buildCiliumPolicies returns the Cilium policies an Environment Namespace needs.
func buildCiliumPolicies(ns string, cfg Config) []*unstructured.Unstructured {
	var policies []*unstructured.Unstructured
	if cfg.KnativeEnabled {
		policies = append(policies, buildFunctionGatewayPolicy(ns, cfg))
	}
	if cfg.WorkspacesEnabled {
		policies = append(policies, buildWorkspaceDenyPolicies(ns)...)
	}
	return policies
}

// buildFunctionGatewayPolicy lets the workloads of an Environment (the schedule
// invoker, the Pub/Sub trigger dispatcher, other Applications) call a Function
// through its internal URL, and only a Function of their own Environment: the
// shared Traefik fninternal entryPoint carries no auth, so the Host it is asked
// for is the only thing naming the target. A Kubernetes NetworkPolicy cannot match
// the Host, so this is L7, evaluated by Cilium's Envoy on the egress side. It must
// stay the only egress allow for that port: Cilium unions policies, so an L4-only
// allow elsewhere would admit every Host again.
func buildFunctionGatewayPolicy(ns string, cfg Config) *unstructured.Unstructured {
	host := `[^.]+\.` + regexp.QuoteMeta(ns) + `\.svc(:[0-9]+)?`
	return newCiliumPolicy(ns, "allow-egress-to-own-functions", map[string]any{
		// Workspace Pods are left out (workspace_network.go).
		"endpointSelector": map[string]any{"matchExpressions": []any{map[string]any{
			"key": paasv1beta1.LabelWorkloadKind, "operator": "NotIn", "values": []any{paasv1beta1.WorkloadKindWorkspace},
		}}},
		"egress": []any{map[string]any{
			"toEndpoints": []any{map[string]any{"matchLabels": map[string]any{
				"io.kubernetes.pod.namespace": cfg.TraefikNamespace,
				"app.kubernetes.io/name":      "traefik",
			}}},
			"toPorts": []any{map[string]any{
				"ports": []any{map[string]any{"port": strconv.Itoa(functionInternalPort), "protocol": "TCP"}},
				"rules": map[string]any{"http": []any{map[string]any{"host": host}}},
			}},
		}},
	})
}
