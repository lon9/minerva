package build

import (
	"context"
	"encoding/json"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	volumeRegistryCredentials = "registry-credentials"
	// mountRegistryCredentials is the push container's DOCKER_CONFIG directory.
	mountRegistryCredentials = "/registry-auth"
	dockerConfigFile         = "config.json"
)

// AnnotationPushCredentialsIssued is set on a build Pod after its push Secret
// exists. The update is the point: the kubelet shows a Secret created after the
// Pod started only at its next periodic sync (a median of 29s on Kind), and an
// updated Pod is synced at once (2.7s).
const AnnotationPushCredentialsIssued = "paas.dev/push-credentials-issued"

// PushTokenIssuer obtains a registry token that can only push to one
// repository (ADR-0069). The token endpoint's short lifetime is why the
// reconciler asks for it only once the build steps are done.
type PushTokenIssuer interface {
	IssuePushToken(ctx context.Context, projectID, repository string) (string, error)
}

// PushCredentialsSecretName is the Secret holding a Build's push credential.
func PushCredentialsSecretName(buildName string) string { return buildName + "-push" }

// buildStepsSucceeded reports whether every init container (clone and build)
// has exited 0. Until then tenant code may still be running in the Pod, so no
// credential may exist.
func buildStepsSucceeded(pod *corev1.Pod) bool {
	if len(pod.Status.InitContainerStatuses) != len(pod.Spec.InitContainers) {
		return false
	}
	for _, cs := range pod.Status.InitContainerStatuses {
		if t := cs.State.Terminated; t == nil || t.ExitCode != 0 {
			return false
		}
	}
	return true
}

// ensurePushCredentials creates the Build's push Secret once the build steps
// finished, then updates the Pod so the kubelet mounts it at once. The Pod
// mounts it optionally into the push container only, which waits for it to
// appear. It is a no-op when no issuer is configured.
func (r *BuildReconciler) ensurePushCredentials(ctx context.Context, b *paasv1beta1.Build, pod *corev1.Pod) error {
	if r.PushTokens == nil || !buildStepsSucceeded(pod) {
		return nil
	}
	key := client.ObjectKey{Namespace: b.Namespace, Name: PushCredentialsSecretName(b.Name)}
	// Read around the cache: it would start a cluster-wide Secret informer in
	// the controller, and a stale miss right after Create would issue twice.
	var existing corev1.Secret
	err := r.secretReader().Get(ctx, key, &existing)
	switch {
	case err == nil:
		if !metav1.IsControlledBy(&existing, b) {
			return fmt.Errorf("push secret %s exists but is not owned by this build", key)
		}
		return r.announcePushSecret(ctx, pod)
	case !apierrors.IsNotFound(err):
		return fmt.Errorf("get push secret: %w", err)
	}
	token, err := r.PushTokens.IssuePushToken(ctx, b.Labels[paasv1beta1.LabelProjectID], b.Spec.Destination.Repository)
	if err != nil {
		return fmt.Errorf("issue push token: %w", err)
	}
	config, err := dockerConfigJSON(r.Config.RegistryHost, token)
	if err != nil {
		return err
	}
	secret := &corev1.Secret{
		Name: key.Name, Namespace: key.Namespace,
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{dockerConfigFile: config},
	}
	if err := controllerutil.SetControllerReference(b, secret, r.Scheme); err != nil {
		return fmt.Errorf("own push secret: %w", err)
	}
	if err := r.Create(ctx, secret); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create push secret: %w", err)
	}
	return r.announcePushSecret(ctx, pod)
}

// announcePushSecret annotates pod once (see AnnotationPushCredentialsIssued).
// A Pod that is already gone has nothing left to mount.
func (r *BuildReconciler) announcePushSecret(ctx context.Context, pod *corev1.Pod) error {
	if _, ok := pod.Annotations[AnnotationPushCredentialsIssued]; ok {
		return nil
	}
	updated := pod.DeepCopy()
	if updated.Annotations == nil {
		updated.Annotations = map[string]string{}
	}
	updated.Annotations[AnnotationPushCredentialsIssued] = "true"
	if err := r.Patch(ctx, updated, client.MergeFrom(pod)); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("annotate build pod: %w", err)
	}
	return nil
}

// dockerConfigJSON is a Docker config.json carrying a registry bearer token.
func dockerConfigJSON(registryHost, token string) ([]byte, error) {
	type entry struct {
		RegistryToken string `json:"registrytoken"`
	}
	out, err := json.Marshal(map[string]map[string]entry{"auths": {registryHost: {RegistryToken: token}}})
	if err != nil {
		return nil, fmt.Errorf("encode docker config: %w", err)
	}
	return out, nil
}

func (r *BuildReconciler) secretReader() client.Reader {
	if r.APIReader != nil {
		return r.APIReader
	}
	return r.Client
}

// podConfig is Config plus whether the Pod should wait for a push credential,
// which only exists when an issuer is configured.
func (r *BuildReconciler) podConfig() ReconcilerConfig {
	cfg := r.Config
	cfg.PushCredentials = r.PushTokens != nil
	return cfg
}

// dropStalePushSecret removes this Build's own push Secret before its Pod is
// (re)created: a Pod recreated after a drain would otherwise find an expired
// token and push with it. A Secret the Build does not own is left alone.
func (r *BuildReconciler) dropStalePushSecret(ctx context.Context, b *paasv1beta1.Build) error {
	if r.PushTokens == nil {
		return nil
	}
	var secret corev1.Secret
	key := client.ObjectKey{Namespace: b.Namespace, Name: PushCredentialsSecretName(b.Name)}
	err := r.secretReader().Get(ctx, key, &secret)
	switch {
	case apierrors.IsNotFound(err):
		return nil
	case err != nil:
		return fmt.Errorf("get stale push secret: %w", err)
	case !metav1.IsControlledBy(&secret, b):
		return nil
	}
	if err := r.Delete(ctx, &secret); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete stale push secret: %w", err)
	}
	return nil
}
