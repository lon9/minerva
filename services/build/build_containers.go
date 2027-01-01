package build

import (
	"errors"
	"fmt"
	"strings"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	corev1 "k8s.io/api/core/v1"

	"k8s.io/apimachinery/pkg/api/resource"
)

// buildpacksScript writes BP_* settings as platform env files (the lifecycle
// does not forward container env vars to buildpacks) and execs the creator.
// The trailing "app" is the image name the creator insists on even with
// -layout; the layout itself is written under layoutImagePath.
//
// buildEnv entries are copied from MINERVA_BUILD_ENV_<NAME> container env vars
// rather than spliced in, so a value can never inject shell; the name is
// constrained by the CRD to [A-Z][A-Z0-9_]*.
func buildpacksScript(runImage, appDir string, buildEnv []paasv1beta1.BuildEnvVar) string {
	var extra strings.Builder
	for _, e := range buildEnv {
		fmt.Fprintf(&extra, "printf '%%s' \"$%s%s\" > /tmp/platform/env/%s\n", buildEnvVarPrefix, e.Name, e.Name)
	}
	return `set -e
mkdir -p /tmp/platform/env
printf '%s' true > /tmp/platform/env/BP_DISABLE_PTY
` + extra.String() + `exec /cnb/lifecycle/creator -app=` + appDir + ` -layers=/tmp/layers -platform=/tmp/platform -layout -layout-dir=` + layoutDir + ` -run-image=` + canonicalRunImage(runImage) + ` app`
}

// buildEnvVarPrefix names the container env vars that carry Build.spec.buildEnv
// values into the buildpacks script.
const buildEnvVarPrefix = "MINERVA_BUILD_ENV_"

// buildEnvContainerVars returns the container env vars for buildpacksScript.
func buildEnvContainerVars(buildEnv []paasv1beta1.BuildEnvVar) []corev1.EnvVar {
	out := make([]corev1.EnvVar, 0, len(buildEnv))
	for _, e := range buildEnv {
		out = append(out, corev1.EnvVar{Name: buildEnvVarPrefix + e.Name, Value: e.Value})
	}
	return out
}

// canonicalRunImage spells Docker Hub's host the way the lifecycle does
// ("index.docker.io"): it resolves -run-image to that host before looking in
// the layout, so a "docker.io/..." run image staged verbatim is never found.
func canonicalRunImage(runImage string) string {
	if rest, ok := strings.CutPrefix(runImage, "docker.io/"); ok {
		return "index.docker.io/" + rest
	}
	return runImage
}

// runImageLayoutPath is where the creator looks for the run image inside the
// layout dir: <layout-dir>/<registry host>/<repo>/<tag>.
func runImageLayoutPath(runImage string) (string, error) {
	if runImage == "" {
		return "", errors.New("build: buildpacks run image is required")
	}
	if strings.Contains(runImage, "@") {
		return "", fmt.Errorf("build: run image %q must use a tag, digest references are not supported", runImage)
	}
	host, rest, ok := strings.Cut(canonicalRunImage(runImage), "/")
	if !ok || (!strings.ContainsAny(host, ".:") && host != "localhost") {
		return "", fmt.Errorf("build: run image %q must start with a registry host", runImage)
	}
	repo, tag, ok := strings.Cut(rest, ":")
	if !ok || repo == "" || tag == "" || strings.Contains(tag, "/") {
		return "", fmt.Errorf("build: run image %q must have a tag", runImage)
	}
	return layoutDir + "/" + host + "/" + repo + "/" + tag, nil
}

// runImageContainer stages the run image as a single-platform OCI layout so the
// creator (which has no registry access in layout mode) can find it. It holds no
// registry credentials: the run image is pulled anonymously.
func runImageContainer(prof BuildpacksProfileConfig, cfg ReconcilerConfig) corev1.Container {
	dest, _ := runImageLayoutPath(prof.RunImage) // validated by ReconcilerConfig.Validate
	return corev1.Container{
		Name:    containerRunImg,
		Image:   cfg.PushImage,
		Command: []string{"/busybox/sh", "-c"},
		// The values come from operator config validated by ReconcilerConfig.Validate.
		Args:            []string{fmt.Sprintf("mkdir -p %[1]s && crane pull --format=oci --platform=%[2]s %[3]s %[1]s", dest, runImagePlatform, prof.RunImage)},
		SecurityContext: hardened(prof.UID, prof.GID),
		Resources:       stepResources(),
		VolumeMounts:    []corev1.VolumeMount{{Name: volumeOut, MountPath: mountOut}},
	}
}

// stepIdentity is the uid/gid the clone and push steps run as. git refuses a
// repository owned by another uid ("dubious ownership"), the buildpacks read
// .git, and both builders write the image owner-only, so every step shares the
// builder's own user.
func stepIdentity(builder paasv1beta1.Builder, prof BuildpacksProfileConfig) (uid, gid int64) {
	switch builder {
	case paasv1beta1.BuilderBuildpacks:
		return prof.UID, prof.GID
	case paasv1beta1.BuilderBuildKit:
		return buildkitUID, buildkitUID
	}
	return genericUID, genericUID
}

// buildkitSecurityContext is the one deliberate deviation from the hardened
// baseline: rootless BuildKit maps subordinate uids through the setuid
// newuidmap/newgidmap helpers, which need privilege escalation and SETUID/SETGID
// (verified on a real cluster: without them "newuidmap: Could not set caps").
// It stays non-root, unprivileged and on the default seccomp profile, inside the
// mandatory gVisor sandbox. This is rejected by PSS restricted, so Build Pods
// must run in a baseline namespace (ADR-0070).
func buildkitSecurityContext() *corev1.SecurityContext {
	sc := hardened(buildkitUID, buildkitUID)
	sc.AllowPrivilegeEscalation = new(true)
	sc.Capabilities = &corev1.Capabilities{
		Drop: []corev1.Capability{"ALL"},
		Add:  []corev1.Capability{"SETUID", "SETGID"},
	}
	return sc
}

// buildkitArgs points BuildKit at the context and, when the Dockerfile has its
// own path, at that file; its name goes in as one argument, never spliced.
func buildkitArgs(loc buildLocation) []string {
	args := []string{
		"build", "--frontend", "dockerfile.v0",
		"--local", "context=" + loc.ContextDir, "--local", "dockerfile=" + loc.DockerfileDir,
	}
	if loc.DockerfileName != "" {
		args = append(args, "--opt", "filename="+loc.DockerfileName)
	}
	return append(args, "--output", "type=oci,tar=false,dest="+buildkitImagePath) // no push (ADR-0069)
}

// buildContainer returns the builder step and the path of the image it writes
// under /out (a tarball for Kaniko, an OCI layout directory for Buildpacks).
func buildContainer(builder paasv1beta1.Builder, loc buildLocation, buildEnv []paasv1beta1.BuildEnvVar, prof BuildpacksProfileConfig, cfg ReconcilerConfig) (corev1.Container, string, error) {
	mounts := []corev1.VolumeMount{
		{Name: volumeWorkspace, MountPath: mountWorkspace},
		{Name: volumeOut, MountPath: mountOut},
	}
	switch builder {
	case paasv1beta1.BuilderBuildKit:
		return corev1.Container{
			Name:    containerBuild,
			Image:   cfg.BuildKitImage,
			Command: []string{"buildctl-daemonless.sh"},
			Args:    buildkitArgs(loc),
			Env: []corev1.EnvVar{
				// The gVisor Pod is the process sandbox; buildkitd's own needs a mount namespace.
				{Name: "BUILDKITD_FLAGS", Value: "--oci-worker-no-process-sandbox"},
				{Name: "XDG_RUNTIME_DIR", Value: mountBuildkitRun},
			},
			SecurityContext: buildkitSecurityContext(),
			Resources:       buildResources(cfg),
			VolumeMounts: append(mounts,
				corev1.VolumeMount{Name: volumeBuildkitState, MountPath: mountBuildkitState},
				corev1.VolumeMount{Name: volumeBuildkitRun, MountPath: mountBuildkitRun}),
		}, buildkitImagePath, nil
	case paasv1beta1.BuilderBuildpacks:
		return corev1.Container{
			Name:    containerBuild,
			Image:   prof.Image,
			Command: []string{"/bin/sh", "-c"},
			Args:    []string{buildpacksScript(prof.RunImage, loc.ContextDir, buildEnv)},
			Env: append([]corev1.EnvVar{
				{Name: "CNB_PLATFORM_API", Value: cnbPlatformAPI},
				{Name: "CNB_EXPERIMENTAL_MODE", Value: "warn"},
			}, buildEnvContainerVars(buildEnv)...),
			SecurityContext: hardened(prof.UID, prof.GID),
			Resources:       buildResources(cfg),
			VolumeMounts:    mounts,
		}, layoutImagePath, nil
	default:
		return corev1.Container{}, "", fmt.Errorf("%w: builder %q", ErrUnsupportedSource, builder)
	}
}

func pushContainer(b *paasv1beta1.Build, imagePath string, prof BuildpacksProfileConfig, cfg ReconcilerConfig) corev1.Container {
	pushUID, pushGID := stepIdentity(b.Spec.Builder, prof)
	dest := fmt.Sprintf("%s/%s/%s:%s", cfg.RegistryHost, b.Labels[paasv1beta1.LabelProjectID], b.Spec.Destination.Repository, pushTag(b.Name))
	// crane prints "<repo>@<digest>"; it is the termination message the
	// reconciler reads back as Build.status.imageRef.
	craneFlags := ""
	if cfg.RegistryPlainHTTP {
		craneFlags = "--insecure "
	}
	script := `crane push ` + craneFlags + `"$0" "$1" > /dev/termination-log`
	mounts := []corev1.VolumeMount{{Name: volumeOut, MountPath: mountOut, ReadOnly: true}}
	var env []corev1.EnvVar
	if cfg.PushCredentials {
		// Registry credentials are mounted here (and only here); the
		// controller creates the Secret after the build steps finish, so wait
		// for it (the Pod's deadline bounds the wait).
		script = `until [ -s "$DOCKER_CONFIG/` + dockerConfigFile + `" ]; do sleep 2; done; ` + script
		env = []corev1.EnvVar{{Name: "DOCKER_CONFIG", Value: mountRegistryCredentials}}
		mounts = append(mounts, corev1.VolumeMount{Name: volumeRegistryCredentials, MountPath: mountRegistryCredentials, ReadOnly: true})
	}
	return corev1.Container{
		Name:                   containerPush,
		Image:                  cfg.PushImage,
		Command:                []string{"/busybox/sh", "-c", script},
		Args:                   []string{imagePath, dest},
		Env:                    env,
		TerminationMessagePath: "/dev/termination-log",
		SecurityContext:        hardened(pushUID, pushGID),
		Resources:              stepResources(),
		VolumeMounts:           mounts,
	}
}

func hardened(uid, gid int64) *corev1.SecurityContext {
	return &corev1.SecurityContext{
		RunAsUser:                &uid,
		RunAsGroup:               &gid,
		RunAsNonRoot:             new(true),
		AllowPrivilegeEscalation: new(false),
		Privileged:               new(false),
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
	}
}

// buildResources are the build step's requests/limits: the configured override
// when present, otherwise ADR-0083's defaults.
func buildResources(cfg ReconcilerConfig) corev1.ResourceRequirements {
	if len(cfg.BuildRequests) > 0 || len(cfg.BuildLimits) > 0 {
		return corev1.ResourceRequirements{Requests: cfg.BuildRequests.DeepCopy(), Limits: cfg.BuildLimits.DeepCopy()}
	}
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m"), corev1.ResourceMemory: resource.MustParse("1Gi")},
		Limits: corev1.ResourceList{
			corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourceMemory: resource.MustParse("4Gi"),
			corev1.ResourceEphemeralStorage: resource.MustParse("10Gi"),
		},
	}
}

// stepResources bound the clone and push steps, which do no compilation.
func stepResources() corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("50m"), corev1.ResourceMemory: resource.MustParse("64Mi")},
		Limits: corev1.ResourceList{
			corev1.ResourceCPU: resource.MustParse("500m"), corev1.ResourceMemory: resource.MustParse("512Mi"),
			corev1.ResourceEphemeralStorage: resource.MustParse("10Gi"),
		},
	}
}
