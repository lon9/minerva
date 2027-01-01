package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/reconcileconc"
)

const (
	reasonWorkspaceReady         = "Ready"
	reasonWorkspaceProvisioning  = "Provisioning"
	reasonWorkspacePolicyMissing = "NetworkPolicyMissing"
	reasonWorkspaceQuota         = "QuotaExceeded"
	reasonWorkspaceImagePull     = "ImagePullFailed"
	reasonWorkspaceToolMissing   = "ToolMissing"
	reasonWorkspacePodLost       = "PodLost"
	reasonWorkspaceNameConflict  = "NameConflict"
	reasonWorkspaceExited        = "Exited"

	// workspaceRetryInterval re-checks what no watch reports: the Environment's policies appearing
	// and quota freeing up.
	workspaceRetryInterval = 5 * time.Second
)

// WorkspaceReconciler runs the Pod of each Workspace and deletes the Workspace when it expires
// (ADR-0161). The Pod is made once: its files are its only state, so a Pod that disappears makes
// the Workspace Failed.
type WorkspaceReconciler struct {
	// MaxConcurrentReconciles is the worker count (pkg/reconcileconc); 0 keeps controller-runtime's 1.
	MaxConcurrentReconciles int
	client.Client
	// APIReader confirms without the cache that a Pod is really gone. Nil uses Client.
	APIReader client.Reader
	// Now is the clock; nil uses time.Now.
	Now func() time.Time
}

type workspaceObservation struct {
	phase   paasv1beta1.WorkspacePhase
	reason  string
	message string
}

// Reconcile drives one Workspace.
func (r *WorkspaceReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	res, err := r.reconcile(ctx, req)
	if apierrors.IsConflict(err) {
		return ctrl.Result{RequeueAfter: conflictRequeueDelay}, nil
	}
	return res, err
}

func (r *WorkspaceReconciler) reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var ws paasv1beta1.Workspace
	if err := r.Get(ctx, req.NamespacedName, &ws); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !ws.DeletionTimestamp.IsZero() {
		// The Pod goes with its owner.
		return ctrl.Result{}, nil
	}
	untilExpiry := ws.Spec.ExpireTime.Sub(r.now())
	if untilExpiry <= 0 {
		return ctrl.Result{}, client.IgnoreNotFound(r.Delete(ctx, &ws))
	}
	after := func(d time.Duration) ctrl.Result { return ctrl.Result{RequeueAfter: min(d, untilExpiry)} }

	var pod corev1.Pod
	err := r.Get(ctx, req.NamespacedName, &pod)
	switch {
	case apierrors.IsNotFound(err) && ws.Status.PodUID != "":
		return after(untilExpiry), r.confirmLost(ctx, &ws)
	case apierrors.IsNotFound(err):
		retry, err := r.start(ctx, &ws)
		if retry {
			return after(workspaceRetryInterval), err
		}
		return after(untilExpiry), err
	case err != nil:
		return ctrl.Result{}, err
	case !metav1.IsControlledBy(&pod, &ws):
		return after(untilExpiry), r.setStatus(ctx, &ws, "", workspaceObservation{
			paasv1beta1.WorkspacePhaseFailed, reasonWorkspaceNameConflict, "a Pod with this name belongs to something else"})
	}
	return after(untilExpiry), r.setStatus(ctx, &ws, string(pod.UID), observeWorkspacePod(&pod))
}

func (r *WorkspaceReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// start creates the Pod once the policies that confine it are in place. retry asks for another
// look, for a reason no watch will report.
func (r *WorkspaceReconciler) start(ctx context.Context, ws *paasv1beta1.Workspace) (retry bool, err error) {
	missing, err := r.missingPolicy(ctx, ws)
	if err != nil {
		return false, err
	}
	if missing != "" {
		return true, r.setStatus(ctx, ws, "", workspaceObservation{
			paasv1beta1.WorkspacePhaseProvisioning, reasonWorkspacePolicyMissing,
			"waiting for the network policy " + missing + " of the Environment"})
	}
	if err := r.ensureAccessPolicies(ctx, ws); err != nil {
		return false, err
	}
	pod := buildWorkspacePod(ws)
	err = r.Create(ctx, pod)
	switch {
	case apierrors.IsAlreadyExists(err):
		// The cache has not caught up with an earlier create.
		return true, nil
	case apierrors.IsForbidden(err) && strings.Contains(err.Error(), "exceeded quota"):
		return true, r.setStatus(ctx, ws, "", workspaceObservation{
			paasv1beta1.WorkspacePhaseProvisioning, reasonWorkspaceQuota, err.Error()})
	case err != nil:
		return false, fmt.Errorf("create pod of workspace %s: %w", ws.Name, err)
	}
	return false, r.setStatus(ctx, ws, string(pod.UID), workspaceObservation{
		paasv1beta1.WorkspacePhaseProvisioning, reasonWorkspaceProvisioning, "starting"})
}

// missingPolicy returns the name of a policy the Workspace needs and its Namespace lacks, or "".
// The deny policies are what keeps the Pod closed; the allow policy is what an INTERNET one needs.
func (r *WorkspaceReconciler) missingPolicy(ctx context.Context, ws *paasv1beta1.Workspace) (string, error) {
	for _, name := range []string{workspaceDenyIngressPolicy, workspaceDenyEgressPolicy} {
		policy := &unstructured.Unstructured{}
		policy.SetGroupVersionKind(CiliumNetworkPolicyGVK)
		if missing, err := r.absent(ctx, ws.Namespace, name, policy); err != nil || missing {
			return name, err
		}
	}
	if ws.Spec.Network == paasv1beta1.WorkspaceNetworkInternet {
		if missing, err := r.absent(ctx, ws.Namespace, workspaceInternetPolicy, &networkingv1.NetworkPolicy{}); err != nil || missing {
			return workspaceInternetPolicy, err
		}
	}
	return "", nil
}

func (r *WorkspaceReconciler) absent(ctx context.Context, namespace, name string, obj client.Object) (bool, error) {
	err := r.reader().Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	return false, err
}

func (r *WorkspaceReconciler) reader() client.Reader {
	if r.APIReader != nil {
		return r.APIReader
	}
	return r.Client
}

// confirmLost fails a Workspace whose Pod is gone. The status can be ahead of the Pod cache, so
// the API server is asked first.
func (r *WorkspaceReconciler) confirmLost(ctx context.Context, ws *paasv1beta1.Workspace) error {
	gone, err := r.absent(ctx, ws.Namespace, ws.Name, &corev1.Pod{})
	if err != nil || !gone {
		return err
	}
	return r.setStatus(ctx, ws, "", workspaceObservation{
		paasv1beta1.WorkspacePhaseFailed, reasonWorkspacePodLost,
		"the workspace was lost with its files (node failure or eviction); create a new one"})
}

// observeWorkspacePod reads the Workspace's state off its Pod.
func observeWorkspacePod(pod *corev1.Pod) workspaceObservation {
	failed := func(reason, message string) workspaceObservation {
		return workspaceObservation{paasv1beta1.WorkspacePhaseFailed, reason, message}
	}
	waiting := func(reason, message string) workspaceObservation {
		return workspaceObservation{paasv1beta1.WorkspacePhaseProvisioning, reason, message}
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if t := cs.State.Terminated; t != nil {
			switch {
			case strings.HasPrefix(t.Message, missingCommandPrefix):
				return failed(reasonWorkspaceToolMissing, "the image cannot be used as a workspace: "+t.Message)
			case t.Reason != "" && t.Reason != "Error" && t.Reason != "Completed":
				return failed(t.Reason, t.Message)
			}
			return failed(reasonWorkspaceExited, t.Message)
		}
		if w := cs.State.Waiting; w != nil {
			switch w.Reason {
			case "ErrImagePull", "ImagePullBackOff", "InvalidImageName":
				return waiting(reasonWorkspaceImagePull, w.Message)
			case "CreateContainerError", "CreateContainerConfigError", "RunContainerError":
				return waiting(w.Reason, w.Message)
			}
		}
	}
	if pod.Status.Phase == corev1.PodFailed || pod.Status.Phase == corev1.PodSucceeded {
		if pod.Status.Reason != "" {
			return failed(pod.Status.Reason, pod.Status.Message)
		}
		return failed(reasonWorkspaceExited, pod.Status.Message)
	}
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue {
			return workspaceObservation{paasv1beta1.WorkspacePhaseReady, reasonWorkspaceReady, "ready"}
		}
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse && c.Reason != "" {
			return waiting(c.Reason, c.Message)
		}
	}
	return waiting(reasonWorkspaceProvisioning, "starting")
}

// setStatus records the observation. An empty podUID keeps the recorded one: it is the only
// memory that a Pod once existed.
func (r *WorkspaceReconciler) setStatus(ctx context.Context, ws *paasv1beta1.Workspace, podUID string, o workspaceObservation) error {
	updated := ws.DeepCopy()
	updated.Status.ObservedGeneration = ws.Generation
	updated.Status.Phase = o.phase
	if podUID != "" {
		updated.Status.PodUID = podUID
	}
	ready := metav1.ConditionFalse
	if o.phase == paasv1beta1.WorkspacePhaseReady {
		ready = metav1.ConditionTrue
	}
	apimeta.SetStatusCondition(&updated.Status.Conditions, metav1.Condition{
		Type: paasv1beta1.ConditionWorkspaceReady, Status: ready, Reason: o.reason, Message: o.message,
		ObservedGeneration: ws.Generation,
	})
	if apiequality.Semantic.DeepEqual(ws.Status, updated.Status) {
		return nil
	}
	return r.Status().Update(ctx, updated)
}

// SetupWithManager registers the reconciler for Workspace objects and their Pods.
func (r *WorkspaceReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&paasv1beta1.Workspace{}).
		Owns(&corev1.Pod{}).
		WithOptions(reconcileconc.Options(r.MaxConcurrentReconciles)).
		Complete(r)
}
