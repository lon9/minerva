package orchestrator

import (
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	workspaceContainer = "workspace"
	workspaceDir       = "/workspace"
	// workspaceUID is forced on the Pod, so an image built to run as root still starts.
	workspaceUID         int64 = 65532
	workspaceStopSeconds int64 = 5
	missingCommandPrefix       = "missing command: "
)

// workspaceCommands are what exec and file transfer need from the image (workspace-design.md ch.4).
var workspaceCommands = []string{"sleep", "timeout", "cat", "head", "wc", "sha256sum", "mkdir", "tail", "date"}

// workspaceEntrypoint checks the image before the Workspace counts as Ready, so a missing command
// is the Workspace's failure and not a later exec's, then only waits: commands arrive by exec.
// The sleep runs in the background so that the shell, as PID 1, can answer SIGTERM at once.
var workspaceEntrypoint = `for c in ` + strings.Join(workspaceCommands, " ") + `; do
  command -v "$c" >/dev/null 2>&1 || { echo "` + missingCommandPrefix + `$c" >/dev/termination-log; exit 1; }
done
trap 'exit 0' TERM
while :; do sleep 3600 & wait $!; done`

type workspaceSize struct{ cpu, memory, disk string }

var workspaceSizes = map[paasv1beta1.WorkspacePlan]workspaceSize{
	paasv1beta1.WorkspacePlanSmall:  {cpu: "500m", memory: "512Mi", disk: "2Gi"},
	paasv1beta1.WorkspacePlanMedium: {cpu: "1", memory: "1Gi", disk: "4Gi"},
	paasv1beta1.WorkspacePlanLarge:  {cpu: "4", memory: "8Gi", disk: "20Gi"},
}

func workspaceNetworkLabel(network paasv1beta1.WorkspaceNetwork) string {
	if network == paasv1beta1.WorkspaceNetworkInternet {
		return paasv1beta1.WorkspaceNetworkLabelAllow
	}
	return paasv1beta1.WorkspaceNetworkLabelNone
}

// buildWorkspacePod renders the Pod of a Workspace: named like it (exec is confined to that name),
// under gVisor, without a token, a Secret or a ConfigMap (ADR-0161).
func buildWorkspacePod(ws *paasv1beta1.Workspace) *corev1.Pod {
	size, ok := workspaceSizes[ws.Spec.Plan]
	if !ok {
		size = workspaceSizes[paasv1beta1.WorkspacePlanSmall]
	}
	resources := corev1.ResourceList{
		corev1.ResourceCPU:              resource.MustParse(size.cpu),
		corev1.ResourceMemory:           resource.MustParse(size.memory),
		corev1.ResourceEphemeralStorage: resource.MustParse(size.disk),
	}
	disk := resource.MustParse(size.disk)
	volumes := []corev1.Volume{{Name: workspaceContainer, VolumeSource: corev1.VolumeSource{
		EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: &disk},
	}}}
	mounts := []corev1.VolumeMount{{Name: workspaceContainer, MountPath: workspaceDir}}
	volumes, mounts = appendWorkspaceVolumes(volumes, mounts, ws.Spec.Volumes)
	labels := map[string]string{
		paasv1beta1.LabelProjectID:        ws.Labels[paasv1beta1.LabelProjectID],
		paasv1beta1.LabelEnvironmentID:    ws.Labels[paasv1beta1.LabelEnvironmentID],
		paasv1beta1.LabelWorkloadKind:     paasv1beta1.WorkloadKindWorkspace,
		paasv1beta1.LabelWorkspaceNetwork: workspaceNetworkLabel(ws.Spec.Network),
		paasv1beta1.LabelWorkspaceID:      ws.Name,
	}
	if len(ws.Spec.ApplicationAccess) > 0 {
		labels[paasv1beta1.LabelWorkspaceAccess] = paasv1beta1.WorkspaceAccessLabelTrue
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: ws.Name, Namespace: ws.Namespace,
			Labels:          labels,
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(ws, paasv1beta1.GroupVersion.WithKind("Workspace"))},
		},
		Spec: corev1.PodSpec{
			RuntimeClassName:              new(runtimeClassGVisor),
			RestartPolicy:                 corev1.RestartPolicyNever,
			AutomountServiceAccountToken:  new(false),
			EnableServiceLinks:            new(false),
			TerminationGracePeriodSeconds: new(workspaceStopSeconds),
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot: new(true), RunAsUser: new(workspaceUID), RunAsGroup: new(workspaceUID), FSGroup: new(workspaceUID),
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
			Containers: []corev1.Container{{
				Name:       workspaceContainer,
				Image:      ws.Spec.Image,
				Command:    []string{"sh", "-c", workspaceEntrypoint},
				WorkingDir: workspaceDir,
				Env:        []corev1.EnvVar{{Name: "HOME", Value: workspaceDir}},
				Resources:  corev1.ResourceRequirements{Requests: resources, Limits: resources},
				SecurityContext: &corev1.SecurityContext{
					AllowPrivilegeEscalation: new(false),
					Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
				},
				VolumeMounts: mounts,
			}},
			Volumes: volumes,
		},
	}
}

// appendWorkspaceVolumes adds the directories of Volumes a Workspace shows (ADR-0176). A Volume
// has one Pod volume, however many of its directories are mounted; the claim is named like the
// Volume. fsGroup in the Pod's security context is what lets the non-root user write.
func appendWorkspaceVolumes(volumes []corev1.Volume, mounts []corev1.VolumeMount, wanted []paasv1beta1.WorkspaceVolumeMount) ([]corev1.Volume, []corev1.VolumeMount) {
	seen := map[string]bool{}
	for _, m := range wanted {
		if !seen[m.VolumeRef] {
			seen[m.VolumeRef] = true
			volumes = append(volumes, corev1.Volume{
				Name:         m.VolumeRef,
				VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: m.VolumeRef}},
			})
		}
		mounts = append(mounts, corev1.VolumeMount{Name: m.VolumeRef, MountPath: m.MountPath, SubPath: m.SubPath, ReadOnly: m.ReadOnly})
	}
	return volumes, mounts
}
