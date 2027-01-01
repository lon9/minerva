package orchestrator

import (
	"fmt"
	"strconv"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kvsecret"
)

const (
	// DefaultKVImage is the Valkey image used when PLATFORM_KV_IMAGE is empty. It is pinned by
	// the multi-arch index digest (the tag is only for humans). To update: re-run the spike
	// (scripts/spike/kv) against the new image, then change the tag and digest together (RUNBOOK
	// "KV Service (Valkey)").
	DefaultKVImage = "valkey/valkey:8.1-alpine@sha256:c3b7a10e8080c9de0c61791a78c791b293fa440e791d7b67bcd2be968f3446a7"

	kvPort = 6379
	// kvUserID is the uid/gid of the valkey user in the official image. The image runs as root
	// unless told otherwise, which PSS restricted refuses (spike C5).
	kvUserID = 999

	kvServerMount = "/etc/valkey"
	kvACLPath     = kvServerMount + "/users.acl"

	// kvDataLimit caps the emptyDir at /data. Nothing is persisted, so it stays tiny.
	kvDataLimit = "16Mi"
	// kvEphemeralStorage is the container's ephemeral-storage request and limit, so the
	// Environment quota (which requires one) admits the Pod.
	kvEphemeralStorage = "32Mi"
)

// kvPlanSpec is one fixed plan (kv-service-design.md ch.4). The memory values are the ADR-0154
// initial proposal; spike C1 showed a full store sits at about 1.17x maxmemory, so they have
// room. CPU and maxclients are provisional.
type kvPlanSpec struct {
	maxmemoryMiB         int
	memoryMiB            int
	cpuRequest, cpuLimit string
	maxClients           int
}

var kvPlans = map[paasv1beta1.KVPlan]kvPlanSpec{
	paasv1beta1.KVPlanNano:   {64, 128, "50m", "250m", 1000},
	paasv1beta1.KVPlanSmall:  {256, 384, "100m", "500m", 5000},
	paasv1beta1.KVPlanMedium: {1024, 1536, "250m", "1", 10000},
}

func kvLabels(kv *paasv1beta1.KVStore) map[string]string {
	return map[string]string{
		paasv1beta1.LabelProjectID:     kv.Labels[paasv1beta1.LabelProjectID],
		paasv1beta1.LabelEnvironmentID: kv.Labels[paasv1beta1.LabelEnvironmentID],
		paasv1beta1.LabelKVID:          kv.Name,
		paasv1beta1.LabelWorkloadKind:  paasv1beta1.WorkloadKindKV,
		paasv1beta1.LabelWorkloadID:    kv.Name,
	}
}

func (c Config) kvImage() string {
	if c.KVImage != "" {
		return c.KVImage
	}
	return DefaultKVImage
}

// buildValkey translates a KVStore into the Deployment that runs it. It is pure: the owner
// reference and the desired-state hash are added by the caller.
func buildValkey(kv *paasv1beta1.KVStore, cfg Config) (*appsv1.Deployment, error) {
	plan, ok := kvPlans[kv.Spec.Plan]
	if !ok {
		return nil, fmt.Errorf("kv plan %q is not supported", kv.Spec.Plan)
	}
	eviction := kv.Spec.EvictionPolicy
	if eviction == "" {
		eviction = paasv1beta1.KVEvictionAllKeysLRU
	}
	replicas := int32(1)
	if kv.Spec.Suspended {
		replicas = 0
	}
	labels := kvLabels(kv)
	selector := map[string]string{paasv1beta1.LabelKVID: kv.Name}
	var podAnnotations map[string]string
	if kv.Spec.CredentialsGeneration > 0 {
		podAnnotations = map[string]string{paasv1beta1.AnnotationKVCredentialsGeneration: strconv.FormatInt(kv.Spec.CredentialsGeneration, 10)}
	}
	mem := resource.MustParse(strconv.Itoa(plan.memoryMiB) + "Mi")
	eph := resource.MustParse(kvEphemeralStorage)
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: kv.Name, Namespace: kv.Namespace, Labels: labels},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
			Selector: &metav1.LabelSelector{MatchLabels: selector},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: podAnnotations},
				Spec: corev1.PodSpec{
					AutomountServiceAccountToken: ptr.To(false),
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot:   ptr.To(true),
						RunAsUser:      ptr.To(int64(kvUserID)),
						RunAsGroup:     ptr.To(int64(kvUserID)),
						FSGroup:        ptr.To(int64(kvUserID)),
						SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
					},
					Containers: []corev1.Container{{
						Name:  "valkey",
						Image: cfg.kvImage(),
						Args:  valkeyArgs(plan, eviction),
						Ports: []corev1.ContainerPort{{Name: "valkey", ContainerPort: kvPort}},
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse(plan.cpuRequest), corev1.ResourceMemory: mem,
								corev1.ResourceEphemeralStorage: eph,
							},
							Limits: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse(plan.cpuLimit), corev1.ResourceMemory: mem,
								corev1.ResourceEphemeralStorage: eph,
							},
						},
						SecurityContext: &corev1.SecurityContext{
							AllowPrivilegeEscalation: ptr.To(false),
							ReadOnlyRootFilesystem:   ptr.To(true),
							Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
						},
						ReadinessProbe: &corev1.Probe{
							ProbeHandler:  corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(kvPort)}},
							PeriodSeconds: 5,
						},
						VolumeMounts: []corev1.VolumeMount{
							{Name: "data", MountPath: "/data"},
							{Name: "server", MountPath: kvServerMount, ReadOnly: true},
						},
					}},
					Volumes: []corev1.Volume{
						{Name: "data", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: ptr.To(resource.MustParse(kvDataLimit))}}},
						{Name: "server", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: kvsecret.ServerSecretName(kv.Name)}}},
					},
				},
			},
		},
	}, nil
}

// valkeyArgs disables persistence and plaintext, and derives the limits from the plan. The
// ACL file disables the default user and gives "app" everything except @admin and MODULE
// (ADR-0154 Decision 9; spike C3 found -@dangerous too strict: it takes INFO away).
func valkeyArgs(plan kvPlanSpec, eviction paasv1beta1.KVEvictionPolicy) []string {
	return []string{
		"valkey-server",
		"--dir", "/data",
		"--save", "",
		"--appendonly", "no",
		"--port", "0",
		"--tls-port", strconv.Itoa(kvPort),
		"--tls-cert-file", kvServerMount + "/tls.crt",
		"--tls-key-file", kvServerMount + "/tls.key",
		"--tls-ca-cert-file", kvServerMount + "/ca.crt",
		"--tls-auth-clients", "no",
		"--aclfile", kvACLPath,
		"--maxmemory", strconv.Itoa(plan.maxmemoryMiB) + "mb",
		"--maxmemory-policy", string(eviction),
		"--maxclients", strconv.Itoa(plan.maxClients),
	}
}

// buildValkeyService is the ClusterIP Service, named after spec.name so the host is
// <name>.<env-namespace>.svc.
func buildValkeyService(kv *paasv1beta1.KVStore) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: kv.Spec.Name, Namespace: kv.Namespace, Labels: kvLabels(kv)},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{paasv1beta1.LabelKVID: kv.Name},
			Ports:    []corev1.ServicePort{{Name: "valkey", Port: kvPort, TargetPort: intstr.FromInt32(kvPort)}},
		},
	}
}

func kvEndpoint(kv *paasv1beta1.KVStore) *paasv1beta1.KVEndpoint {
	return &paasv1beta1.KVEndpoint{Host: kvsecret.Store{Name: kv.Spec.Name, Namespace: kv.Namespace}.Host(), Port: kvPort}
}

// addKVQuota adds, in place, what kvs need on top of the tenant base. Suspended stores are
// counted in full so a resume is never refused by the quota.
func addKVQuota(hard corev1.ResourceList, kvs []paasv1beta1.KVStore) {
	for i := range kvs {
		plan, ok := kvPlans[kvs[i].Spec.Plan]
		if !ok {
			continue
		}
		mem := resource.MustParse(strconv.Itoa(plan.memoryMiB) + "Mi")
		add(hard, corev1.ResourcePods, *resource.NewQuantity(1, resource.DecimalSI))
		add(hard, corev1.ResourceServices, *resource.NewQuantity(1, resource.DecimalSI))
		add(hard, corev1.ResourceSecrets, *resource.NewQuantity(2, resource.DecimalSI))
		add(hard, corev1.ResourceRequestsCPU, resource.MustParse(plan.cpuRequest))
		add(hard, corev1.ResourceLimitsCPU, resource.MustParse(plan.cpuLimit))
		add(hard, corev1.ResourceRequestsMemory, mem)
		add(hard, corev1.ResourceLimitsMemory, mem)
		add(hard, corev1.ResourceRequestsEphemeralStorage, resource.MustParse(kvEphemeralStorage))
		add(hard, corev1.ResourceLimitsEphemeralStorage, resource.MustParse(kvEphemeralStorage))
	}
}
