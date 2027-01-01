package orchestrator

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	reconcile "sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	wsNamespace = "env-e1"
	wsName      = "ws-aaaaaaaaaa"
)

var wsNow = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

func newWorkspace(mutate func(*paasv1beta1.Workspace)) *paasv1beta1.Workspace {
	ws := &paasv1beta1.Workspace{
		ObjectMeta: metav1.ObjectMeta{
			Name: wsName, Namespace: wsNamespace, UID: "uid-ws",
			Labels: map[string]string{paasv1beta1.LabelProjectID: "p1", paasv1beta1.LabelEnvironmentID: "e1"},
		},
		Spec: paasv1beta1.WorkspaceSpec{
			Name: "scratch", Image: "registry.example.com/base:1", Plan: paasv1beta1.WorkspacePlanSmall,
			Network: paasv1beta1.WorkspaceNetworkNone, ExpireTime: metav1.NewTime(wsNow.Add(time.Hour)),
		},
	}
	if mutate != nil {
		mutate(ws)
	}
	return ws
}

func ciliumObject(name string) *unstructured.Unstructured {
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(CiliumNetworkPolicyGVK)
	o.SetNamespace(wsNamespace)
	o.SetName(name)
	return o
}

func denyPolicies() []client.Object {
	return []client.Object{ciliumObject(workspaceDenyIngressPolicy), ciliumObject(workspaceDenyEgressPolicy)}
}

func wsClient(t *testing.T, objs ...client.Object) client.WithWatch {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).WithStatusSubresource(&paasv1beta1.Workspace{}).Build()
}

func reconcileWS(t *testing.T, c client.Client) reconcile.Result {
	t.Helper()
	r := &WorkspaceReconciler{Client: c, Now: func() time.Time { return wsNow }}
	res, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Namespace: wsNamespace, Name: wsName}})
	require.NoError(t, err)
	return res
}

func getPod(t *testing.T, c client.Client) (*corev1.Pod, error) {
	t.Helper()
	var pod corev1.Pod
	err := c.Get(context.Background(), types.NamespacedName{Namespace: wsNamespace, Name: wsName}, &pod)
	return &pod, err
}

func requireWSStatus(t *testing.T, c client.Client, phase paasv1beta1.WorkspacePhase, reason string) {
	t.Helper()
	var ws paasv1beta1.Workspace
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: wsNamespace, Name: wsName}, &ws))
	require.Equal(t, phase, ws.Status.Phase)
	cond := apimeta.FindStatusCondition(ws.Status.Conditions, paasv1beta1.ConditionWorkspaceReady)
	require.NotNil(t, cond)
	require.Equal(t, reason, cond.Reason)
}

func TestWorkspaceReconciler_createsALockedDownPod(t *testing.T) {
	c := wsClient(t, append(denyPolicies(), newWorkspace(nil))...)

	res := reconcileWS(t, c)

	require.Equal(t, time.Hour, res.RequeueAfter, "requeued for the expiry")
	pod, err := getPod(t, c)
	require.NoError(t, err)
	require.Equal(t, "gvisor", *pod.Spec.RuntimeClassName)
	require.Equal(t, corev1.RestartPolicyNever, pod.Spec.RestartPolicy)
	require.False(t, *pod.Spec.AutomountServiceAccountToken)
	require.False(t, *pod.Spec.EnableServiceLinks)
	require.True(t, *pod.Spec.SecurityContext.RunAsNonRoot)
	require.Equal(t, int64(65532), *pod.Spec.SecurityContext.RunAsUser)
	require.Equal(t, corev1.SeccompProfileTypeRuntimeDefault, pod.Spec.SecurityContext.SeccompProfile.Type)
	require.Len(t, pod.Spec.Containers, 1)
	ct := pod.Spec.Containers[0]
	require.Equal(t, "registry.example.com/base:1", ct.Image)
	require.False(t, *ct.SecurityContext.AllowPrivilegeEscalation)
	require.Equal(t, []corev1.Capability{"ALL"}, ct.SecurityContext.Capabilities.Drop)
	require.Empty(t, ct.Env[0].ValueFrom)
	require.Equal(t, "500m", ct.Resources.Limits.Cpu().String())
	require.Equal(t, "512Mi", ct.Resources.Limits.Memory().String())
	require.Equal(t, "2Gi", ct.Resources.Limits.StorageEphemeral().String())
	require.Equal(t, "2Gi", pod.Spec.Volumes[0].EmptyDir.SizeLimit.String())
	require.Len(t, pod.Spec.Volumes, 1, "no Secret, ConfigMap or token volume")
	require.Equal(t, map[string]string{
		paasv1beta1.LabelProjectID: "p1", paasv1beta1.LabelEnvironmentID: "e1",
		paasv1beta1.LabelWorkloadKind: "workspace", paasv1beta1.LabelWorkspaceNetwork: "none",
		paasv1beta1.LabelWorkspaceID: pod.Name,
	}, pod.Labels)
	require.True(t, metav1.IsControlledBy(pod, newWorkspace(nil)))
	requireWSStatus(t, c, paasv1beta1.WorkspacePhaseProvisioning, "Provisioning")
}

func TestWorkspaceReconciler_waitsForTheNetworkPoliciesBeforeMakingThePod(t *testing.T) {
	internet := func(ws *paasv1beta1.Workspace) { ws.Spec.Network = paasv1beta1.WorkspaceNetworkInternet }
	allow := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: workspaceInternetPolicy, Namespace: wsNamespace}}
	cases := map[string][]client.Object{
		"no deny policy":              {newWorkspace(nil)},
		"only one deny policy":        {newWorkspace(nil), ciliumObject(workspaceDenyIngressPolicy)},
		"internet without its allow":  append(denyPolicies(), newWorkspace(internet)),
		"internet without the denies": {newWorkspace(internet), allow},
	}
	for name, objs := range cases {
		t.Run(name, func(t *testing.T) {
			c := wsClient(t, objs...)

			res := reconcileWS(t, c)

			_, err := getPod(t, c)
			require.True(t, apierrors.IsNotFound(err), "no Pod without the policies")
			require.Positive(t, res.RequeueAfter)
			requireWSStatus(t, c, paasv1beta1.WorkspacePhaseProvisioning, "NetworkPolicyMissing")
		})
	}
}

func TestWorkspaceReconciler_labelsAnInternetWorkspace(t *testing.T) {
	ws := newWorkspace(func(ws *paasv1beta1.Workspace) { ws.Spec.Network = paasv1beta1.WorkspaceNetworkInternet })
	allow := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: workspaceInternetPolicy, Namespace: wsNamespace}}
	c := wsClient(t, append(denyPolicies(), ws, allow)...)

	reconcileWS(t, c)

	pod, err := getPod(t, c)
	require.NoError(t, err)
	require.Equal(t, "internet", pod.Labels[paasv1beta1.LabelWorkspaceNetwork])
}

func TestWorkspaceReconciler_aLostPodIsFailedAndNotMadeAgain(t *testing.T) {
	ws := newWorkspace(func(ws *paasv1beta1.Workspace) { ws.Status.PodUID = "uid-gone" })
	c := wsClient(t, append(denyPolicies(), ws)...)

	reconcileWS(t, c)

	_, err := getPod(t, c)
	require.True(t, apierrors.IsNotFound(err))
	requireWSStatus(t, c, paasv1beta1.WorkspacePhaseFailed, "PodLost")
}

func TestWorkspaceReconciler_anExpiredWorkspaceIsDeleted(t *testing.T) {
	ws := newWorkspace(func(ws *paasv1beta1.Workspace) { ws.Spec.ExpireTime = metav1.NewTime(wsNow) })
	c := wsClient(t, append(denyPolicies(), ws)...)

	reconcileWS(t, c)

	err := c.Get(context.Background(), types.NamespacedName{Namespace: wsNamespace, Name: wsName}, &paasv1beta1.Workspace{})
	require.True(t, apierrors.IsNotFound(err))
}

func TestWorkspaceReconciler_reportsWhatThePodIsDoing(t *testing.T) {
	waiting := func(reason string) corev1.PodStatus {
		return corev1.PodStatus{Phase: corev1.PodPending, ContainerStatuses: []corev1.ContainerStatus{{
			Name: "workspace", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason}},
		}}}
	}
	terminated := func(reason, message string) corev1.PodStatus {
		return corev1.PodStatus{Phase: corev1.PodFailed, ContainerStatuses: []corev1.ContainerStatus{{
			Name: "workspace", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: reason, Message: message, ExitCode: 1}},
		}}}
	}
	cases := []struct {
		name   string
		status corev1.PodStatus
		phase  paasv1beta1.WorkspacePhase
		reason string
	}{
		{"ready", corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}, paasv1beta1.WorkspacePhaseReady, "Ready"},
		{"pulling", waiting("ContainerCreating"), paasv1beta1.WorkspacePhaseProvisioning, "Provisioning"},
		{"image pull failure", waiting("ImagePullBackOff"), paasv1beta1.WorkspacePhaseProvisioning, "ImagePullFailed"},
		{"unschedulable", corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: "Unschedulable"}}}, paasv1beta1.WorkspacePhaseProvisioning, "Unschedulable"},
		{"missing command", terminated("Error", "missing command: head"), paasv1beta1.WorkspacePhaseFailed, "ToolMissing"},
		{"no shell", terminated("StartError", "exec: \"sh\": executable file not found"), paasv1beta1.WorkspacePhaseFailed, "StartError"},
		{"out of memory", terminated("OOMKilled", ""), paasv1beta1.WorkspacePhaseFailed, "OOMKilled"},
		{"evicted", corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted", Message: "disk"}, paasv1beta1.WorkspacePhaseFailed, "Evicted"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			ws := newWorkspace(nil)
			pod := buildWorkspacePod(ws)
			pod.Status = tt.status
			c := wsClient(t, append(denyPolicies(), ws, pod)...)

			reconcileWS(t, c)

			requireWSStatus(t, c, tt.phase, tt.reason)
		})
	}
}

func TestWorkspaceReconciler_aPodItDoesNotOwnIsNotAdopted(t *testing.T) {
	stranger := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: wsName, Namespace: wsNamespace}}
	c := wsClient(t, append(denyPolicies(), newWorkspace(nil), stranger)...)

	reconcileWS(t, c)

	requireWSStatus(t, c, paasv1beta1.WorkspacePhaseFailed, "NameConflict")
}

func TestWorkspaceReconciler_aQuotaRefusalIsReportedAndRetried(t *testing.T) {
	base := wsClient(t, append(denyPolicies(), newWorkspace(nil))...)
	c := interceptor.NewClient(base, interceptor.Funcs{
		Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if _, ok := obj.(*corev1.Pod); ok {
				return apierrors.NewForbidden(corev1.Resource("pods"), obj.GetName(), errorString("exceeded quota: tenant-quota"))
			}
			return cl.Create(ctx, obj, opts...)
		},
	})

	res := reconcileWS(t, c)

	require.Positive(t, res.RequeueAfter)
	requireWSStatus(t, c, paasv1beta1.WorkspacePhaseProvisioning, "QuotaExceeded")
}

type errorString string

func (e errorString) Error() string { return string(e) }

// A status write from a stale cache is routine; it is retried without an error log.
func TestWorkspaceReconciler_aWriteConflictIsRetriedQuietly(t *testing.T) {
	base := wsClient(t, append(denyPolicies(), newWorkspace(nil))...)
	c := interceptor.NewClient(base, interceptor.Funcs{
		SubResourceUpdate: func(context.Context, client.Client, string, client.Object, ...client.SubResourceUpdateOption) error {
			return apierrors.NewConflict(corev1.Resource("workspaces"), wsName, errorString("modified"))
		},
	})

	res := reconcileWS(t, c)

	require.Equal(t, conflictRequeueDelay, res.RequeueAfter)
}
