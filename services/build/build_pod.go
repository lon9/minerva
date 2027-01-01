package build

import (
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/clusterarch"
)

const (
	// LabelBuildID labels a Build Pod with the Build that owns it.
	LabelBuildID = paasv1beta1.LabelBuildID

	// runtimeClassGVisor is mandatory with no fallback (ADR-0070): a cluster
	// without it rejects the Pod at admission instead of building unsandboxed.
	runtimeClassGVisor = "gvisor"

	// defaultTimeout and defaultMaxTimeout are ADR-0083's build time limits when
	// the configuration leaves them unset.
	defaultTimeout    = 30 * time.Minute
	defaultMaxTimeout = 60 * time.Minute

	containerClone     = "clone"
	terminationLogPath = "/dev/termination-log"
	containerBuild     = "build"
	containerPush      = "push"

	volumeGitCredentials = "git-credentials"
	// mountGitCredentials is where the clone container (and only it) sees a
	// GitCredential's Secret (ADR-0084).
	mountGitCredentials = "/git-credentials"

	// An ssh clone replaces /etc/passwd with the Pod's own annotation: ssh
	// refuses to run for a uid the file does not name, and the git image does
	// not know the step's uid.
	annotationClonePasswd = "paas.dev/clone-passwd"
	volumeClonePasswd     = "clone-passwd"
	clonePasswdFile       = "passwd"
	mountClonePasswd      = "/etc/passwd"

	volumeWorkspace = "workspace"
	volumeOut       = "out"
	mountWorkspace  = "/workspace"
	mountOut        = "/out"
	sourceDir       = mountWorkspace + "/src"
	// BuildKit writes an OCI layout directory (tar=false), which crane pushes as-is.
	buildkitImagePath = mountOut + "/image"

	// buildkitd keeps its state under the user's home and its socket under
	// XDG_RUNTIME_DIR; both need to be writable on a read-only-friendly Pod.
	volumeBuildkitState = "buildkit-state"
	volumeBuildkitRun   = "buildkit-run"
	mountBuildkitState  = "/home/user/.local/share/buildkit"
	mountBuildkitRun    = "/tmp/run"

	// buildkitUID is the non-root user of the moby/buildkit:rootless image. Every
	// step shares it so the pushed image stays readable, as with Buildpacks.
	buildkitUID int64 = 1000
	layoutDir         = mountOut + "/image"
	// The creator writes the app image to <layout-dir>/<host>/<repo>/<tag> for the
	// image name "app" (real-cluster finding); the push container reads this.
	layoutImagePath = layoutDir + "/index.docker.io/library/app/latest"
	containerRunImg = "run-image"
	// runImagePlatform is the single platform pulled for the run image: the
	// creator rejects a multi-arch index. It is fixed because Buildpacks runs
	// on amd64 clusters only (ADR-0144).
	runImagePlatform = "linux/amd64"

	// Paketo builders run the CNB lifecycle as uid 1001/gid 1000; lifecycle refuses
	// to start under any other uid (spike item 2).
	cnbUID int64 = 1001
	cnbGID int64 = 1000
	// genericUID is the non-root identity for clone and push when no builder
	// dictates one.
	genericUID int64 = 65532

	// cnbPlatformAPI is required by the creator and must be >= 0.12 for -layout
	// (experimental until the lifecycle stabilises it, hence CNB_EXPERIMENTAL_MODE).
	cnbPlatformAPI = "0.13"
)

// ErrUnsupportedSource means the Build cannot be turned into a Build Pod yet:
// image sources need no Pod, tarball needs source uploads configured (ADR-0164),
// ssh needs host key pinning (ADR-0084).
var ErrUnsupportedSource = errors.New("build: source is not supported by build pods")

// PodOption customises NewPod.
type PodOption func(*podOptions)

type podOptions struct {
	gitCredentialSecret string
	gitCredentialType   paasv1beta1.GitCredentialType
	sourceSecret        string
}

// WithGitCredential makes the clone step authenticate with the credential
// whose values the Secret holds. The Secret is mounted into the clone container
// only (ADR-0084), so neither the build nor the push step can read it.
func WithGitCredential(secretName string, credentialType paasv1beta1.GitCredentialType) PodOption {
	return func(o *podOptions) {
		o.gitCredentialSecret = secretName
		o.gitCredentialType = credentialType
	}
}

// GitCredentialSecretName is the Secret holding a copy of a Build's Git credential.
func GitCredentialSecretName(buildName string) string { return buildName + "-git" }

// NewPod builds the sandboxed Build Pod for a git-sourced Build (ADR-0069/0070):
// init containers clone the source and run the builder (no registry credentials,
// no push), then the main "push" container uploads the image from a read-only mount.
func NewPod(b *paasv1beta1.Build, cfg ReconcilerConfig, opts ...PodOption) (*corev1.Pod, error) {
	var o podOptions
	for _, opt := range opts {
		opt(&o)
	}
	files, err := checkPodSource(b, o)
	if err != nil {
		return nil, err
	}

	prof, err := buildpacksProfileFor(b, cfg)
	if err != nil {
		return nil, err
	}
	buildStep, imagePath, err := buildContainer(b.Spec.Builder, sourceLocation(b.Spec.Source), b.Spec.BuildEnv, prof, cfg)
	if err != nil {
		return nil, err
	}
	timeout := buildDeadlineSeconds(b, cfg)
	labels := map[string]string{
		LabelBuildID:                   b.Name,
		paasv1beta1.LabelProjectID:     b.Labels[paasv1beta1.LabelProjectID],
		paasv1beta1.LabelEnvironmentID: b.Labels[paasv1beta1.LabelEnvironmentID],
	}
	uid, fsGroup := stepIdentity(b.Spec.Builder, prof)
	pod := &corev1.Pod{
		Name: b.Name, Namespace: b.Namespace, Labels: labels,
		Spec: corev1.PodSpec{
			RuntimeClassName:             new(runtimeClassGVisor),
			RestartPolicy:                corev1.RestartPolicyNever,
			ActiveDeadlineSeconds:        &timeout,
			AutomountServiceAccountToken: new(false),
			SecurityContext:              &corev1.PodSecurityContext{FSGroup: &fsGroup},
			Volumes:                      withInlineVolume(podVolumes(b.Name, b.Spec.Builder, cfg.PushCredentials, o.gitCredentialSecret), b, files),
			InitContainers:               initContainers(sourceStep(b, files, prof, cfg, o), b.Spec.Builder, prof, buildStep, cfg),
			Containers:                   []corev1.Container{pushContainer(b, imagePath, prof, cfg)},
		},
	}
	if needsClonePasswd(b, o) {
		addClonePasswd(pod, uid, fsGroup)
	}
	return pod, nil
}

// needsClonePasswd reports whether the source step runs ssh.
func needsClonePasswd(b *paasv1beta1.Build, o podOptions) bool {
	return b.Spec.Source.Type == paasv1beta1.BuildSourceGit && o.gitCredentialType == paasv1beta1.GitCredentialSSHKey
}

// addClonePasswd gives the pod the volume cloneContainer mounts at /etc/passwd.
// The downward API serves it from an annotation, so no extra object is needed.
func addClonePasswd(pod *corev1.Pod, uid, gid int64) {
	pod.Annotations = map[string]string{annotationClonePasswd: fmt.Sprintf(
		"root:x:0:0:root:/root:/bin/sh\nbuild:x:%d:%d:build:%s:/sbin/nologin\n", uid, gid, mountWorkspace)}
	pod.Spec.Volumes = append(pod.Spec.Volumes, corev1.Volume{Name: volumeClonePasswd, VolumeSource: corev1.VolumeSource{
		DownwardAPI: &corev1.DownwardAPIVolumeSource{Items: []corev1.DownwardAPIVolumeFile{{
			Path:     clonePasswdFile,
			FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.annotations['" + annotationClonePasswd + "']"},
		}}},
	}})
}

// buildpacksProfileFor resolves the Buildpacks builder of a Build. A profile
// the operator has not configured is refused rather than falling back to the
// default builder, which would build with the wrong lifecycle user and buildpacks.
func buildpacksProfileFor(b *paasv1beta1.Build, cfg ReconcilerConfig) (BuildpacksProfileConfig, error) {
	if b.Spec.Builder == paasv1beta1.BuilderBuildpacks && !clusterarch.SupportsBuildpacks(cfg.Arch) {
		return BuildpacksProfileConfig{}, fmt.Errorf("%w: buildpacks is not available on an %s cluster; use the buildkit builder or a prebuilt image", ErrUnsupportedSource, cfg.Arch)
	}
	prof, ok := cfg.buildpacksProfile(b.Spec.BuildpacksProfile)
	if !ok {
		return BuildpacksProfileConfig{}, fmt.Errorf("%w: buildpacks profile %q is not configured", ErrUnsupportedSource, b.Spec.BuildpacksProfile)
	}
	return prof, nil
}

// checkPodSource refuses a source the Pod cannot build and returns the files of
// an inline source (nil for git).
func checkPodSource(b *paasv1beta1.Build, o podOptions) ([]paasv1beta1.InlineFile, error) {
	switch b.Spec.Source.Type {
	case paasv1beta1.BuildSourceGit:
		if b.Spec.Source.Git == nil {
			return nil, fmt.Errorf("%w: git source without a git block", ErrUnsupportedSource)
		}
		if err := checkDockerfileBuilder(b.Spec.Source, b.Spec.Builder); err != nil {
			return nil, err
		}
		return nil, validateGitSource(b.Spec.Source.Git, o.gitCredentialType)
	case paasv1beta1.BuildSourceInline:
		return inlineSourceFiles(b)
	case paasv1beta1.BuildSourceTarball:
		if o.sourceSecret == "" {
			return nil, fmt.Errorf("%w: source uploads are not configured on this cluster", ErrUnsupportedSource)
		}
		if _, err := sourceSHA(b.Spec.Source.TarballObjectRef); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnsupportedSource, err)
		}
		return nil, nil
	}
	return nil, fmt.Errorf("%w: type %q", ErrUnsupportedSource, b.Spec.Source.Type)
}

// sourceStep is the first init step: clone for git, materialize for inline.
func sourceStep(b *paasv1beta1.Build, files []paasv1beta1.InlineFile, prof BuildpacksProfileConfig, cfg ReconcilerConfig, o podOptions) corev1.Container {
	if b.Spec.Source.Type == paasv1beta1.BuildSourceInline {
		return materializeContainer(files, b.Spec.Builder, prof, cfg)
	}
	if b.Spec.Source.Type == paasv1beta1.BuildSourceTarball {
		// checkPodSource has accepted the reference.
		sum, _ := sourceSHA(b.Spec.Source.TarballObjectRef)
		return fetchContainer(sum, o.sourceSecret, b.Spec.Builder, prof, cfg)
	}
	return cloneContainer(b.Spec.Source.Git, b.Spec.Builder, prof, cfg, o)
}

func withInlineVolume(volumes []corev1.Volume, b *paasv1beta1.Build, files []paasv1beta1.InlineFile) []corev1.Volume {
	if b.Spec.Source.Type != paasv1beta1.BuildSourceInline {
		return volumes
	}
	return append(volumes, inlineSourceVolume(b.Name, files))
}

// initContainers orders the steps that run before push: the source step (clone
// or materialize), then (Buildpacks only) staging of the run image, then the
// build itself.
func initContainers(source corev1.Container, builder paasv1beta1.Builder, prof BuildpacksProfileConfig, buildStep corev1.Container, cfg ReconcilerConfig) []corev1.Container {
	steps := []corev1.Container{source}
	if builder == paasv1beta1.BuilderBuildpacks {
		steps = append(steps, runImageContainer(prof, cfg))
	}
	return append(steps, buildStep)
}

// podVolumes are the emptyDirs every Build Pod shares, plus the dirs rootless
// BuildKit needs to be writable.
func podVolumes(buildName string, builder paasv1beta1.Builder, pushCredentials bool, gitCredentialSecret string) []corev1.Volume {
	volumes := []corev1.Volume{
		{Name: volumeWorkspace, VolumeSource: emptyDir()},
		{Name: volumeOut, VolumeSource: emptyDir()},
	}
	if gitCredentialSecret != "" {
		// Group-readable through the Pod's fsGroup; the clone script copies an ssh
		// key to a private file, because ssh refuses a key others can read.
		volumes = append(volumes, corev1.Volume{Name: volumeGitCredentials, Secret: &corev1.SecretVolumeSource{
			SecretName: gitCredentialSecret, DefaultMode: new(int32(0o440)),
		}})
	}
	if pushCredentials {
		volumes = append(volumes, corev1.Volume{Name: volumeRegistryCredentials, Secret: &corev1.SecretVolumeSource{
			SecretName: PushCredentialsSecretName(buildName),
			// The Secret only exists once the build steps are done.
			Optional: new(true),
		}})
	}
	if builder == paasv1beta1.BuilderBuildKit {
		volumes = append(volumes,
			corev1.Volume{Name: volumeBuildkitState, VolumeSource: emptyDir()},
			corev1.Volume{Name: volumeBuildkitRun, VolumeSource: emptyDir()})
	}
	return volumes
}

func emptyDir() corev1.VolumeSource {
	return corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}
}

// buildDeadlineSeconds is the Pod's activeDeadlineSeconds: the Build's own
// request or the configured default, never above the configured maximum (the
// admin service checks the same bound, this keeps a hand-made Build in line).
func buildDeadlineSeconds(b *paasv1beta1.Build, cfg ReconcilerConfig) int64 {
	def, max := cfg.timeouts()
	timeout := def
	if b.Spec.TimeoutSeconds > 0 {
		timeout = time.Duration(b.Spec.TimeoutSeconds) * time.Second
	}
	return int64(min(timeout, max) / time.Second)
}
