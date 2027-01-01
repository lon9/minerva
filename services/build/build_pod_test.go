package build_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

const testBuildName = "build-aaaaaaaaaa"

func reconcilerConfig() build.ReconcilerConfig {
	return build.ReconcilerConfig{
		RegistryHost:    "registry.example.test",
		BuildKitImage:   "moby/buildkit:v0.35.2-rootless",
		BuildpacksImage: "paketobuildpacks/builder-jammy-base:latest",
		GitImage:        "alpine/git:v2.56.1",
		PushImage:       "gcr.io/go-containerregistry/crane:debug",

		BuildpacksRunImage: "index.docker.io/paketobuildpacks/run-jammy-base:latest",
	}
}

func gitBuild(builder paasv1beta1.Builder) *paasv1beta1.Build {
	return &paasv1beta1.Build{
		Name: testBuildName, Namespace: testNS,
		Labels: map[string]string{paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: testEnvID},
		Spec: paasv1beta1.BuildSpec{
			Destination: paasv1beta1.BuildDestination{Repository: "web"},
			Source: paasv1beta1.BuildSource{
				Type: paasv1beta1.BuildSourceGit,
				Git:  &paasv1beta1.GitSource{URL: "https://git.example.test/acme/web.git", Ref: "main"},
			},
			Builder: builder,
		},
	}
}

func containerByName(t *testing.T, cs []corev1.Container, name string) corev1.Container {
	t.Helper()
	for _, c := range cs {
		if c.Name == name {
			return c
		}
	}
	require.FailNow(t, "container not found", name)
	return corev1.Container{}
}

func TestConfigValidate_rejectsMissingFields(t *testing.T) {
	cases := map[string]func(*build.ReconcilerConfig){
		"registry host":    func(c *build.ReconcilerConfig) { c.RegistryHost = "" },
		"buildkit image":   func(c *build.ReconcilerConfig) { c.BuildKitImage = "" },
		"buildpacks image": func(c *build.ReconcilerConfig) { c.BuildpacksImage = "" },
		"git image":        func(c *build.ReconcilerConfig) { c.GitImage = "" },
		"push image":       func(c *build.ReconcilerConfig) { c.PushImage = "" },
		"run image":        func(c *build.ReconcilerConfig) { c.BuildpacksRunImage = "" },
		// The layout path is <host>/<repo>/<tag>, so an unqualified or
		// digest-only reference cannot be mapped onto it.
		"run image without registry host": func(c *build.ReconcilerConfig) { c.BuildpacksRunImage = "paketobuildpacks/run-jammy-base:latest" },
		"run image without tag": func(c *build.ReconcilerConfig) {
			c.BuildpacksRunImage = "index.docker.io/paketobuildpacks/run-jammy-base"
		},
		"run image pinned by digest": func(c *build.ReconcilerConfig) {
			c.BuildpacksRunImage = "index.docker.io/paketobuildpacks/run-jammy-base@sha256:abc"
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := reconcilerConfig()
			mutate(&cfg)

			require.Error(t, cfg.Validate())
		})
	}
	require.NoError(t, reconcilerConfig().Validate())
}

func TestNewPod_requiresGVisorAndNeverRestarts(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig())

	require.NoError(t, err)
	require.NotNil(t, pod.Spec.RuntimeClassName)
	require.Equal(t, "gvisor", *pod.Spec.RuntimeClassName)
	require.Equal(t, corev1.RestartPolicyNever, pod.Spec.RestartPolicy)
	require.False(t, *pod.Spec.AutomountServiceAccountToken)
	require.Equal(t, testBuildName, pod.Name)
	require.Equal(t, testNS, pod.Namespace)
	require.Equal(t, testBuildName, pod.Labels[build.LabelBuildID])
}

func TestNewPod_appliesDefaultAndExplicitTimeout(t *testing.T) {
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	pod, err := build.NewPod(b, reconcilerConfig())
	require.NoError(t, err)
	require.Equal(t, int64(30*60), *pod.Spec.ActiveDeadlineSeconds)

	b.Spec.TimeoutSeconds = 120
	pod, err = build.NewPod(b, reconcilerConfig())
	require.NoError(t, err)
	require.Equal(t, int64(120), *pod.Spec.ActiveDeadlineSeconds)
}

func TestNewPod_hardensEveryContainer(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig())
	require.NoError(t, err)

	all := append(append([]corev1.Container{}, pod.Spec.InitContainers...), pod.Spec.Containers...)
	require.Len(t, all, 3, "clone + build + push")
	for _, c := range all {
		sc := c.SecurityContext
		require.NotNil(t, sc, c.Name)
		require.True(t, *sc.RunAsNonRoot, c.Name)
		require.False(t, *sc.Privileged, c.Name)
		require.Equal(t, corev1.SeccompProfileTypeRuntimeDefault, sc.SeccompProfile.Type, c.Name)
		require.NotEmpty(t, c.Resources.Limits, c.Name)
		require.NotEmpty(t, c.Resources.Requests, c.Name)
		if c.Name == "build" {
			continue // the one documented exception, see the BuildKit test below
		}
		require.False(t, *sc.AllowPrivilegeEscalation, c.Name)
		require.Equal(t, []corev1.Capability{"ALL"}, sc.Capabilities.Drop, c.Name)
	}
}

// Rootless BuildKit needs the setuid newuidmap/newgidmap helpers, so its build
// step (and only it) may escalate and keep SETUID/SETGID. That fails PSS
// restricted, hence Build Pods need a baseline namespace (real-cluster finding:
// under restricted, "newuidmap: Could not set caps"). It stays non-root with the
// default seccomp profile, inside the gVisor sandbox.
func TestNewPod_buildkitBuildStepIsTheOnlyPrivilegeEscalationException(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig())
	require.NoError(t, err)

	got := containerByName(t, pod.Spec.InitContainers, "build")

	sc := got.SecurityContext
	require.True(t, *sc.AllowPrivilegeEscalation)
	require.Equal(t, []corev1.Capability{"ALL"}, sc.Capabilities.Drop)
	require.Equal(t, []corev1.Capability{"SETUID", "SETGID"}, sc.Capabilities.Add)
	require.Equal(t, int64(1000), *sc.RunAsUser)
	require.True(t, *sc.RunAsNonRoot)
	require.False(t, *sc.Privileged)
	require.Equal(t, corev1.SeccompProfileTypeRuntimeDefault, sc.SeccompProfile.Type)
}

func TestNewPod_buildkitBuildsDockerfileToOCILayoutWithoutPushing(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig())
	require.NoError(t, err)

	got := containerByName(t, pod.Spec.InitContainers, "build")

	require.Equal(t, "moby/buildkit:v0.35.2-rootless", got.Image)
	require.Equal(t, []string{"buildctl-daemonless.sh"}, got.Command)
	require.Equal(t, []string{
		"build", "--frontend", "dockerfile.v0",
		"--local", "context=/workspace/src", "--local", "dockerfile=/workspace/src",
		"--output", "type=oci,tar=false,dest=/out/image",
	}, got.Args, "no push: the image is only written under /out for the push container")
	// The daemon runs inside the gVisor Pod, which is the process sandbox.
	require.Contains(t, got.Env, corev1.EnvVar{Name: "BUILDKITD_FLAGS", Value: "--oci-worker-no-process-sandbox"})
	require.Contains(t, got.Env, corev1.EnvVar{Name: "XDG_RUNTIME_DIR", Value: "/tmp/run"})
}

// buildkitd keeps its state and socket under the user's home and XDG_RUNTIME_DIR;
// both must be writable although the root filesystem is not.
func TestNewPod_buildkitHasWritableStateAndRuntimeDirs(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig())
	require.NoError(t, err)

	got := containerByName(t, pod.Spec.InitContainers, "build")

	mounts := map[string]string{}
	for _, m := range got.VolumeMounts {
		mounts[m.MountPath] = m.Name
	}
	require.Contains(t, mounts, "/home/user/.local/share/buildkit")
	require.Contains(t, mounts, "/tmp/run")
	for _, path := range []string{"/home/user/.local/share/buildkit", "/tmp/run"} {
		var found bool
		for _, v := range pod.Spec.Volumes {
			if v.Name == mounts[path] {
				require.NotNil(t, v.EmptyDir, path)
				found = true
			}
		}
		require.True(t, found, path)
	}
}

func TestNewPod_buildpacksRunsAsCNBUser(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildpacks), reconcilerConfig())
	require.NoError(t, err)

	got := containerByName(t, pod.Spec.InitContainers, "build")

	require.Equal(t, int64(1001), *got.SecurityContext.RunAsUser, "paketo CNB user is 1001, not 1000")
	require.Equal(t, int64(1000), *got.SecurityContext.RunAsGroup)
}

// The creator refuses to start without a platform API version, and -layout is
// only available from platform API 0.12 on (experimental until stabilised).
func TestNewPod_buildpacksSelectsLayoutCapablePlatformAPI(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildpacks), reconcilerConfig())
	require.NoError(t, err)

	got := containerByName(t, pod.Spec.InitContainers, "build")

	require.Contains(t, got.Env, corev1.EnvVar{Name: "CNB_PLATFORM_API", Value: "0.13"})
	require.Contains(t, got.Env, corev1.EnvVar{Name: "CNB_EXPERIMENTAL_MODE", Value: "warn"})
}

// The lifecycle does not forward the container environment to buildpacks: BP_*
// settings only take effect as files under the platform dir (real-cluster
// finding: an env var BP_GO_VERSION was ignored).
func TestNewPod_buildpacksPassesBPVarsAsPlatformEnvFiles(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildpacks), reconcilerConfig())
	require.NoError(t, err)

	got := containerByName(t, pod.Spec.InitContainers, "build")

	require.Equal(t, []string{"/bin/sh", "-c"}, got.Command)
	require.Len(t, got.Args, 1)
	script := got.Args[0]
	require.Contains(t, script, "/tmp/platform/env/BP_DISABLE_PTY")
	require.Contains(t, script, "-platform=/tmp/platform")
	require.Contains(t, script, "exec /cnb/lifecycle/creator")
	for _, e := range got.Env {
		require.NotEqual(t, "BP_DISABLE_PTY", e.Name, "a container env var never reaches the buildpacks")
	}
}

// -layout still needs the image name as a positional argument (the creator
// exits with "expected 1 argument" without it).
func TestNewPod_buildpacksCreatorGetsImageNameArgument(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildpacks), reconcilerConfig())
	require.NoError(t, err)

	got := containerByName(t, pod.Spec.InitContainers, "build")

	require.True(t, strings.HasSuffix(got.Args[0], " app"), "the image name is the last argument")
	require.Contains(t, got.Args[0], "-layout -layout-dir=/out/image ")
}

// git refuses a repository owned by another uid ("dubious ownership"), and the
// buildpacks read the .git directory, so clone must run as the builder's user.
func TestNewPod_buildpacksCloneRunsAsBuilderUser(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildpacks), reconcilerConfig())
	require.NoError(t, err)

	got := containerByName(t, pod.Spec.InitContainers, "clone")

	require.Equal(t, int64(1001), *got.SecurityContext.RunAsUser)
	require.Equal(t, int64(1000), *got.SecurityContext.RunAsGroup)
}

func TestNewPod_buildContainerNeverSeesRegistryCredentials(t *testing.T) {
	for _, builder := range []paasv1beta1.Builder{paasv1beta1.BuilderBuildKit, paasv1beta1.BuilderBuildpacks} {
		pod, err := build.NewPod(gitBuild(builder), reconcilerConfig())
		require.NoError(t, err)

		buildContainer := containerByName(t, pod.Spec.InitContainers, "build")
		for _, v := range pod.Spec.Volumes {
			require.Nil(t, v.Secret, "without a push issuer no Secret volume exists: %s", v.Name)
		}
		for _, m := range buildContainer.VolumeMounts {
			require.NotEqual(t, "registry-credentials", m.Name)
		}
		require.Empty(t, buildContainer.EnvFrom)
	}
}

func TestNewPod_pushContainerReadsImageReadOnlyAndTargetsBuildTag(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig())
	require.NoError(t, err)
	require.Len(t, pod.Spec.Containers, 1)

	got := containerByName(t, pod.Spec.Containers, "push")

	require.Equal(t, "gcr.io/go-containerregistry/crane:debug", got.Image)
	require.Len(t, got.VolumeMounts, 1)
	require.Equal(t, "/out", got.VolumeMounts[0].MountPath)
	require.True(t, got.VolumeMounts[0].ReadOnly)
	require.Equal(t, "/dev/termination-log", got.TerminationMessagePath)
	require.Contains(t, got.Args, "registry.example.test/proj-1/web:build-"+testBuildName)
}

func TestNewPod_pushContainerUsesPlainHTTPOnlyForAPlainHTTPRegistry(t *testing.T) {
	// Arrange: a development registry without TLS (the Kind stack's zot)
	plain := reconcilerConfig()
	plain.RegistryPlainHTTP = true

	// Act
	secure, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig())
	require.NoError(t, err)
	insecure, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), plain)
	require.NoError(t, err)

	// Assert
	require.NotContains(t, containerByName(t, secure.Spec.Containers, "push").Command[2], "--insecure")
	require.Contains(t, containerByName(t, insecure.Spec.Containers, "push").Command[2], "crane push --insecure")
}

func TestNewPod_buildpacksPushesOCILayoutDirectory(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildpacks), reconcilerConfig())
	require.NoError(t, err)

	got := containerByName(t, pod.Spec.Containers, "push")

	// The creator writes the image under <layout-dir>/<host>/<repo>/<tag> for
	// the image name "app" (real-cluster finding).
	require.Contains(t, got.Args, "/out/image/index.docker.io/library/app/latest")
}

func TestNewPod_buildkitPushesOCILayoutDirectory(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig())
	require.NoError(t, err)

	got := containerByName(t, pod.Spec.Containers, "push")

	require.Contains(t, got.Args, "/out/image")
}

// -layout cannot pull the run image itself: it must already sit in the layout
// dir as a single-platform OCI image (a multi-arch index is rejected).
func TestNewPod_buildpacksStagesRunImageBeforeBuild(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildpacks), reconcilerConfig())
	require.NoError(t, err)

	names := []string{}
	for _, c := range pod.Spec.InitContainers {
		names = append(names, c.Name)
	}
	require.Equal(t, []string{"clone", "run-image", "build"}, names)
	stage := containerByName(t, pod.Spec.InitContainers, "run-image")

	require.Equal(t, "gcr.io/go-containerregistry/crane:debug", stage.Image)
	script := stage.Args[len(stage.Args)-1]
	require.Contains(t, script, "crane pull --format=oci --platform=linux/amd64")
	require.Contains(t, script, "index.docker.io/paketobuildpacks/run-jammy-base:latest")
	require.Contains(t, script, "/out/image/index.docker.io/paketobuildpacks/run-jammy-base/latest")
	require.Equal(t, int64(1001), *stage.SecurityContext.RunAsUser, "the creator reads it as the CNB user")
	require.Empty(t, stage.EnvFrom)
	build := containerByName(t, pod.Spec.InitContainers, "build")
	require.Contains(t, build.Args[0], "-run-image=index.docker.io/paketobuildpacks/run-jammy-base:latest")
}

// The lifecycle resolves "docker.io" to "index.docker.io" when it looks the run
// image up in the layout, so a run image configured as docker.io/... must be
// staged under index.docker.io/... (real-cluster finding: the exporter failed
// with "identifier  does not have the format '[path]@[digest]'").
func TestNewPod_buildpacksStagesDockerHubRunImageUnderIndexHost(t *testing.T) {
	cfg := reconcilerConfig()
	cfg.BuildpacksRunImage = "docker.io/paketobuildpacks/run-jammy-base:latest"

	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildpacks), cfg)
	require.NoError(t, err)

	stage := containerByName(t, pod.Spec.InitContainers, "run-image")
	script := stage.Args[len(stage.Args)-1]
	require.Contains(t, script, "/out/image/index.docker.io/paketobuildpacks/run-jammy-base/latest")
	require.NotContains(t, script, "/out/image/docker.io/")
	buildStep := containerByName(t, pod.Spec.InitContainers, "build")
	require.Contains(t, buildStep.Args[0], "-run-image=index.docker.io/paketobuildpacks/run-jammy-base:latest")
}

// The creator writes the layout blobs owner-only, so the push step must read
// them as the same uid (real-cluster finding: "permission denied").
func TestNewPod_pushRunsAsTheUserThatWroteTheImage(t *testing.T) {
	cases := map[paasv1beta1.Builder]int64{
		paasv1beta1.BuilderBuildpacks: 1001,
		paasv1beta1.BuilderBuildKit:   1000,
	}
	for builder, wantUID := range cases {
		t.Run(string(builder), func(t *testing.T) {
			pod, err := build.NewPod(gitBuild(builder), reconcilerConfig())
			require.NoError(t, err)

			got := containerByName(t, pod.Spec.Containers, "push")

			require.Equal(t, wantUID, *got.SecurityContext.RunAsUser)
		})
	}
}

func TestNewPod_buildkitHasNoRunImageStage(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig())
	require.NoError(t, err)

	require.Len(t, pod.Spec.InitContainers, 2, "clone + build")
}

func TestNewPod_cloneStepIsShallowAndPinnedToRef(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig())
	require.NoError(t, err)
	require.Equal(t, "clone", pod.Spec.InitContainers[0].Name)

	got := pod.Spec.InitContainers[0]

	require.Contains(t, got.Command[2], "--depth=1")
	require.Contains(t, got.Command[2], `--branch="$ref"`)
	require.Equal(t, []string{"https://git.example.test/acme/web.git", "main", "/workspace/src", "/dev/termination-log", "", ""}, got.Args)
}

func TestNewPod_rejectsSourcesThatCannotBeBuiltYet(t *testing.T) {
	sshBuild := gitBuild(paasv1beta1.BuilderBuildKit)
	sshBuild.Spec.Source.Git.URL = "ssh://git@git.example.test/acme/web.git"
	tarball := gitBuild(paasv1beta1.BuilderBuildKit)
	tarball.Spec.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceTarball, TarballObjectRef: "obj"}
	image := gitBuild("")
	image.Spec.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: "nginx@sha256:abc"}

	for name, b := range map[string]*paasv1beta1.Build{"ssh git": sshBuild, "tarball": tarball, "image": image} {
		t.Run(name, func(t *testing.T) {
			_, err := build.NewPod(b, reconcilerConfig())

			require.ErrorIs(t, err, build.ErrUnsupportedSource)
		})
	}
}

func TestNewPod_buildStepUsesConfiguredResourcesAndKeepsStepDefaults(t *testing.T) {
	// Arrange
	cfg := reconcilerConfig()
	cfg.BuildRequests = corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("2Gi")}
	cfg.BuildLimits = corev1.ResourceList{
		corev1.ResourceCPU: resource.MustParse("4"), corev1.ResourceMemory: resource.MustParse("8Gi"),
		corev1.ResourceEphemeralStorage: resource.MustParse("20Gi"),
	}

	// Act
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), cfg)

	// Assert
	require.NoError(t, err)
	step := containerByName(t, pod.Spec.InitContainers, "build")
	require.True(t, cfg.BuildRequests.Cpu().Equal(*step.Resources.Requests.Cpu()))
	require.True(t, cfg.BuildRequests.Memory().Equal(*step.Resources.Requests.Memory()))
	require.True(t, cfg.BuildLimits.Cpu().Equal(*step.Resources.Limits.Cpu()))
	require.True(t, cfg.BuildLimits.Memory().Equal(*step.Resources.Limits.Memory()))
	require.True(t, cfg.BuildLimits.StorageEphemeral().Equal(*step.Resources.Limits.StorageEphemeral()))
	clone := containerByName(t, pod.Spec.InitContainers, "clone")
	require.True(t, resource.MustParse("500m").Equal(*clone.Resources.Limits.Cpu()))
}

func TestNewPod_buildStepFallsBackToPlatformDefaultResources(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig())

	require.NoError(t, err)
	step := containerByName(t, pod.Spec.InitContainers, "build")
	require.True(t, resource.MustParse("4Gi").Equal(*step.Resources.Limits.Memory()))
	require.True(t, resource.MustParse("500m").Equal(*step.Resources.Requests.Cpu()))
}

func TestConfigValidate_rejectsInconsistentBuildResources(t *testing.T) {
	cases := map[string]func(*build.ReconcilerConfig){
		"request above limit": func(c *build.ReconcilerConfig) {
			c.BuildRequests = corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("8Gi")}
			c.BuildLimits = corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("4Gi")}
		},
		"unsupported resource": func(c *build.ReconcilerConfig) {
			c.BuildLimits = corev1.ResourceList{"nvidia.com/gpu": resource.MustParse("1")}
		},
		"non-positive quantity": func(c *build.ReconcilerConfig) {
			c.BuildLimits = corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("0")}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := reconcilerConfig()
			mutate(&cfg)

			require.Error(t, cfg.Validate())
		})
	}
}

func TestNewPod_usesConfiguredDefaultTimeout(t *testing.T) {
	cfg := reconcilerConfig()
	cfg.DefaultTimeout = 10 * time.Minute

	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), cfg)

	require.NoError(t, err)
	require.Equal(t, int64(600), *pod.Spec.ActiveDeadlineSeconds)
}

func TestNewPod_clampsRequestedTimeoutToConfiguredMax(t *testing.T) {
	cfg := reconcilerConfig()
	cfg.MaxTimeout = 15 * time.Minute
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Spec.TimeoutSeconds = 3600

	pod, err := build.NewPod(b, cfg)

	require.NoError(t, err)
	require.Equal(t, int64(900), *pod.Spec.ActiveDeadlineSeconds)
}

func TestReconcilerConfigValidate_rejectsInconsistentTimeouts(t *testing.T) {
	tests := map[string]func(*build.ReconcilerConfig){
		"negative default":               func(c *build.ReconcilerConfig) { c.DefaultTimeout = -time.Second },
		"negative max":                   func(c *build.ReconcilerConfig) { c.MaxTimeout = -time.Second },
		"default above max":              func(c *build.ReconcilerConfig) { c.DefaultTimeout, c.MaxTimeout = 20*time.Minute, 10*time.Minute },
		"default above the built-in max": func(c *build.ReconcilerConfig) { c.DefaultTimeout = 61 * time.Minute },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := reconcilerConfig()
			mutate(&cfg)

			require.ErrorContains(t, cfg.Validate(), "timeout")
		})
	}
}

// --- git source: credentials, schemes and the commit that was built (ADR-0084) ---

func sshBuild() *paasv1beta1.Build {
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Spec.Source.Git.URL = "ssh://git@git.example.test/acme/web.git"
	return b
}

func httpsCredential() build.PodOption {
	return build.WithGitCredential("build-aaaaaaaaaa-git", paasv1beta1.GitCredentialHTTPSToken)
}

func sshCredential() build.PodOption {
	return build.WithGitCredential("build-aaaaaaaaaa-git", paasv1beta1.GitCredentialSSHKey)
}

func TestNewPod_cloneReportsTheResolvedCommitThroughItsTerminationMessage(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig())
	require.NoError(t, err)

	clone := containerByName(t, pod.Spec.InitContainers, "clone")

	require.Equal(t, []string{"/bin/sh", "-c"}, clone.Command[:2])
	require.Equal(t, "/dev/termination-log", clone.TerminationMessagePath)
	require.Equal(t, []string{"https://git.example.test/acme/web.git", "main", "/workspace/src", "/dev/termination-log", "", ""}, clone.Args)
	require.Contains(t, clone.Command[2], "--depth=1")
	require.Contains(t, clone.Command[2], "rev-parse HEAD")
	require.Contains(t, clone.Env, corev1.EnvVar{Name: "GIT_TERMINAL_PROMPT", Value: "0"})
}

func TestNewPod_withoutACredentialNoSecretVolumeOrCredentialEnvExists(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig())
	require.NoError(t, err)

	clone := containerByName(t, pod.Spec.InitContainers, "clone")

	for _, v := range pod.Spec.Volumes {
		require.Nil(t, v.Secret, v.Name)
	}
	for _, e := range clone.Env {
		require.NotEqual(t, "GIT_CREDENTIAL_TYPE", e.Name)
	}
}

func TestNewPod_gitCredentialIsMountedIntoTheCloneContainerOnly(t *testing.T) {
	for name, opt := range map[string]build.PodOption{"https": httpsCredential(), "ssh": sshCredential()} {
		t.Run(name, func(t *testing.T) {
			b := gitBuild(paasv1beta1.BuilderBuildpacks)
			if name == "ssh" {
				b = sshBuild()
				b.Spec.Builder = paasv1beta1.BuilderBuildpacks
			}

			pod, err := build.NewPod(b, reconcilerConfig(), opt)

			require.NoError(t, err)
			var secretVolume string
			for _, v := range pod.Spec.Volumes {
				if v.Secret != nil && v.Secret.SecretName == "build-aaaaaaaaaa-git" {
					secretVolume = v.Name
					require.Equal(t, int32(0o440), *v.Secret.DefaultMode)
					require.Nil(t, v.Secret.Optional, "the credential must exist before the Pod starts")
				}
			}
			require.NotEmpty(t, secretVolume)
			all := append(append([]corev1.Container{}, pod.Spec.InitContainers...), pod.Spec.Containers...)
			for _, c := range all {
				mounted := false
				for _, m := range c.VolumeMounts {
					if m.Name == secretVolume {
						mounted = true
						require.True(t, m.ReadOnly)
						require.Equal(t, "/git-credentials", m.MountPath)
					}
				}
				require.Equal(t, c.Name == "clone", mounted, "container %s", c.Name)
				require.Empty(t, c.EnvFrom, c.Name)
			}
		})
	}
}

func TestNewPod_cloneKnowsTheCredentialType(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig(), httpsCredential())
	require.NoError(t, err)

	clone := containerByName(t, pod.Spec.InitContainers, "clone")

	require.Contains(t, clone.Env, corev1.EnvVar{Name: "GIT_CREDENTIAL_TYPE", Value: string(paasv1beta1.GitCredentialHTTPSToken)})
}

func TestNewPod_sshURLNeedsAnSSHCredentialAndHTTPSNeverUsesOne(t *testing.T) {
	cases := map[string]struct {
		b    *paasv1beta1.Build
		opts []build.PodOption
	}{
		"ssh url without a credential (no pinned host key)": {sshBuild(), nil},
		"ssh url with an https credential":                  {sshBuild(), []build.PodOption{httpsCredential()}},
		"https url with an ssh credential":                  {gitBuild(paasv1beta1.BuilderBuildKit), []build.PodOption{sshCredential()}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := build.NewPod(tc.b, reconcilerConfig(), tc.opts...)

			require.ErrorIs(t, err, build.ErrUnsupportedSource)
		})
	}
}

func TestNewPod_acceptsAnSSHURLWithAnSSHCredential(t *testing.T) {
	pod, err := build.NewPod(sshBuild(), reconcilerConfig(), sshCredential())

	require.NoError(t, err)
	clone := containerByName(t, pod.Spec.InitContainers, "clone")
	require.Equal(t, "ssh://git@git.example.test/acme/web.git", clone.Args[0])
	require.Contains(t, clone.Env, corev1.EnvVar{Name: "GIT_CREDENTIAL_TYPE", Value: string(paasv1beta1.GitCredentialSSHKey)})
}

func TestNewPod_refusesAURLThatCarriesCredentialsOrAnUnsafeRef(t *testing.T) {
	cases := map[string]func(*paasv1beta1.GitSource){
		"password in the url":   func(g *paasv1beta1.GitSource) { g.URL = "https://user:secret@git.example.test/acme/web.git" },
		"token in the url":      func(g *paasv1beta1.GitSource) { g.URL = "https://token@git.example.test/acme/web.git" },
		"http scheme":           func(g *paasv1beta1.GitSource) { g.URL = "http://git.example.test/acme/web.git" },
		"file scheme":           func(g *paasv1beta1.GitSource) { g.URL = "file:///etc" },
		"ref with an option":    func(g *paasv1beta1.GitSource) { g.Ref = "--upload-pack=sh" },
		"ref with a space":      func(g *paasv1beta1.GitSource) { g.Ref = "main evil" },
		"ref with a newline":    func(g *paasv1beta1.GitSource) { g.Ref = "main\nevil" },
		"ref with a double dot": func(g *paasv1beta1.GitSource) { g.Ref = "a..b" },
		"context dir escaping":  func(g *paasv1beta1.GitSource) { g.ContextDir = "../etc" },
		"absolute context dir":  func(g *paasv1beta1.GitSource) { g.ContextDir = "/etc" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			b := gitBuild(paasv1beta1.BuilderBuildKit)
			mutate(b.Spec.Source.Git)

			_, err := build.NewPod(b, reconcilerConfig())

			require.ErrorIs(t, err, build.ErrUnsupportedSource)
		})
	}
}

func TestNewPod_refusesGitURLsThatCouldSendACredentialElsewhere(t *testing.T) {
	cases := map[string]string{
		"https on another port":        "https://git.example.test:8443/acme/web.git",
		"ssh user that looks like -o":  "ssh://-oProxyCommand=x@git.example.test/acme/web.git",
		"ssh user with shell syntax":   "ssh://a;b@git.example.test/acme/web.git",
		"ssh user starting with a dot": "ssh://.git@git.example.test/acme/web.git",
	}
	for name, u := range cases {
		t.Run(name, func(t *testing.T) {
			b := gitBuild(paasv1beta1.BuilderBuildKit)
			b.Spec.Source.Git.URL = u

			_, err := build.NewPod(b, reconcilerConfig(), httpsCredential())

			require.ErrorIs(t, err, build.ErrUnsupportedSource)
		})
	}
}

func TestNewPod_cloneRefusesRedirectsAndAnswersOnlyForTheCredentialHost(t *testing.T) {
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Spec.Source.Git.URL = "https://git.example.test:443/acme/web.git"

	pod, err := build.NewPod(b, reconcilerConfig(), httpsCredential())

	require.NoError(t, err)
	clone := containerByName(t, pod.Spec.InitContainers, "clone")
	require.Contains(t, clone.Command[2], "http.followRedirects=false")
	require.Contains(t, clone.Command[2], "credential.helper=")
	require.Contains(t, clone.Env, corev1.EnvVar{Name: "GIT_CREDENTIAL_HOST", Value: "git.example.test"})
}

// buildEnv values are passed as container env vars the script copies into the
// platform dir, never spliced into the script text, so a value cannot inject
// shell.
func TestNewPod_buildpacksWritesBuildEnvAsPlatformEnvFiles(t *testing.T) {
	b := gitBuild(paasv1beta1.BuilderBuildpacks)
	b.Spec.BuildEnv = []paasv1beta1.BuildEnvVar{
		{Name: "GOOGLE_FUNCTION_TARGET", Value: "handler"},
		{Name: "GOOGLE_RUNTIME", Value: "go'; rm -rf / #"},
	}

	pod, err := build.NewPod(b, reconcilerConfig())
	require.NoError(t, err)

	got := containerByName(t, pod.Spec.InitContainers, "build")
	script := got.Args[0]
	require.Contains(t, script, "/tmp/platform/env/GOOGLE_FUNCTION_TARGET")
	require.Contains(t, script, "/tmp/platform/env/GOOGLE_RUNTIME")
	require.NotContains(t, script, "rm -rf", "values never appear in the script text")
	require.Contains(t, got.Env, corev1.EnvVar{Name: "MINERVA_BUILD_ENV_GOOGLE_FUNCTION_TARGET", Value: "handler"})
	require.Contains(t, got.Env, corev1.EnvVar{Name: "MINERVA_BUILD_ENV_GOOGLE_RUNTIME", Value: "go'; rm -rf / #"})
	require.True(t, strings.Index(script, "GOOGLE_RUNTIME") < strings.Index(script, "exec /cnb/lifecycle/creator"), "env files are written before the creator runs")
}

func TestNewPod_buildpacksWithoutBuildEnvKeepsTheScriptUnchanged(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildpacks), reconcilerConfig())
	require.NoError(t, err)

	got := containerByName(t, pod.Spec.InitContainers, "build")

	require.NotContains(t, got.Args[0], "MINERVA_BUILD_ENV_")
}

func functionProfileConfig() build.ReconcilerConfig {
	cfg := reconcilerConfig()
	cfg.FunctionBuildpacks = build.BuildpacksProfileConfig{
		Image:    "gcr.io/buildpacks/builder:google-22",
		RunImage: "gcr.io/buildpacks/google-22/run:latest",
		UID:      33,
		GID:      33,
	}
	return cfg
}

func functionBuild() *paasv1beta1.Build {
	b := gitBuild(paasv1beta1.BuilderBuildpacks)
	b.Spec.BuildpacksProfile = paasv1beta1.BuildpacksProfileFunction
	return b
}

func TestNewPod_functionProfileUsesTheFunctionBuilderRunImageAndUser(t *testing.T) {
	// Arrange
	cfg := functionProfileConfig()

	// Act
	pod, err := build.NewPod(functionBuild(), cfg)

	// Assert
	require.NoError(t, err)
	buildStep := containerByName(t, pod.Spec.InitContainers, "build")
	require.Equal(t, "gcr.io/buildpacks/builder:google-22", buildStep.Image)
	require.Contains(t, buildStep.Args[0], "-run-image=gcr.io/buildpacks/google-22/run:latest")
	stage := containerByName(t, pod.Spec.InitContainers, "run-image")
	require.Contains(t, stage.Args[len(stage.Args)-1], "crane pull --format=oci --platform=linux/amd64 gcr.io/buildpacks/google-22/run:latest")
	for _, c := range []corev1.Container{
		containerByName(t, pod.Spec.InitContainers, "clone"), stage, buildStep,
		containerByName(t, pod.Spec.Containers, "push"),
	} {
		require.Equal(t, int64(33), *c.SecurityContext.RunAsUser, c.Name)
		require.Equal(t, int64(33), *c.SecurityContext.RunAsGroup, c.Name)
	}
	require.Equal(t, int64(33), *pod.Spec.SecurityContext.FSGroup)
}

func TestNewPod_defaultProfileIgnoresTheFunctionBuilder(t *testing.T) {
	// Arrange
	cfg := functionProfileConfig()

	// Act
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildpacks), cfg)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "paketobuildpacks/builder-jammy-base:latest", containerByName(t, pod.Spec.InitContainers, "build").Image)
	require.Equal(t, int64(1001), *containerByName(t, pod.Spec.Containers, "push").SecurityContext.RunAsUser)
}

func TestNewPod_functionProfileWithoutAConfiguredBuilderIsRefused(t *testing.T) {
	// Act
	_, err := build.NewPod(functionBuild(), reconcilerConfig())

	// Assert
	require.ErrorIs(t, err, build.ErrUnsupportedSource)
}

func TestConfigValidate_rejectsAPartialFunctionBuilder(t *testing.T) {
	cases := map[string]func(*build.BuildpacksProfileConfig){
		"image":     func(p *build.BuildpacksProfileConfig) { p.Image = "" },
		"run image": func(p *build.BuildpacksProfileConfig) { p.RunImage = "" },
		"uid":       func(p *build.BuildpacksProfileConfig) { p.UID = 0 },
		"gid":       func(p *build.BuildpacksProfileConfig) { p.GID = 0 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := functionProfileConfig()
			mutate(&cfg.FunctionBuildpacks)

			require.ErrorContains(t, cfg.Validate(), "function buildpacks")
		})
	}
}

func TestConfigValidate_acceptsNoFunctionBuilderAndACompleteOne(t *testing.T) {
	require.NoError(t, reconcilerConfig().Validate())
	require.NoError(t, functionProfileConfig().Validate())
}

func TestNewPod_cloneStepReceivesTheContextDir(t *testing.T) {
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Spec.Source.Git.ContextDir = "services/api"

	pod, err := build.NewPod(b, reconcilerConfig())
	require.NoError(t, err)

	clone := containerByName(t, pod.Spec.InitContainers, "clone")
	require.Equal(t, "services/api", clone.Args[4])
	require.Contains(t, clone.Command[2], "pwd -P", "a symlink must not lead the context outside the clone")
}

func TestNewPod_buildkitUsesTheContextDirAsContextAndDockerfileDir(t *testing.T) {
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Spec.Source.Git.ContextDir = "services/api"

	pod, err := build.NewPod(b, reconcilerConfig())
	require.NoError(t, err)

	got := containerByName(t, pod.Spec.InitContainers, "build")
	require.Contains(t, got.Args, "context=/workspace/src/services/api")
	require.Contains(t, got.Args, "dockerfile=/workspace/src/services/api")
}

func TestNewPod_buildpacksBuildsTheContextDirAsTheApp(t *testing.T) {
	b := gitBuild(paasv1beta1.BuilderBuildpacks)
	b.Spec.Source.Git.ContextDir = "services/api"

	pod, err := build.NewPod(b, reconcilerConfig())
	require.NoError(t, err)

	got := containerByName(t, pod.Spec.InitContainers, "build")
	require.Contains(t, got.Args[0], "-app=/workspace/src/services/api ")
}

func TestNewPod_buildkitReadsTheDockerfilePathRelativeToTheRepositoryRoot(t *testing.T) {
	// Arrange
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Spec.Source.Git.ContextDir = "services/api"
	b.Spec.Source.Git.DockerfilePath = "deploy/Dockerfile.api"

	// Act
	pod, err := build.NewPod(b, reconcilerConfig())

	// Assert
	require.NoError(t, err)
	got := containerByName(t, pod.Spec.InitContainers, "build")
	require.Contains(t, got.Args, "context=/workspace/src/services/api")
	require.Contains(t, got.Args, "dockerfile=/workspace/src/deploy")
	require.Contains(t, got.Args, "filename=Dockerfile.api")
}

func TestNewPod_buildkitKeepsTheDefaultDockerfileWhenNoPathIsGiven(t *testing.T) {
	// Arrange
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Spec.Source.Git.ContextDir = "services/api"

	// Act
	pod, err := build.NewPod(b, reconcilerConfig())

	// Assert
	require.NoError(t, err)
	got := containerByName(t, pod.Spec.InitContainers, "build")
	require.Contains(t, got.Args, "dockerfile=/workspace/src/services/api")
	require.NotContains(t, got.Args, "--opt")
}

func TestNewPod_buildkitFindsADockerfileAtTheRepositoryRoot(t *testing.T) {
	// Arrange
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Spec.Source.Git.DockerfilePath = "Dockerfile.prod"

	// Act
	pod, err := build.NewPod(b, reconcilerConfig())

	// Assert
	require.NoError(t, err)
	got := containerByName(t, pod.Spec.InitContainers, "build")
	require.Contains(t, got.Args, "dockerfile=/workspace/src")
	require.Contains(t, got.Args, "filename=Dockerfile.prod")
}

func TestNewPod_cloneStepChecksTheDockerfilePath(t *testing.T) {
	// Arrange
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Spec.Source.Git.DockerfilePath = "deploy/Dockerfile.api"

	// Act
	pod, err := build.NewPod(b, reconcilerConfig())

	// Assert
	require.NoError(t, err)
	clone := containerByName(t, pod.Spec.InitContainers, "clone")
	require.Equal(t, "deploy/Dockerfile.api", clone.Args[5])
	require.Contains(t, clone.Command[2], "dockerfile_path", "the clone step must refuse a Dockerfile that is missing or a symlink")
}

func TestNewPod_refusesAnUnsafeOrUnusedDockerfilePath(t *testing.T) {
	cases := map[string]struct {
		builder paasv1beta1.Builder
		path    string
	}{
		"escaping":                 {paasv1beta1.BuilderBuildKit, "../Dockerfile"},
		"absolute":                 {paasv1beta1.BuilderBuildKit, "/etc/passwd"},
		"a dot segment":            {paasv1beta1.BuilderBuildKit, "./Dockerfile"},
		"a trailing slash":         {paasv1beta1.BuilderBuildKit, "deploy/"},
		"an option-like name":      {paasv1beta1.BuilderBuildKit, "-f"},
		"a space":                  {paasv1beta1.BuilderBuildKit, "my Dockerfile"},
		"a comma":                  {paasv1beta1.BuilderBuildKit, "Dockerfile,x=y"},
		"buildpacks ignore a file": {paasv1beta1.BuilderBuildpacks, "Dockerfile"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			b := gitBuild(tc.builder)
			b.Spec.Source.Git.DockerfilePath = tc.path

			// Act
			_, err := build.NewPod(b, reconcilerConfig())

			// Assert
			require.Error(t, err)
		})
	}
}

// ssh refuses to run for a uid /etc/passwd does not name ("No user exists for
// uid 1000"), and the git image has no entry for the step's uid.
func TestNewPod_anSSHCloneGetsAPasswdEntryForItsUID(t *testing.T) {
	for _, builder := range []paasv1beta1.Builder{paasv1beta1.BuilderBuildKit, paasv1beta1.BuilderBuildpacks} {
		t.Run(string(builder), func(t *testing.T) {
			// Arrange
			b := sshBuild()
			b.Spec.Builder = builder

			// Act
			pod, err := build.NewPod(b, reconcilerConfig(), sshCredential())

			// Assert
			require.NoError(t, err)
			clone := containerByName(t, pod.Spec.InitContainers, "clone")
			var mount corev1.VolumeMount
			for _, m := range clone.VolumeMounts {
				if m.MountPath == "/etc/passwd" {
					mount = m
				}
			}
			require.True(t, mount.ReadOnly, "the clone container must see a read-only /etc/passwd")
			var item corev1.DownwardAPIVolumeFile
			for _, v := range pod.Spec.Volumes {
				if v.Name == mount.Name && v.DownwardAPI != nil {
					require.Len(t, v.DownwardAPI.Items, 1)
					item = v.DownwardAPI.Items[0]
				}
			}
			require.Equal(t, mount.SubPath, item.Path)
			annotation := strings.TrimSuffix(strings.TrimPrefix(item.FieldRef.FieldPath, "metadata.annotations['"), "']")
			require.Contains(t, pod.Annotations[annotation], fmt.Sprintf("\nbuild:x:%d:%d:", *clone.SecurityContext.RunAsUser, *clone.SecurityContext.RunAsGroup))
		})
	}
}

func TestNewPod_onlyAnSSHCloneReplacesEtcPasswd(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig(), httpsCredential())

	require.NoError(t, err)
	for _, c := range append(append([]corev1.Container{}, pod.Spec.InitContainers...), pod.Spec.Containers...) {
		for _, m := range c.VolumeMounts {
			require.NotEqual(t, "/etc/passwd", m.MountPath, c.Name)
		}
	}
	require.Empty(t, pod.Annotations)
}
