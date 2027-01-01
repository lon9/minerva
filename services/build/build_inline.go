package build

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

const (
	containerMaterialize = "materialize"
	volumeInlineSource   = "inline-source"
	mountInlineSource    = "/inline-source"
)

// InlineSourceConfigMapName is the ConfigMap holding a copy of an inline
// source's files while the Build Pod materializes them (ADR-0114).
func InlineSourceConfigMapName(buildName string) string { return buildName + "-src" }

// inlineFileKey is the ConfigMap key of the i-th file. A key cannot contain
// '/', so the real path travels in the volume's items instead.
func inlineFileKey(i int) string { return "f" + strconv.Itoa(i) }

// materializeScript writes the files of an inline source into the workspace.
// The mount, the target and every path arrive as positional arguments, never
// spliced into the script. The ConfigMap volume exposes symlinks, hence cp -L,
// and only the listed files are copied, not the volume's own ..data entries.
const materializeScript = `set -eu
src=$1; dst=$2; shift 2
for p in "$@"; do
  mkdir -p -- "$dst/$(dirname -- "$p")"
  cp -L -- "$src/$p" "$dst/$p"
done
`

// inlineSourceFiles returns the files of an inline Build, or an error when a
// Build written some other way has none.
func inlineSourceFiles(b *paasv1beta1.Build) ([]paasv1beta1.InlineFile, error) {
	if b.Spec.Source.Inline == nil || len(b.Spec.Source.Inline.Files) == 0 {
		return nil, errors.New("build: inline source has no files")
	}
	return b.Spec.Source.Inline.Files, nil
}

// materializeContainer replaces the clone step of an inline Build. It runs as
// the builder's own user, like clone, because the build step reads the files.
func materializeContainer(files []paasv1beta1.InlineFile, builder paasv1beta1.Builder, prof BuildpacksProfileConfig, cfg ReconcilerConfig) corev1.Container {
	uid, gid := stepIdentity(builder, prof)
	args := make([]string, 0, len(files)+2)
	args = append(args, mountInlineSource, sourceDir)
	for _, f := range files {
		args = append(args, f.Path)
	}
	return corev1.Container{
		Name:            containerMaterialize,
		Image:           cfg.GitImage,
		Command:         []string{"/bin/sh", "-c", materializeScript, containerMaterialize},
		Args:            args,
		SecurityContext: hardened(uid, gid),
		Resources:       stepResources(),
		VolumeMounts: []corev1.VolumeMount{
			{Name: volumeWorkspace, MountPath: mountWorkspace},
			{Name: volumeInlineSource, MountPath: mountInlineSource, ReadOnly: true},
		},
	}
}

// inlineSourceVolume maps each ConfigMap key back to the file's path.
func inlineSourceVolume(buildName string, files []paasv1beta1.InlineFile) corev1.Volume {
	items := make([]corev1.KeyToPath, 0, len(files))
	for i, f := range files {
		items = append(items, corev1.KeyToPath{Key: inlineFileKey(i), Path: f.Path})
	}
	return corev1.Volume{Name: volumeInlineSource, ConfigMap: &corev1.ConfigMapVolumeSource{
		Name:        InlineSourceConfigMapName(buildName),
		Items:       items,
		DefaultMode: new(int32(0o444)),
	}}
}

// ensureInlineSourceConfigMap copies the inline files into a ConfigMap owned by
// the Build, so it disappears with the Build. A ConfigMap of that name the
// Build does not own is never reused: the Pod would build someone else's files.
func (r *BuildReconciler) ensureInlineSourceConfigMap(ctx context.Context, b *paasv1beta1.Build) error {
	files, err := inlineSourceFiles(b)
	if err != nil {
		return err
	}
	key := client.ObjectKey{Namespace: b.Namespace, Name: InlineSourceConfigMapName(b.Name)}
	var existing corev1.ConfigMap
	// A direct read: a cached Get would start a cluster-wide ConfigMap informer.
	err = r.secretReader().Get(ctx, key, &existing)
	switch {
	case err == nil:
		if !metav1.IsControlledBy(&existing, b) {
			return fmt.Errorf("inline source configmap %s exists but is not owned by this build", key)
		}
		return nil
	case !apierrors.IsNotFound(err):
		return fmt.Errorf("get inline source configmap: %w", err)
	}
	data := make(map[string]string, len(files))
	for i, f := range files {
		data[inlineFileKey(i)] = f.Content
	}
	cm := &corev1.ConfigMap{Name: key.Name, Namespace: key.Namespace, Data: data}
	if err := controllerutil.SetControllerReference(b, cm, r.Scheme); err != nil {
		return fmt.Errorf("own inline source configmap: %w", err)
	}
	if err := r.Create(ctx, cm); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create inline source configmap: %w", err)
	}
	return nil
}

// dropInlineSourceConfigMap deletes the copy once the materialize step has
// exited (or the Pod is over), so the source does not stay in the Namespace as
// long as the Build is retained.
func (r *BuildReconciler) dropInlineSourceConfigMap(ctx context.Context, b *paasv1beta1.Build, pod *corev1.Pod) error {
	if b.Spec.Source.Type != paasv1beta1.BuildSourceInline || !initStepFinished(pod, containerMaterialize) {
		return nil
	}
	cm := &corev1.ConfigMap{Name: InlineSourceConfigMapName(b.Name), Namespace: b.Namespace}
	if err := r.Delete(ctx, cm); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete inline source configmap: %w", err)
	}
	return nil
}
