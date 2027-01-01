package orchestrator

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func testEnvironment() *paasv1beta1.Environment {
	return &paasv1beta1.Environment{
		Name: "env-e1",
		Spec: paasv1beta1.EnvironmentSpec{ProjectID: "p1", EnvironmentID: "e1"},
	}
}

func policyByName(t *testing.T, policies []*networkingv1.NetworkPolicy, name string) *networkingv1.NetworkPolicy {
	t.Helper()
	for _, p := range policies {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("network policy %q not generated", name)
	return nil
}

func TestBuildNamespace_labelsForPodSecurityAndOwnership(t *testing.T) {
	ns := buildNamespace(testEnvironment(), validConfig())

	require.Equal(t, "env-e1", ns.Name)
	require.Equal(t, "p1", ns.Labels[paasv1beta1.LabelProjectID])
	require.Empty(t, ns.Annotations)
	// Rootless BuildKit Build Pods need baseline; the restricted rules that
	// baseline lacks are enforced by deploy/cluster/admission (Build Pods' `build`
	// container is the only exception), so audit and warn keep flagging anything
	// stricter-than-baseline.
	require.Equal(t, "baseline", ns.Labels["pod-security.kubernetes.io/enforce"])
	require.Equal(t, "restricted", ns.Labels["pod-security.kubernetes.io/audit"])
	require.Equal(t, "restricted", ns.Labels["pod-security.kubernetes.io/warn"])
	for _, mode := range []string{"enforce", "audit", "warn"} {
		require.Equal(t, "v1.34", ns.Labels["pod-security.kubernetes.io/"+mode+"-version"])
	}
}

func TestBuildNetworkPolicies_generatesTheAdr0081Set(t *testing.T) {
	policies := buildNetworkPolicies("env-e1", validConfig())

	names := make([]string, 0, len(policies))
	for _, p := range policies {
		require.Equal(t, "env-e1", p.Namespace)
		names = append(names, p.Name)
	}
	require.ElementsMatch(t, []string{
		"default-deny", "allow-ingress-from-traefik", "allow-same-namespace",
		"allow-egress-dns", "allow-egress-internet", "allow-egress-storage", "allow-egress-minerva-gateway",
		"allow-egress-port-limited", "allow-egress-apps",
	}, names)
}

func TestBuildNetworkPolicies_defaultDenyBlocksBothDirectionsForAllPods(t *testing.T) {
	p := policyByName(t, buildNetworkPolicies("env-e1", validConfig()), "default-deny")

	require.Empty(t, p.Spec.PodSelector.MatchLabels)
	require.ElementsMatch(t, []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress}, p.Spec.PolicyTypes)
	require.Empty(t, p.Spec.Ingress)
	require.Empty(t, p.Spec.Egress)
}

func TestBuildNetworkPolicies_internetEgressExcludesPrivateAndConfiguredRanges(t *testing.T) {
	p := policyByName(t, buildNetworkPolicies("env-e1", validConfig()), "allow-egress-internet")

	excepts := map[string][]string{}
	for _, rule := range p.Spec.Egress {
		require.Len(t, rule.To, 1)
		require.NotNil(t, rule.To[0].IPBlock)
		excepts[rule.To[0].IPBlock.CIDR] = rule.To[0].IPBlock.Except
	}
	require.Contains(t, excepts, "0.0.0.0/0")
	require.Contains(t, excepts, "::/0")
	require.Subset(t, excepts["0.0.0.0/0"], []string{
		"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "100.64.0.0/10", "10.244.0.0/16",
	})
	require.Subset(t, excepts["::/0"], []string{"fc00::/7", "fe80::/10", "fd00:10::/64"})
	require.NotContains(t, excepts["0.0.0.0/0"], "fd00:10::/64", "IPv6 ranges must not leak into the IPv4 block")
}

func TestBuildNetworkPolicies_ingressOnlyFromTraefikNamespace(t *testing.T) {
	p := policyByName(t, buildNetworkPolicies("env-e1", validConfig()), "allow-ingress-from-traefik")

	require.Equal(t, []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, p.Spec.PolicyTypes)
	require.Len(t, p.Spec.Ingress, 1)
	from := p.Spec.Ingress[0].From
	require.Len(t, from, 1)
	require.Equal(t, "traefik", from[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"])
}

func TestBuildNetworkPolicies_storageAndGatewayEgressArePortScoped(t *testing.T) {
	policies := buildNetworkPolicies("env-e1", validConfig())

	storage := policyByName(t, policies, "allow-egress-storage")
	require.Len(t, storage.Spec.Egress, 1)
	require.Equal(t, int32(8333), storage.Spec.Egress[0].Ports[0].Port.IntVal)
	require.Equal(t, "storage", storage.Spec.Egress[0].To[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"])
	require.Equal(t, "seaweedfs-s3", storage.Spec.Egress[0].To[0].PodSelector.MatchLabels["app"])

	gw := policyByName(t, policies, "allow-egress-minerva-gateway")
	require.Equal(t, int32(443), gw.Spec.Egress[0].Ports[0].Port.IntVal)
	require.Equal(t, "traefik", gw.Spec.Egress[0].To[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"])
}

// Where the node's interface holds the public address, the CNI translates a call to this
// cluster's own public name into a call to Traefik's Pod, which no ipBlock matches.
func TestBuildNetworkPolicies_workloadsReachTheirOwnClustersPublicEntrance(t *testing.T) {
	p := policyByName(t, buildNetworkPolicies("env-e1", validConfig()), "allow-egress-apps")

	require.Equal(t, []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, p.Spec.PolicyTypes)
	require.Equal(t, withoutWorkspaces(nonBuildPods()), p.Spec.PodSelector, "a Build Pod runs tenant RUN steps and needs no app")
	require.Len(t, p.Spec.Egress, 1)
	require.Equal(t, []networkingv1.NetworkPolicyPeer{{NamespaceSelector: namespaceSelector("traefik")}}, p.Spec.Egress[0].To)
	require.Equal(t, []networkingv1.NetworkPolicyPort{tcpPort(9443), tcpPort(9080)}, p.Spec.Egress[0].Ports)
}

func TestBuildResourceQuota_usesPlatformDefaultsAndEnvironmentOverrides(t *testing.T) {
	env := testEnvironment()
	pods := int32(5)
	env.Spec.Quota = &paasv1beta1.EnvironmentQuota{RequestsCPU: "1", Pods: &pods}

	q := buildResourceQuota(env, validConfig(), nil)

	require.Equal(t, "tenant-quota", q.Name)
	require.Equal(t, "env-e1", q.Namespace)
	require.True(t, q.Spec.Hard[corev1.ResourceRequestsCPU].Equal(resource.MustParse("1")))
	require.True(t, q.Spec.Hard[corev1.ResourcePods].Equal(*resource.NewQuantity(5, resource.DecimalSI)))
	require.True(t, q.Spec.Hard[corev1.ResourceLimitsMemory].Equal(resource.MustParse("16Gi")), "unset override falls back to default")
	limitsEphemeral := q.Spec.Hard[corev1.ResourceLimitsEphemeralStorage]
	require.True(t, limitsEphemeral.Equal(resource.MustParse("40Gi")), "ephemeral storage is capped by limits, not only requests")
	pvc := q.Spec.Hard[corev1.ResourcePersistentVolumeClaims]
	require.True(t, pvc.IsZero(), "no databases means no persistent volumes")
	storage := q.Spec.Hard[corev1.ResourceRequestsStorage]
	require.True(t, storage.IsZero())
}

func quotaDatabase(name string, plan paasv1beta1.DatabasePlan, storageGB int32, ha bool) paasv1beta1.Database {
	return paasv1beta1.Database{
		Name: name, Namespace: "env-e1",
		Spec: paasv1beta1.DatabaseSpec{Plan: plan, StorageGB: storageGB, HighAvailability: ha},
	}
}

func TestBuildResourceQuota_addsDatabaseVolumesAndPodsToTheTenantBase(t *testing.T) {
	cfg := validConfig()
	base := buildResourceQuota(testEnvironment(), cfg, nil)
	dbs := []paasv1beta1.Database{
		quotaDatabase("db-a", paasv1beta1.DatabasePlanSmall, 20, false),
		quotaDatabase("db-b", paasv1beta1.DatabasePlanNano, 5, true),
	}

	q := buildResourceQuota(testEnvironment(), cfg, dbs)

	pvc := q.Spec.Hard[corev1.ResourcePersistentVolumeClaims]
	require.Equal(t, int64(1+3), pvc.Value(), "one PVC per instance")
	storage := q.Spec.Hard[corev1.ResourceRequestsStorage]
	require.True(t, storage.Equal(resource.MustParse("35Gi")), "20Gi*1 + 5Gi*3, got %s", storage.String())
	basePods := base.Spec.Hard[corev1.ResourcePods]
	pods := q.Spec.Hard[corev1.ResourcePods]
	require.Equal(t, basePods.Value()+(1+databaseExtraPods)+(3+databaseExtraPods), pods.Value())
}

func TestBuildResourceQuota_addsDatabasePlanComputeIncludingTheSidecar(t *testing.T) {
	cfg := validConfig()
	base := buildResourceQuota(testEnvironment(), cfg, nil)
	dbs := []paasv1beta1.Database{quotaDatabase("db-a", paasv1beta1.DatabasePlanSmall, 20, true)}

	q := buildResourceQuota(testEnvironment(), cfg, dbs)

	// db.small: 500m/1 CPU, 1Gi memory; 3 instances, each with the plugin sidecar's LimitRange defaults.
	wantReqCPU := base.Spec.Hard[corev1.ResourceRequestsCPU]
	wantReqCPU.Add(resource.MustParse("1500m"))
	wantReqCPU.Add(resource.MustParse("150m"))
	gotReqCPU := q.Spec.Hard[corev1.ResourceRequestsCPU]
	require.True(t, gotReqCPU.Equal(wantReqCPU), "got %s want %s", gotReqCPU.String(), wantReqCPU.String())

	wantLimMem := base.Spec.Hard[corev1.ResourceLimitsMemory]
	wantLimMem.Add(resource.MustParse("3Gi"))
	wantLimMem.Add(resource.MustParse("1536Mi"))
	gotLimMem := q.Spec.Hard[corev1.ResourceLimitsMemory]
	require.True(t, gotLimMem.Equal(wantLimMem), "got %s want %s", gotLimMem.String(), wantLimMem.String())
}

func TestBuildResourceQuota_keepsReservingForSuspendedDatabases(t *testing.T) {
	cfg := validConfig()
	base := buildResourceQuota(testEnvironment(), cfg, nil)
	db := quotaDatabase("db-a", paasv1beta1.DatabasePlanNano, 5, false)
	db.Spec.Suspended = true

	q := buildResourceQuota(testEnvironment(), cfg, []paasv1beta1.Database{db})

	pvc := q.Spec.Hard[corev1.ResourcePersistentVolumeClaims]
	require.Equal(t, int64(1), pvc.Value(), "PVCs stay while hibernated")
	want := base.Spec.Hard[corev1.ResourceRequestsCPU]
	want.Add(resource.MustParse("150m")) // nano 100m + sidecar 50m: a resume must not be blocked by the quota
	got := q.Spec.Hard[corev1.ResourceRequestsCPU]
	require.True(t, got.Equal(want), "got %s want %s", got.String(), want.String())
}

func TestBuildLimitRange_givesContainersDefaultRequestsAndLimits(t *testing.T) {
	lr := buildLimitRange("env-e1")

	require.Equal(t, "tenant-defaults", lr.Name)
	require.Len(t, lr.Spec.Limits, 1)
	item := lr.Spec.Limits[0]
	require.Equal(t, corev1.LimitTypeContainer, item.Type)
	require.NotEmpty(t, item.DefaultRequest)
	require.NotEmpty(t, item.Default)
	require.Contains(t, item.DefaultRequest, corev1.ResourceEphemeralStorage, "the quota tracks ephemeral storage, so a Pod omitting it would be rejected")
	require.Contains(t, item.Default, corev1.ResourceEphemeralStorage)
}

func TestBuildResourceQuota_environmentOverridesLimitsEphemeralStorage(t *testing.T) {
	env := testEnvironment()
	env.Spec.Quota = &paasv1beta1.EnvironmentQuota{LimitsEphemeralStorage: "5Gi"}

	q := buildResourceQuota(env, validConfig(), nil)

	got := q.Spec.Hard[corev1.ResourceLimitsEphemeralStorage]
	require.True(t, got.Equal(resource.MustParse("5Gi")))
}

func TestBuildNetworkPolicies_omitsRegistryEgressWhenRegistryIsExternal(t *testing.T) {
	policies := buildNetworkPolicies("env-e1", validConfig())

	for _, p := range policies {
		require.NotEqual(t, "allow-egress-registry", p.Name)
	}
}

func TestBuildNetworkPolicies_allowsPortScopedEgressToInClusterRegistry(t *testing.T) {
	cfg := validConfig()
	cfg.RegistryNamespace = "registry"
	cfg.RegistryPodLabels = map[string]string{"app.kubernetes.io/name": "zot"}
	cfg.RegistryPort = 5000

	policies := buildNetworkPolicies("env-e1", cfg)

	registry := policyByName(t, policies, "allow-egress-registry")
	require.Equal(t, "env-e1", registry.Namespace)
	require.Equal(t, []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, registry.Spec.PolicyTypes)
	require.Len(t, registry.Spec.Egress, 1)
	require.Equal(t, int32(5000), registry.Spec.Egress[0].Ports[0].Port.IntVal)
	require.Equal(t, "registry", registry.Spec.Egress[0].To[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"])
	require.Equal(t, "zot", registry.Spec.Egress[0].To[0].PodSelector.MatchLabels["app.kubernetes.io/name"])
}

func TestBuildNetworkPolicies_omitsKnativePoliciesWhenKnativeIsDisabled(t *testing.T) {
	policies := buildNetworkPolicies("env-e1", validConfig())

	for _, p := range policies {
		require.NotEqual(t, "allow-ingress-from-knative-serving", p.Name)
		require.NotEqual(t, "allow-egress-to-function-gateway", p.Name)
	}
}

func TestBuildNetworkPolicies_letsKnativeServingReachFunctionPods(t *testing.T) {
	cfg := validConfig()
	cfg.KnativeEnabled = true

	p := policyByName(t, buildNetworkPolicies("env-e1", cfg), "allow-ingress-from-knative-serving")

	require.Equal(t, "env-e1", p.Namespace)
	require.Equal(t, []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, p.Spec.PolicyTypes)
	require.Len(t, p.Spec.Ingress, 1)
	require.Len(t, p.Spec.Ingress[0].From, 1)
	require.Equal(t, "knative-serving", p.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"])
	require.Nil(t, p.Spec.Ingress[0].From[0].PodSelector)
}

// The K8s NetworkPolicy that allowed Traefik:9082 for every Host is gone: Cilium
// unions it with the L7 policy, which would let any Host through again (DES-04).
func TestBuildNetworkPolicies_hasNoHostBlindFunctionGatewayPolicy(t *testing.T) {
	cfg := validConfig()
	cfg.KnativeEnabled = true

	for _, p := range buildNetworkPolicies("env-e1", cfg) {
		require.NotEqual(t, "allow-egress-to-function-gateway", p.Name)
	}
}

func TestBuildFunctionGatewayPolicy_letsWorkloadsReachOnlyTheirOwnFunctionsThroughTheInternalEntryPoint(t *testing.T) {
	cfg := validConfig()

	p := buildFunctionGatewayPolicy("env-e1", cfg)

	require.Equal(t, CiliumNetworkPolicyGVK, p.GroupVersionKind())
	require.Equal(t, "env-e1", p.GetNamespace())
	require.Equal(t, "allow-egress-to-own-functions", p.GetName())
	egress, _, _ := unstructured.NestedSlice(p.Object, "spec", "egress")
	require.Len(t, egress, 1)
	rule := egress[0].(map[string]any)
	peer := rule["toEndpoints"].([]any)[0].(map[string]any)["matchLabels"].(map[string]any)
	require.Equal(t, cfg.TraefikNamespace, peer["io.kubernetes.pod.namespace"])
	require.Equal(t, "traefik", peer["app.kubernetes.io/name"])
	toPorts := rule["toPorts"].([]any)[0].(map[string]any)
	require.Equal(t, "9082", toPorts["ports"].([]any)[0].(map[string]any)["port"])
	http := toPorts["rules"].(map[string]any)["http"].([]any)
	require.Len(t, http, 1)
	host := http[0].(map[string]any)["host"].(string)
	re := regexp.MustCompile("^(?:" + host + ")$")
	require.True(t, re.MatchString("fn-abc.env-e1.svc"))
	require.True(t, re.MatchString("fn-abc.env-e1.svc:80"))
	require.False(t, re.MatchString("fn-abc.env-e2.svc"), "another Environment's Function")
	require.False(t, re.MatchString("fn-abc.env-e1.svc.evil.example"))
	require.False(t, re.MatchString("xenv-e1.svc"))
	require.False(t, re.MatchString("fn-abc.env-e1xsvc"), "the dots are literal")
}

func TestBuildKnativePolicies_includesTheFunctionGatewayPolicyOnlyWhenKnativeIsEnabled(t *testing.T) {
	require.Nil(t, buildCiliumPolicies("env-e1", validConfig()))

	cfg := validConfig()
	cfg.KnativeEnabled = true
	got := buildCiliumPolicies("env-e1", cfg)

	require.Len(t, got, 1)
	require.Equal(t, "allow-egress-to-own-functions", got[0].GetName())
}

func TestBuildNetworkPolicies_letsPrometheusScrapeFunctionQueueProxyOnly(t *testing.T) {
	cfg := validConfig()
	cfg.KnativeEnabled = true
	cfg.PrometheusNamespace = "monitoring"

	p := policyByName(t, buildNetworkPolicies("env-e1", cfg), "allow-ingress-from-prometheus")

	require.Equal(t, []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, p.Spec.PolicyTypes)
	require.Equal(t, "function", p.Spec.PodSelector.MatchLabels["paas.dev/workload-kind"])
	require.Len(t, p.Spec.Ingress, 1)
	require.Len(t, p.Spec.Ingress[0].From, 1)
	require.Equal(t, "monitoring", p.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"])
	require.Len(t, p.Spec.Ingress[0].Ports, 1)
	require.Equal(t, int32(9091), p.Spec.Ingress[0].Ports[0].Port.IntVal)
}

func TestBuildNetworkPolicies_omitsPrometheusPolicyUnlessKnativeAndNamespaceAreSet(t *testing.T) {
	knativeOnly := validConfig()
	knativeOnly.KnativeEnabled = true
	namespaceOnly := validConfig()
	namespaceOnly.PrometheusNamespace = "monitoring"

	for _, cfg := range []Config{knativeOnly, namespaceOnly} {
		for _, p := range buildNetworkPolicies("env-e1", cfg) {
			require.NotEqual(t, "allow-ingress-from-prometheus", p.Name)
		}
	}
}

// A Build Pod runs tenant-controlled RUN steps and third-party install scripts
// in the same Namespace as the Environment's running workloads, so it must
// neither reach nor be reached by them (ADR-0070 horizontal isolation).
func TestBuildNetworkPolicies_keepsBuildPodsOutOfSameNamespaceTraffic(t *testing.T) {
	policies := buildNetworkPolicies("env-e1", validConfig())

	for _, name := range []string{"allow-same-namespace", "allow-ingress-from-traefik"} {
		p := policyByName(t, policies, name)
		require.Equal(t, withoutWorkspaces(wantNonBuildPods()), p.Spec.PodSelector, name)
	}
}

func TestBuildNetworkPolicies_sameNamespacePeersExcludeBuildPods(t *testing.T) {
	p := policyByName(t, buildNetworkPolicies("env-e1", validConfig()), "allow-same-namespace")

	require.Len(t, p.Spec.Ingress, 1)
	require.Equal(t, withoutWorkspaces(wantNonBuildPods()), *p.Spec.Ingress[0].From[0].PodSelector)
	require.Len(t, p.Spec.Egress, 1)
	require.Equal(t, withoutWorkspaces(wantNonBuildPods()), *p.Spec.Egress[0].To[0].PodSelector)
}

func wantNonBuildPods() metav1.LabelSelector {
	return metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
		{Key: "paas.dev/build-id", Operator: metav1.LabelSelectorOpDoesNotExist},
	}}
}

// Nothing in a Build Pod talks to S3 (it has no credentials and the logs bucket
// is the controller's), so the storage egress is for workloads only.
func TestBuildNetworkPolicies_storageEgressExcludesBuildPods(t *testing.T) {
	p := policyByName(t, buildNetworkPolicies("env-e1", validConfig()), "allow-egress-storage")

	require.Equal(t, withoutWorkspaces(wantNonBuildPods()), p.Spec.PodSelector)
}

func TestBuildNetworkPolicies_storageEgressAddsIPBlocksForASeparateStorageCluster(t *testing.T) {
	// Arrange: the Storage cluster's entrance sits inside the egress deny ranges (e.g. a kind Docker network)
	cfg := validConfig()
	cfg.StorageCIDRs = []string{"10.244.9.0/24", "fd00:10::9/128"}

	// Act
	storage := policyByName(t, buildNetworkPolicies("env-e1", cfg), "allow-egress-storage")

	// Assert: the in-cluster peer stays, each CIDR becomes an ipBlock, all on the S3 port only
	require.Len(t, storage.Spec.Egress, 1)
	rule := storage.Spec.Egress[0]
	require.Len(t, rule.Ports, 1)
	require.Equal(t, int32(8333), rule.Ports[0].Port.IntVal)
	require.Len(t, rule.To, 3)
	require.NotNil(t, rule.To[0].NamespaceSelector)
	require.Equal(t, "10.244.9.0/24", rule.To[1].IPBlock.CIDR)
	require.Equal(t, "fd00:10::9/128", rule.To[2].IPBlock.CIDR)
}

func TestBuildNetworkPolicies_storageEgressHasNoIPBlockByDefault(t *testing.T) {
	storage := policyByName(t, buildNetworkPolicies("env-e1", validConfig()), "allow-egress-storage")

	require.Len(t, storage.Spec.Egress[0].To, 1)
}

func TestBuildNetworkPolicies_hasNoTenantNATSEgressByDefault(t *testing.T) {
	for _, p := range buildNetworkPolicies("env-e1", validConfig()) {
		require.NotEqual(t, "allow-egress-tenant-nats", p.Name)
	}
}

func TestBuildNetworkPolicies_tenantNATSEgressOpensTheClientPortToTheSeparateClusterOnly(t *testing.T) {
	// Arrange: the NATS cluster's load balancer sits inside the egress deny ranges
	cfg := validConfig()
	cfg.TenantNATSCIDRs = []string{"10.244.9.6/32", "fd00:10::6/128"}

	// Act
	p := policyByName(t, buildNetworkPolicies("env-e1", cfg), "allow-egress-tenant-nats")

	// Assert: workloads only, one ipBlock per CIDR, the NATS client port only
	require.Equal(t, withoutWorkspaces(wantNonBuildPods()), p.Spec.PodSelector)
	require.Len(t, p.Spec.Egress, 1)
	rule := p.Spec.Egress[0]
	require.Len(t, rule.Ports, 1)
	require.Equal(t, int32(4222), rule.Ports[0].Port.IntVal)
	require.Len(t, rule.To, 2)
	require.Equal(t, "10.244.9.6/32", rule.To[0].IPBlock.CIDR)
	require.Equal(t, "fd00:10::6/128", rule.To[1].IPBlock.CIDR)
}
