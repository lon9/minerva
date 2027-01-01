package build

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	containerFetch = "fetch"
	sourceURLEnv   = "SOURCE_URL"
	secretKeyURL   = "url"
	secretKeyHost  = "host"
)

// SourceURLSecretName is the Secret holding the URL a Build's upload is fetched by.
func SourceURLSecretName(buildName string) string { return buildName + "-source" }

// sourceDownloader is the part of SourceStore the reconciler needs.
type sourceDownloader interface {
	DownloadURL(ctx context.Context, projectID, ref string) (PresignedURL, error)
}

// WithSourceSecret names the Secret the fetch step of an uploaded source reads its URL from.
func WithSourceSecret(secretName string) PodOption {
	return func(o *podOptions) { o.sourceSecret = secretName }
}

// fetchScript downloads an uploaded source and unpacks it. The upload URL may have been seen by
// others, so the content is checked against the hash in the Build's reference before use. Values
// arrive as positional arguments or environment variables, never spliced into the script; busybox grep must read the whole
// listing (no -q), or tar dies of SIGPIPE and pipefail hides a match.
const fetchScript = `set -euo pipefail
dst=$1; sum=$2; max=$3; unpacked=$4
host=${SOURCE_HOST:-}
archive=$(dirname -- "$dst")/source.tar.gz
fail() { echo "$1" >&2; exit 1; }
set --
if [ -n "$host" ]; then set -- --header "Host: $host"; fi
wget -q -T 60 "$@" -O - "$SOURCE_URL" | head -c "$((max + 1))" > "$archive" ||
  fail "could not download the uploaded source: was it uploaded, and within the last day?"
echo "$sum  $archive" | sha256sum -c - >/dev/null 2>&1 || fail "the upload does not match the sha256 declared for it"
[ "$( (gzip -dc "$archive" || true) | head -c "$((unpacked + 1))" | wc -c)" -le "$unpacked" ] ||
  fail "the upload unpacks to more than $unpacked bytes"
if tar -tzf "$archive" | grep -E '^/|(^|/)\.\.(/|$)' >/dev/null; then
  fail "the upload has entries outside the source directory"
fi
mkdir -p -- "$dst"
tar -xzf "$archive" -o -C "$dst"
rm -- "$archive"
`

// fetchContainer replaces the clone step of an uploaded source. It runs as the builder's own user,
// like clone, because the build step reads the files. The URL and the host come from the Secret.
func fetchContainer(sum, secretName string, builder paasv1beta1.Builder, prof BuildpacksProfileConfig, cfg ReconcilerConfig) corev1.Container {
	uid, gid := stepIdentity(builder, prof)
	fromSecret := func(name, key string) corev1.EnvVar {
		return corev1.EnvVar{Name: name, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
			LocalObjectReference: corev1.LocalObjectReference{Name: secretName}, Key: key,
		}}}
	}
	return corev1.Container{
		Name:            containerFetch,
		Image:           cfg.GitImage,
		Command:         []string{"/bin/sh", "-c", fetchScript, containerFetch},
		Args:            []string{sourceDir, sum, strconv.Itoa(MaxSourceBytes), strconv.Itoa(MaxSourceUnpackedBytes)},
		Env:             []corev1.EnvVar{fromSecret(sourceURLEnv, secretKeyURL), fromSecret("SOURCE_HOST", secretKeyHost)},
		SecurityContext: hardened(uid, gid),
		Resources:       stepResources(),
		VolumeMounts:    []corev1.VolumeMount{{Name: volumeWorkspace, MountPath: mountWorkspace}},
	}
}

// fetchTarget splits a presigned URL into what the Pod requests and the Host it was signed for.
// Without fetchURL the Pod requests the URL as it is.
func fetchTarget(presigned, fetchURL string) (target, host string, err error) {
	if fetchURL == "" {
		return presigned, "", nil
	}
	signed, err := url.Parse(presigned)
	if err != nil {
		return "", "", fmt.Errorf("parse source URL: %w", err)
	}
	return strings.TrimSuffix(fetchURL, "/") + signed.RequestURI(), signed.Host, nil
}

// ensureSourceURLSecret presigns the Build's upload, under the Build's own Project, and keeps the
// URL in a Secret owned by the Build.
func (r *BuildReconciler) ensureSourceURLSecret(ctx context.Context, b *paasv1beta1.Build) error {
	presigned, err := r.Sources.DownloadURL(ctx, b.Labels[paasv1beta1.LabelProjectID], b.Spec.Source.TarballObjectRef)
	if err != nil {
		return fmt.Errorf("presign source download: %w", err)
	}
	target, host, err := fetchTarget(presigned.URL, r.SourceFetchURL)
	if err != nil {
		return err
	}
	data := map[string][]byte{secretKeyURL: []byte(target), secretKeyHost: []byte(host)}
	key := client.ObjectKey{Namespace: b.Namespace, Name: SourceURLSecretName(b.Name)}
	var existing corev1.Secret
	err = r.secretReader().Get(ctx, key, &existing)
	switch {
	case err == nil:
		if !metav1.IsControlledBy(&existing, b) {
			return fmt.Errorf("source URL secret %s exists but is not owned by this build", key)
		}
		updated := existing.DeepCopy()
		updated.Data = data
		if err := r.Update(ctx, updated); err != nil {
			return fmt.Errorf("refresh source URL secret: %w", err)
		}
		return nil
	case !apierrors.IsNotFound(err):
		return fmt.Errorf("get source URL secret: %w", err)
	}
	secret := &corev1.Secret{Name: key.Name, Namespace: key.Namespace, Data: data}
	if err := controllerutil.SetControllerReference(b, secret, r.Scheme); err != nil {
		return fmt.Errorf("own source URL secret: %w", err)
	}
	if err := r.Create(ctx, secret); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create source URL secret: %w", err)
	}
	return nil
}

// dropSourceURLSecret deletes the URL once the fetch step has exited.
func (r *BuildReconciler) dropSourceURLSecret(ctx context.Context, b *paasv1beta1.Build, pod *corev1.Pod) error {
	if b.Spec.Source.Type != paasv1beta1.BuildSourceTarball || !initStepFinished(pod, containerFetch) {
		return nil
	}
	secret := &corev1.Secret{Name: SourceURLSecretName(b.Name), Namespace: b.Namespace}
	if err := r.Delete(ctx, secret); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete source URL secret: %w", err)
	}
	return nil
}
