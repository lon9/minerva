package orchestrator

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	containerName = "app"
	// runtimeClassGVisor is the sandbox every tenant Pod must run under (ADR-0081).
	runtimeClassGVisor = "gvisor"

	defaultTargetUtilization int32 = 80

	// A terminating Pod gets SIGTERM at the same moment its endpoint is removed,
	// but Traefik learns of the removal a moment later, so requests keep landing
	// on a dying Pod (502 on Canary promotion, observed on the dev cluster). The
	// preStop sleep keeps the app serving until routing has caught up. It is the
	// native sleep action because tenant images may have no shell.
	preStopDrainSeconds           = 10
	terminationGracePeriodSeconds = preStopDrainSeconds + 30

	// Flagger Canary tunables. The interval must exceed Prometheus's scrape
	// interval by a wide margin and the threshold must tolerate the first
	// empty analysis windows (spike plan items 5/7: 3 was too few, 10 passed).
	canaryInterval                = "30s"
	canaryThreshold         int64 = 10
	canaryProgressDeadlineS int64 = 600

	// The projected token is the only credential a tenant Pod holds; it is
	// short-lived and kubelet-refreshed, and its audience is the platform's
	// alone (ADR-0063, ADR-0081). The expiration is Kubernetes' minimum (600s):
	// Hydra accepts each projected token once, so the kubelet has to rotate it
	// (at 80%) before the 10m access token is refreshed.
	workloadTokenVolume            = "workload-identity"
	workloadTokenMountPath         = "/var/run/secrets/minerva/workload-identity"
	workloadTokenFile              = "token"
	workloadTokenExpirationSeconds = 600

	// analysisProfileDefault is the only platform-defined MetricTemplate profile so far (ADR-0071).
	analysisProfileDefault = "default"

	// platformMetricTemplateNamespace holds the platform-owned Flagger
	// MetricTemplates (deploy/helm/flagger/templates/metrictemplates.yaml). They sit outside
	// tenant namespaces so a tenant cannot shadow them with their own PromQL.
	platformMetricTemplateNamespace = "flagger-system"
)

// FlaggerCanaryGVK identifies Flagger's Canary CRD.
var FlaggerCanaryGVK = schema.GroupVersionKind{Group: "flagger.app", Version: "v1beta1", Kind: "Canary"}

// errUnknownAnalysisProfile means a Release names an analysis profile the
// platform does not define; the tenant cannot supply metrics of their own.
var errUnknownAnalysisProfile = errors.New("unknown analysis profile")

// labelSelectorName is the selector label Flagger insists on: it rejects a
// Canary target whose Deployment selector has none of app, name or
// app.kubernetes.io/name, and never leaves Initializing.
const labelSelectorName = "app.kubernetes.io/name"

// isWorker reports whether app runs unexposed (ADR-0085). Anything else,
// including an object stored before kind existed, is a web Application.
func isWorker(app *paasv1beta1.Application) bool {
	return app.Spec.Kind == paasv1beta1.ApplicationKindWorker
}

func workloadLabels(app *paasv1beta1.Application) map[string]string {
	return map[string]string{
		labelSelectorName:              app.Name,
		paasv1beta1.LabelProjectID:     app.Labels[paasv1beta1.LabelProjectID],
		paasv1beta1.LabelEnvironmentID: app.Labels[paasv1beta1.LabelEnvironmentID],
		paasv1beta1.LabelApplicationID: app.Name,
		paasv1beta1.LabelWorkloadKind:  paasv1beta1.WorkloadKindApplication,
		paasv1beta1.LabelWorkloadID:    app.Name,
	}
}

func selectorLabels(app *paasv1beta1.Application) map[string]string {
	return map[string]string{labelSelectorName: app.Name}
}

func ownerOf(app *paasv1beta1.Application) []metav1.OwnerReference {
	return []metav1.OwnerReference{{
		APIVersion:         paasv1beta1.GroupVersion.String(),
		Kind:               "Application",
		Name:               app.Name,
		UID:                app.UID,
		Controller:         new(true),
		BlockOwnerDeletion: new(true),
	}}
}

// buildDeployment renders the single per-Application Deployment for the active
// Release. The isolation settings are fixed here and not tenant-configurable
// (ADR-0081): gVisor, non-root, no privilege escalation, no capabilities, no
// ambient service account token; the only credential is the projected
// Workload Identity token of the Application's own ServiceAccount.
func buildDeployment(app *paasv1beta1.Application, rel *paasv1beta1.Release, imageRef, tokenAudience, gatewayURL string, cfg *paasv1beta1.ConfigRevision) *appsv1.Deployment {
	labels := workloadLabels(app)
	podLabels := workloadLabels(app)
	podLabels[paasv1beta1.LabelReleaseID] = rel.Name

	replicas := baseReplicas(app)
	annotations := map[string]string(nil)
	if app.Spec.Suspended {
		replicas = 0
		annotations = map[string]string{annotationSuspended: "true"}
	}
	podSecurity := isolatedPodSecurityContext()
	var strategy appsv1.DeploymentStrategy
	podVolumes := []corev1.Volume{workloadTokenVolumeFor(tokenAudience)}
	container := buildContainer(app, rel, imageRef, gatewayURL, cfg)
	if len(app.Spec.Volumes) > 0 {
		// A ReadWriteOnce claim has one holder: the old Pod goes before the new one starts.
		strategy = appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType}
		withVolumeFSGroup(podSecurity)
		pv, mounts := volumeMountsFor(app.Spec.Volumes)
		podVolumes = append(podVolumes, pv...)
		container.VolumeMounts = append(container.VolumeMounts, mounts...)
	}
	return &appsv1.Deployment{
		Name: app.Name, Namespace: app.Namespace, Labels: labels, Annotations: annotations, OwnerReferences: ownerOf(app),
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Strategy: strategy,
			Selector: &metav1.LabelSelector{MatchLabels: selectorLabels(app)},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: podLabels},
				Spec: corev1.PodSpec{
					RuntimeClassName:              new(runtimeClassGVisor),
					ServiceAccountName:            app.Name,
					AutomountServiceAccountToken:  new(false),
					TerminationGracePeriodSeconds: ptr.To[int64](terminationGracePeriodSeconds),
					Volumes:                       podVolumes,
					SecurityContext:               podSecurity,
					Containers:                    []corev1.Container{container},
				},
			},
		},
	}
}

// isolatedPodSecurityContext and isolatedContainerSecurityContext are the fixed
// settings every tenant Pod gets, Application or Job alike (ADR-0081).
func isolatedPodSecurityContext() *corev1.PodSecurityContext {
	return &corev1.PodSecurityContext{
		RunAsNonRoot:   new(true),
		SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
	}
}

func isolatedContainerSecurityContext() *corev1.SecurityContext {
	return &corev1.SecurityContext{
		RunAsNonRoot:             new(true),
		AllowPrivilegeEscalation: new(false),
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
	}
}

// baseReplicas is the replica count a running Application starts from: the
// scaling policy's minimum, or one Pod without a policy.
func baseReplicas(app *paasv1beta1.Application) int32 {
	if app.Spec.Scaling != nil {
		return app.Spec.Scaling.MinReplicas
	}
	return 1
}

// buildServiceAccount renders the Application's dedicated ServiceAccount. It
// has no RoleBinding and no ambient token: what it may do in Minerva is
// granted only by an explicit WorkloadIdentityBinding plus RoleBinding.
func buildServiceAccount(app *paasv1beta1.Application) *corev1.ServiceAccount {
	return &corev1.ServiceAccount{
		Name: app.Name, Namespace: app.Namespace, Labels: workloadLabels(app), OwnerReferences: ownerOf(app),
		AutomountServiceAccountToken: new(false),
	}
}

func workloadTokenVolumeFor(audience string) corev1.Volume {
	return corev1.Volume{
		Name: workloadTokenVolume,
		Projected: &corev1.ProjectedVolumeSource{
			Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{
				Audience:          audience,
				ExpirationSeconds: ptr.To[int64](workloadTokenExpirationSeconds),
				Path:              workloadTokenFile,
			}}},
		},
	}
}

func buildContainer(app *paasv1beta1.Application, rel *paasv1beta1.Release, imageRef, gatewayURL string, cfg *paasv1beta1.ConfigRevision) corev1.Container {
	spec := rel.Spec.Container
	c := corev1.Container{
		Name:            containerName,
		Image:           imageRef,
		Command:         spec.Command,
		Args:            spec.Args,
		SecurityContext: isolatedContainerSecurityContext(),
	}
	c.VolumeMounts = []corev1.VolumeMount{{Name: workloadTokenVolume, MountPath: workloadTokenMountPath, ReadOnly: true}}
	c.Env, c.EnvFrom = buildEnv(spec.Env, cfg)
	c.Env = append(platformEnv(app.Labels, gatewayURL), c.Env...)
	c.ReadinessProbe = buildProbe(spec.ReadinessProbe, spec.Port)
	if !isWorker(app) || spec.Port != 0 {
		c.Ports = []corev1.ContainerPort{{ContainerPort: spec.Port, Protocol: corev1.ProtocolTCP}}
		if c.ReadinessProbe == nil {
			c.ReadinessProbe = &corev1.Probe{
				TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(spec.Port)}}
		}
	}
	c.LivenessProbe = buildProbe(spec.LivenessProbe, spec.Port)
	c.Lifecycle = &corev1.Lifecycle{PreStop: &corev1.LifecycleHandler{
		Sleep: &corev1.SleepAction{Seconds: preStopDrainSeconds},
	}}
	if r := app.Spec.Resources; r != nil {
		c.Resources = corev1.ResourceRequirements{Requests: r.Requests, Limits: r.Limits}
	}
	return c
}

// Names the platform injects into every Application and Function so a workload
// need not be told which Project it runs in or where the API is. The prefix is
// reserved (workloadspec.ReservedEnvPrefix), so no tenant value can collide.
const (
	envAPIURL        = "MINERVA_API_URL"
	envProjectID     = "MINERVA_PROJECT_ID"
	envEnvironmentID = "MINERVA_ENVIRONMENT_ID"
)

// platformEnv renders the injected variables from the workload's own labels:
// they are the identity the workload's token is exchanged for, so they name the
// Project it can act on by default. Calling another Project is the tenant's
// explicit choice (and needs a RoleBinding there); it never rewrites these.
func platformEnv(labels map[string]string, gatewayURL string) []corev1.EnvVar {
	return []corev1.EnvVar{
		{Name: envAPIURL, Value: gatewayURL},
		{Name: envProjectID, Value: labels[paasv1beta1.LabelProjectID]},
		{Name: envEnvironmentID, Value: labels[paasv1beta1.LabelEnvironmentID]},
	}
}

// buildEnv renders the container environment: the pinned ConfigRevision's
// non-secret data first (key order, for a stable template hash), then the
// Release's literal env. A name in both takes the Release value (ADR-0078).
// The ConfigRevision's Secret is exposed through envFrom, and its databaseRefs
// and kvRefs through secretKeyRef on the Database's or KVStore's own Secret, so
// values never pass through the CRD or this controller.
func buildEnv(literals []paasv1beta1.EnvVar, cfg *paasv1beta1.ConfigRevision) ([]corev1.EnvVar, []corev1.EnvFromSource) {
	var env []corev1.EnvVar
	var envFrom []corev1.EnvFromSource
	if cfg != nil {
		overridden := make(map[string]struct{}, len(literals))
		for _, e := range literals {
			overridden[e.Name] = struct{}{}
		}
		for _, k := range slices.Sorted(maps.Keys(cfg.Spec.Data)) {
			if _, ok := overridden[k]; !ok {
				env = append(env, corev1.EnvVar{Name: k, Value: cfg.Spec.Data[k]})
			}
		}
		refs := slices.SortedFunc(slices.Values(cfg.Spec.DatabaseRefs), func(a, b paasv1beta1.DatabaseRef) int {
			return strings.Compare(a.Name, b.Name)
		})
		for _, ref := range refs {
			if _, ok := overridden[ref.Name]; !ok {
				env = append(env, databaseRefEnv(ref))
			}
		}
		kvRefs := slices.SortedFunc(slices.Values(cfg.Spec.KVRefs), func(a, b paasv1beta1.KVRef) int {
			return strings.Compare(a.Name, b.Name)
		})
		for _, ref := range kvRefs {
			if _, ok := overridden[ref.Name]; !ok {
				env = append(env, kvRefEnv(ref))
			}
		}
		if cfg.Spec.SecretName != "" {
			envFrom = append(envFrom, corev1.EnvFromSource{SecretRef: &corev1.SecretEnvSource{
				Name: cfg.Spec.SecretName,
			}})
		}
	}
	for _, e := range literals {
		env = append(env, corev1.EnvVar{Name: e.Name, Value: e.Value})
	}
	return env, envFrom
}

// databaseRefEnv points an environment variable at one value of a Database's
// CNPG-generated Secret.
func databaseRefEnv(ref paasv1beta1.DatabaseRef) corev1.EnvVar {
	secretName, secretKey := ref.Key.SecretSource(ref.DatabaseID)
	return corev1.EnvVar{Name: ref.Name, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
		Name: secretName, Key: secretKey,
	}}}
}

// kvRefEnv points an environment variable at one value of a KVStore's connection
// Secret, which kv-admin writes.
func kvRefEnv(ref paasv1beta1.KVRef) corev1.EnvVar {
	return corev1.EnvVar{Name: ref.Name, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
		Name: paasv1beta1.KVConnSecretName(ref.KVID), Key: string(ref.Key),
	}}}
}

func buildProbe(p *paasv1beta1.ProbeSpec, port int32) *corev1.Probe {
	if p == nil {
		return nil
	}
	out := &corev1.Probe{
		InitialDelaySeconds: p.InitialDelaySeconds,
		PeriodSeconds:       p.PeriodSeconds,
		FailureThreshold:    p.FailureThreshold,
	}
	switch p.Type {
	case paasv1beta1.ProbeHTTP:
		out.HTTPGet = &corev1.HTTPGetAction{Path: p.Path, Port: intstr.FromInt32(port)}
	case paasv1beta1.ProbeExec:
		out.Exec = &corev1.ExecAction{Command: p.Command}
	default:
		out.TCPSocket = &corev1.TCPSocketAction{Port: intstr.FromInt32(port)}
	}
	return out
}

// buildService is the in-cluster entry for a RollingUpdate Application, or for
// a worker that declares a port (ADR-0177). It is always ClusterIP. A
// Canary Application's Services are created and managed by Flagger instead.
func buildService(app *paasv1beta1.Application, rel *paasv1beta1.Release) *corev1.Service {
	// A worker's port is plain TCP (ADR-0177): naming it "http" would mislead
	// anything that picks a protocol from the port name.
	portName := "http"
	if isWorker(app) {
		portName = "tcp"
	}
	return &corev1.Service{
		Name: app.Name, Namespace: app.Namespace, Labels: workloadLabels(app), OwnerReferences: ownerOf(app),
		Spec: corev1.ServiceSpec{
			Selector: selectorLabels(app),
			Ports: []corev1.ServicePort{{
				Name: portName, Protocol: corev1.ProtocolTCP,
				Port: rel.Spec.Container.Port, TargetPort: intstr.FromInt32(rel.Spec.Container.Port),
			}},
		},
	}
}

// buildNameAlias is an ExternalName Service named like the Application that
// points at its Service, so that the name resolves in the Namespace (the same
// device as a Function's name, function_ingress.go).
func buildNameAlias(app *paasv1beta1.Application) *corev1.Service {
	return &corev1.Service{
		Name: app.Spec.Name, Namespace: app.Namespace, Labels: workloadLabels(app), OwnerReferences: ownerOf(app),
		Spec: corev1.ServiceSpec{
			Type:         corev1.ServiceTypeExternalName,
			ExternalName: fmt.Sprintf("%s.%s.svc.cluster.local", app.Name, app.Namespace),
		},
	}
}

// buildHPA renders the HorizontalPodAutoscaler for the Application's scaling
// policy, or nil when it has none (a fixed single replica).
func buildHPA(app *paasv1beta1.Application) *autoscalingv2.HorizontalPodAutoscaler {
	s := app.Spec.Scaling
	if s == nil {
		return nil
	}
	metric := corev1.ResourceCPU
	if s.Metric == paasv1beta1.ScalingMetricMemory {
		metric = corev1.ResourceMemory
	}
	utilization := defaultTargetUtilization
	if s.TargetUtilization > 0 {
		utilization = s.TargetUtilization
	}
	return &autoscalingv2.HorizontalPodAutoscaler{
		Name: app.Name, Namespace: app.Namespace, Labels: workloadLabels(app), OwnerReferences: ownerOf(app),
		Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
			ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{APIVersion: "apps/v1", Kind: "Deployment", Name: app.Name},
			MinReplicas:    new(s.MinReplicas),
			MaxReplicas:    s.MaxReplicas,
			Metrics: []autoscalingv2.MetricSpec{{
				Type: autoscalingv2.ResourceMetricSourceType,
				Resource: &autoscalingv2.ResourceMetricSource{
					Name:   metric,
					Target: autoscalingv2.MetricTarget{Type: autoscalingv2.UtilizationMetricType, AverageUtilization: new(utilization)},
				},
			}},
		},
	}
}

// buildCanary renders Flagger's Canary for a Canary-strategy Release
// (provider traefik, ADR-0071). skipAnalysis is true only while a Rollback is
// being applied.
func buildCanary(app *paasv1beta1.Application, rel *paasv1beta1.Release, skipAnalysis bool) (*unstructured.Unstructured, error) {
	strategy := rel.Spec.RolloutStrategy
	weights := make([]any, len(strategy.CanarySteps))
	for i, st := range strategy.CanarySteps {
		weights[i] = int64(st.Weight)
	}
	analysis := map[string]any{
		"interval":    canaryInterval,
		"threshold":   canaryThreshold,
		"stepWeights": weights,
	}
	if a := strategy.Analysis; a != nil && a.Enabled {
		if a.Profile != "" && a.Profile != analysisProfileDefault {
			return nil, fmt.Errorf("%w %q", errUnknownAnalysisProfile, a.Profile)
		}
		analysis["metrics"] = defaultAnalysisMetrics()
	}
	spec := map[string]any{
		"provider": "traefik",
		"targetRef": map[string]any{
			"apiVersion": "apps/v1", "kind": "Deployment", "name": app.Name,
		},
		"progressDeadlineSeconds": canaryProgressDeadlineS,
		"service": map[string]any{
			"port": int64(rel.Spec.Container.Port), "targetPort": int64(rel.Spec.Container.Port),
		},
		"skipAnalysis": skipAnalysis,
		"analysis":     analysis,
	}
	if app.Spec.Suspended {
		// Flagger must stop reconciling, or it scales the zeroed primary back up
		// (spike plan item 9).
		spec["suspend"] = true
	}
	if app.Spec.Scaling != nil {
		spec["autoscalerRef"] = map[string]any{"apiVersion": "autoscaling/v2", "kind": "HorizontalPodAutoscaler", "name": app.Name}
	}
	c := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	c.SetGroupVersionKind(FlaggerCanaryGVK)
	c.SetName(app.Name)
	c.SetNamespace(app.Namespace)
	c.SetLabels(workloadLabels(app))
	c.SetOwnerReferences(ownerOf(app))
	return c, nil
}

// defaultAnalysisMetrics reference the platform's fixed MetricTemplates rather
// than Flagger's built-ins: error-rate treats "every request failed" as 100%,
// where the built-in success-rate query returns no value and stalls the
// rollback for minutes. Tenants cannot supply PromQL (ADR-0071).
func defaultAnalysisMetrics() []any {
	return []any{
		platformMetric("error-rate", map[string]any{"max": int64(1)}, "1m"),
		platformMetric("latency-p99", map[string]any{"max": int64(500)}, "30s"),
	}
}

func platformMetric(name string, thresholdRange map[string]any, interval string) map[string]any {
	return map[string]any{
		"name":           name,
		"thresholdRange": thresholdRange,
		"interval":       interval,
		"templateRef":    map[string]any{"name": name, "namespace": platformMetricTemplateNamespace},
	}
}
