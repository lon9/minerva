package build_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/build"
)

const (
	testProject = "proj-1"
	testEnvID   = "env-uuid-1"
	testNS      = "env-env-uuid-1"
	testAppID   = "app-aaaaaaaaaa"
)

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Environment{}, &paasv1beta1.Build{}).Build()
}

func environment(projectID string, ready bool) *paasv1beta1.Environment {
	env := &paasv1beta1.Environment{
		Name: testNS,
		Spec: paasv1beta1.EnvironmentSpec{ProjectID: projectID, EnvironmentID: testEnvID},
	}
	if ready {
		apimeta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{Type: paasv1beta1.ConditionNamespaceReady, Status: metav1.ConditionTrue, Reason: "Ready"})
	}
	return env
}

func application(name string) *paasv1beta1.Application {
	return &paasv1beta1.Application{
		Name: name, Namespace: testNS, UID: types.UID("uid-" + name),
		Spec: paasv1beta1.ApplicationSpec{DisplayName: "web"},
	}
}

func existingBuild(name, applicationID string) *paasv1beta1.Build {
	labels := map[string]string{paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: testEnvID}
	if applicationID != "" {
		labels[paasv1beta1.LabelApplicationID] = applicationID
	}
	return &paasv1beta1.Build{
		Name: name, Namespace: testNS, Labels: labels,
		Spec: paasv1beta1.BuildSpec{
			ApplicationRef: applicationID,
			Destination:    paasv1beta1.BuildDestination{Repository: "web"},
			Source:         gitSource(),
			Builder:        paasv1beta1.BuilderBuildpacks,
		},
	}
}

func gitSource() paasv1beta1.BuildSource {
	return paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceGit, Git: &paasv1beta1.GitSource{URL: "https://example.com/r.git", Ref: "main"}}
}

func triggerInput() build.TriggerInput {
	return build.TriggerInput{
		ProjectID: testProject, EnvironmentID: testEnvID, DestinationRepository: "web",
		Source: gitSource(), Builder: paasv1beta1.BuilderBuildpacks,
	}
}

func TestService_TriggerBuild_CreatesBuildCRDInTheEnvironmentNamespace(t *testing.T) {
	// Arrange
	c := newClient(t, environment(testProject, true))
	svc := build.NewService(c)

	// Act
	got, err := svc.TriggerBuild(context.Background(), triggerInput())

	// Assert
	require.NoError(t, err)
	require.True(t, workloadid.Valid(workloadid.Build, got.Name))
	require.Equal(t, testNS, got.Namespace)
	require.Equal(t, testProject, got.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, testEnvID, got.Labels[paasv1beta1.LabelEnvironmentID])
	require.NotContains(t, got.Labels, paasv1beta1.LabelApplicationID)
	var stored paasv1beta1.Build
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: got.Name}, &stored))
	require.Equal(t, "web", stored.Spec.Destination.Repository)
	require.Equal(t, paasv1beta1.BuilderBuildpacks, stored.Spec.Builder)
}

func TestService_TriggerBuild_WithApplicationLinksAndOwnsBuildAndDefaultsRepository(t *testing.T) {
	c := newClient(t, environment(testProject, true), application(testAppID))
	svc := build.NewService(c)
	in := triggerInput()
	in.ApplicationID = testAppID
	in.DestinationRepository = ""

	got, err := svc.TriggerBuild(context.Background(), in)

	require.NoError(t, err)
	require.Equal(t, testAppID, got.Spec.ApplicationRef)
	require.Equal(t, testAppID, got.Spec.Destination.Repository)
	require.Equal(t, testAppID, got.Labels[paasv1beta1.LabelApplicationID])
	require.Equal(t, "true", got.Labels[paasv1beta1.LabelBuildActive], "admission lists only labelled Builds")
	require.Len(t, got.OwnerReferences, 1)
	require.Equal(t, "Application", got.OwnerReferences[0].Kind)
	require.Equal(t, testAppID, got.OwnerReferences[0].Name)
	require.Equal(t, types.UID("uid-"+testAppID), got.OwnerReferences[0].UID)
}

func TestService_TriggerBuild_RecordsTheTriggerAnnotationOnlyWhenGiven(t *testing.T) {
	tests := map[string]struct {
		trigger string
		want    string
	}{
		"webhook trigger is annotated": {trigger: paasv1beta1.BuildTriggerWebhook, want: paasv1beta1.BuildTriggerWebhook},
		"no trigger leaves it absent":  {trigger: "", want: ""},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			svc := build.NewService(newClient(t, environment(testProject, true)))
			in := triggerInput()
			in.Trigger = tc.trigger

			// Act
			got, err := svc.TriggerBuild(context.Background(), in)

			// Assert
			require.NoError(t, err)
			require.Equal(t, tc.want, got.Annotations[paasv1beta1.AnnotationBuildTrigger])
		})
	}
}

func TestService_TriggerBuild_StoresBuildEnvAndCallerAnnotationsWithoutMutatingTheInput(t *testing.T) {
	// Arrange
	svc := build.NewService(newClient(t, environment(testProject, true)))
	in := triggerInput()
	in.Trigger = paasv1beta1.BuildTriggerWebhook
	in.BuildEnv = []paasv1beta1.BuildEnvVar{{Name: "GOOGLE_FUNCTION_TARGET", Value: "handler"}}
	in.Annotations = map[string]string{"paas.dev/function-deploy": "{}"}

	// Act
	got, err := svc.TriggerBuild(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, in.BuildEnv, got.Spec.BuildEnv)
	require.Equal(t, "{}", got.Annotations["paas.dev/function-deploy"])
	require.Equal(t, paasv1beta1.BuildTriggerWebhook, got.Annotations[paasv1beta1.AnnotationBuildTrigger])
	require.NotContains(t, in.Annotations, paasv1beta1.AnnotationBuildTrigger, "the caller's map must not be modified")
}

func TestService_TriggerBuild_ImageSourceNeedsNoBuilder(t *testing.T) {
	svc := build.NewService(newClient(t, environment(testProject, true)), build.WithAllowedImageRegistries([]string{"registry.example.com"}))
	in := triggerInput()
	in.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: "registry.example.com/p/web:1"}
	in.Builder = ""

	got, err := svc.TriggerBuild(context.Background(), in)

	require.NoError(t, err)
	require.Equal(t, paasv1beta1.BuildSourceImage, got.Spec.Source.Type)
}

func TestService_TriggerBuild_RejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*build.TriggerInput)
	}{
		{"empty project", func(in *build.TriggerInput) { in.ProjectID = "" }},
		{"malformed environment", func(in *build.TriggerInput) { in.EnvironmentID = "Bad/Env" }},
		{"malformed application id", func(in *build.TriggerInput) { in.ApplicationID = "nope" }},
		{"no repository and no application", func(in *build.TriggerInput) { in.DestinationRepository = "" }},
		{"uppercase repository", func(in *build.TriggerInput) { in.DestinationRepository = "Web" }},
		{"repository path traversal", func(in *build.TriggerInput) { in.DestinationRepository = "../x" }},
		{"unknown source type", func(in *build.TriggerInput) { in.Source = paasv1beta1.BuildSource{Type: "svn"} }},
		{"git without block", func(in *build.TriggerInput) { in.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceGit} }},
		{"git http scheme", func(in *build.TriggerInput) { in.Source.Git.URL = "http://example.com/r.git" }},
		{"git file scheme", func(in *build.TriggerInput) { in.Source.Git.URL = "file:///etc/passwd" }},
		{"git without host", func(in *build.TriggerInput) { in.Source.Git.URL = "https:///r.git" }},
		{"git url with a password", func(in *build.TriggerInput) { in.Source.Git.URL = "https://u:secret@example.com/r.git" }},
		{"git https url with a user", func(in *build.TriggerInput) { in.Source.Git.URL = "https://token@example.com/r.git" }},
		{"git ref that looks like an option", func(in *build.TriggerInput) { in.Source.Git.Ref = "--upload-pack=sh" }},
		{"git ref with a space", func(in *build.TriggerInput) { in.Source.Git.Ref = "a b" }},
		{"git context dir escaping the repository", func(in *build.TriggerInput) { in.Source.Git.ContextDir = "../x" }},
		{"git context dir with a dotdot segment", func(in *build.TriggerInput) { in.Source.Git.ContextDir = "a/../../x" }},
		{"git context dir that is absolute", func(in *build.TriggerInput) { in.Source.Git.ContextDir = "/etc" }},
		{"git context dir with a backslash", func(in *build.TriggerInput) { in.Source.Git.ContextDir = `a\b` }},
		{"git context dir with a trailing slash", func(in *build.TriggerInput) { in.Source.Git.ContextDir = "a/" }},
		{"git context dir with an option-like segment", func(in *build.TriggerInput) { in.Source.Git.ContextDir = "-x" }},
		{"git context dir with a space", func(in *build.TriggerInput) { in.Source.Git.ContextDir = "a b" }},
		{"git dockerfile path escaping the repository", func(in *build.TriggerInput) {
			in.Builder = paasv1beta1.BuilderBuildKit
			in.Source.Git.DockerfilePath = "../Dockerfile"
		}},
		{"git dockerfile path that is absolute", func(in *build.TriggerInput) {
			in.Builder = paasv1beta1.BuilderBuildKit
			in.Source.Git.DockerfilePath = "/Dockerfile"
		}},
		{"git dockerfile path with a space", func(in *build.TriggerInput) {
			in.Builder = paasv1beta1.BuilderBuildKit
			in.Source.Git.DockerfilePath = "a b"
		}},
		{"git dockerfile path with buildpacks", func(in *build.TriggerInput) { in.Source.Git.DockerfilePath = "Dockerfile" }},
		{"git credential ref with a slash", func(in *build.TriggerInput) { in.Source.Git.CredentialRef = "a/b" }},
		{"git credential ref uppercase", func(in *build.TriggerInput) { in.Source.Git.CredentialRef = "GCR-1" }},
		{"git credential ref too long", func(in *build.TriggerInput) { in.Source.Git.CredentialRef = strings.Repeat("a", 64) }},
		{"tarball without ref", func(in *build.TriggerInput) {
			in.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceTarball}
		}},
		{"image without image", func(in *build.TriggerInput) {
			in.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage}
			in.Builder = ""
		}},
		{"missing builder for git", func(in *build.TriggerInput) { in.Builder = "" }},
		{"unknown builder", func(in *build.TriggerInput) { in.Builder = "docker" }},
		{"builder set for image", func(in *build.TriggerInput) {
			in.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: "r/x:1"}
		}},
		{"negative timeout", func(in *build.TriggerInput) { in.TimeoutSeconds = -1 }},
		{"timeout above 60 minutes", func(in *build.TriggerInput) { in.TimeoutSeconds = 3601 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := build.NewService(newClient(t, environment(testProject, true)))
			in := triggerInput()
			tt.mutate(&in)

			_, err := svc.TriggerBuild(context.Background(), in)

			require.ErrorIs(t, err, build.ErrInvalidArgument)
		})
	}
}

func TestService_TriggerBuild_AcceptsSSHGitURLAndTarballSource(t *testing.T) {
	svc := build.NewService(newClient(t, environment(testProject, true)))
	in := triggerInput()
	in.Source.Git.URL = "ssh://git@example.com/r.git"
	_, err := svc.TriggerBuild(context.Background(), in)
	require.NoError(t, err)

	in.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceTarball, TarballObjectRef: testSource}
	_, err = svc.TriggerBuild(context.Background(), in)
	require.NoError(t, err)
}

func TestService_TriggerBuild_EnvironmentErrors(t *testing.T) {
	t.Run("missing Environment CRD is not found", func(t *testing.T) {
		_, err := build.NewService(newClient(t)).TriggerBuild(context.Background(), triggerInput())
		require.ErrorIs(t, err, build.ErrEnvironmentNotFound)
	})
	t.Run("Environment of another project is not found", func(t *testing.T) {
		_, err := build.NewService(newClient(t, environment("other", true))).TriggerBuild(context.Background(), triggerInput())
		require.ErrorIs(t, err, build.ErrEnvironmentNotFound)
	})
	t.Run("namespace not ready is retryable", func(t *testing.T) {
		_, err := build.NewService(newClient(t, environment(testProject, false))).TriggerBuild(context.Background(), triggerInput())
		var notReady *build.NamespaceNotReadyError
		require.ErrorAs(t, err, &notReady)
	})
	t.Run("unknown application is not found", func(t *testing.T) {
		in := triggerInput()
		in.ApplicationID = testAppID
		_, err := build.NewService(newClient(t, environment(testProject, true))).TriggerBuild(context.Background(), in)
		require.ErrorIs(t, err, build.ErrApplicationNotFound)
	})
}

func TestService_GetBuild(t *testing.T) {
	c := newClient(t, environment(testProject, true), existingBuild("bld-aaaaaaaaaa", ""))
	svc := build.NewService(c)

	t.Run("returns the build", func(t *testing.T) {
		got, err := svc.GetBuild(context.Background(), testProject, testEnvID, "bld-aaaaaaaaaa")
		require.NoError(t, err)
		require.Equal(t, "bld-aaaaaaaaaa", got.Name)
	})
	t.Run("unknown build is not found", func(t *testing.T) {
		_, err := svc.GetBuild(context.Background(), testProject, testEnvID, "bld-zzzzzzzzzz")
		require.ErrorIs(t, err, build.ErrBuildNotFound)
	})
	t.Run("another project's environment looks like a missing build", func(t *testing.T) {
		_, err := svc.GetBuild(context.Background(), "other", testEnvID, "bld-aaaaaaaaaa")
		require.ErrorIs(t, err, build.ErrBuildNotFound)
	})
	t.Run("malformed build id", func(t *testing.T) {
		_, err := svc.GetBuild(context.Background(), testProject, testEnvID, "x")
		require.ErrorIs(t, err, build.ErrInvalidArgument)
	})
	t.Run("malformed scope", func(t *testing.T) {
		_, err := svc.GetBuild(context.Background(), "", testEnvID, "bld-aaaaaaaaaa")
		require.ErrorIs(t, err, build.ErrInvalidArgument)
	})
}

func TestService_ListBuilds(t *testing.T) {
	c := newClient(t, environment(testProject, true),
		existingBuild("bld-cccccccccc", ""), existingBuild("bld-aaaaaaaaaa", testAppID), existingBuild("bld-bbbbbbbbbb", "app-bbbbbbbbbb"))
	svc := build.NewService(c)

	t.Run("pages in name order", func(t *testing.T) {
		first, next, err := svc.ListBuilds(context.Background(), testProject, testEnvID, "", 2, "")
		require.NoError(t, err)
		require.Equal(t, []string{"bld-aaaaaaaaaa", "bld-bbbbbbbbbb"}, names(first))
		require.NotEmpty(t, next)

		second, next, err := svc.ListBuilds(context.Background(), testProject, testEnvID, "", 2, next)
		require.NoError(t, err)
		require.Equal(t, []string{"bld-cccccccccc"}, names(second))
		require.Empty(t, next)
	})
	t.Run("filters by application", func(t *testing.T) {
		got, _, err := svc.ListBuilds(context.Background(), testProject, testEnvID, testAppID, 0, "")
		require.NoError(t, err)
		require.Equal(t, []string{"bld-aaaaaaaaaa"}, names(got))
	})
	t.Run("environment without a CRD has no builds", func(t *testing.T) {
		got, next, err := build.NewService(newClient(t)).ListBuilds(context.Background(), testProject, testEnvID, "", 0, "")
		require.NoError(t, err)
		require.Empty(t, got)
		require.Empty(t, next)
	})
	t.Run("another project's environment is not found", func(t *testing.T) {
		_, _, err := svc.ListBuilds(context.Background(), "other", testEnvID, "", 0, "")
		require.ErrorIs(t, err, build.ErrEnvironmentNotFound)
	})
	t.Run("malformed page token", func(t *testing.T) {
		_, _, err := svc.ListBuilds(context.Background(), testProject, testEnvID, "", 0, "!!")
		require.ErrorIs(t, err, build.ErrInvalidArgument)
	})
	t.Run("malformed application filter", func(t *testing.T) {
		_, _, err := svc.ListBuilds(context.Background(), testProject, testEnvID, "bad", 0, "")
		require.ErrorIs(t, err, build.ErrInvalidArgument)
	})
}

func names(bs []paasv1beta1.Build) []string {
	out := make([]string, len(bs))
	for i := range bs {
		out[i] = bs[i].Name
	}
	return out
}

func TestTriggerBuild_enforcesConfiguredMaxTimeout(t *testing.T) {
	svc := build.NewService(newClient(t, environment(testProject, true)), build.WithMaxTimeout(10*time.Minute))
	in := triggerInput()

	in.TimeoutSeconds = 601
	_, err := svc.TriggerBuild(context.Background(), in)
	require.ErrorIs(t, err, build.ErrInvalidArgument)

	in.TimeoutSeconds = 600
	_, err = svc.TriggerBuild(context.Background(), in)
	require.NoError(t, err)
}

func imageTrigger(image string) build.TriggerInput {
	in := triggerInput()
	in.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: image}
	in.Builder = ""
	return in
}

func TestService_TriggerBuild_ImageRegistryAllowList(t *testing.T) {
	allowed := []string{"registry.example.com", "localhost:5000", "docker.io"}
	tests := []struct {
		name  string
		image string
		ok    bool
	}{
		{"allowed registry with tag", "registry.example.com/p/web:1", true},
		{"allowed registry with digest", "registry.example.com/p/web@sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", true},
		{"allowed registry with port", "localhost:5000/p/web:1", true},
		{"docker hub shorthand resolves to docker.io", "nginx:1", true},
		{"registry not in list", "quay.io/p/web:1", false},
		{"port mismatch", "localhost:5001/p/web:1", false},
		{"allowed name as path of another registry", "evil.example.net/registry.example.com/web:1", false},
		{"allowed name as subdomain prefix", "registry.example.com.evil.net/web:1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := build.NewService(newClient(t, environment(testProject, true)), build.WithAllowedImageRegistries(allowed))

			_, err := svc.TriggerBuild(context.Background(), imageTrigger(tt.image))

			if tt.ok {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, build.ErrImageRegistryNotAllowed)
			require.ErrorIs(t, err, build.ErrInvalidArgument)
			require.ErrorContains(t, err, "ImageRegistryNotAllowed")
		})
	}
}

func TestService_TriggerBuild_ImageSourceRejectedWhenNoRegistryIsAllowed(t *testing.T) {
	svc := build.NewService(newClient(t, environment(testProject, true)))

	_, err := svc.TriggerBuild(context.Background(), imageTrigger("registry.example.com/p/web:1"))

	require.ErrorIs(t, err, build.ErrImageRegistryNotAllowed)
}

func TestService_TriggerBuild_MalformedImageReferenceIsInvalidNotDisallowed(t *testing.T) {
	svc := build.NewService(newClient(t, environment(testProject, true)), build.WithAllowedImageRegistries([]string{"registry.example.com"}))

	_, err := svc.TriggerBuild(context.Background(), imageTrigger("registry.example.com/UPPER case:1"))

	require.ErrorIs(t, err, build.ErrInvalidArgument)
	require.NotErrorIs(t, err, build.ErrImageRegistryNotAllowed)
}

func TestService_TriggerBuild_AllowListDoesNotAffectNonImageSources(t *testing.T) {
	svc := build.NewService(newClient(t, environment(testProject, true)))

	_, err := svc.TriggerBuild(context.Background(), triggerInput())

	require.NoError(t, err)
}

func inFlightBuild(name string, phase paasv1beta1.BuildPhase) *paasv1beta1.Build {
	b := existingBuild(name, "")
	b.Status.Phase = phase
	return b
}

func TestService_TriggerBuild_RejectsWhenQueuedAndRunningBuildsReachTheEnvironmentLimit(t *testing.T) {
	// Arrange
	c := newClient(t, environment(testProject, true),
		inFlightBuild("bld-a", ""), inFlightBuild("bld-b", paasv1beta1.BuildPhasePending), inFlightBuild("bld-c", paasv1beta1.BuildPhaseRunning))
	svc := build.NewService(c, build.WithMaxQueuedPerEnvironment(3))

	// Act
	_, err := svc.TriggerBuild(context.Background(), triggerInput())

	// Assert
	require.ErrorIs(t, err, build.ErrBuildQueueFull)
}

func TestService_TriggerBuild_IgnoresFinishedBuildsWhenCountingTheQueue(t *testing.T) {
	c := newClient(t, environment(testProject, true),
		inFlightBuild("bld-a", paasv1beta1.BuildPhaseSucceeded), inFlightBuild("bld-b", paasv1beta1.BuildPhaseFailed), inFlightBuild("bld-c", paasv1beta1.BuildPhaseRunning))
	svc := build.NewService(c, build.WithMaxQueuedPerEnvironment(2))

	_, err := svc.TriggerBuild(context.Background(), triggerInput())

	require.NoError(t, err)
}

func TestService_TriggerBuild_DefaultsToTwentyQueuedBuildsPerEnvironment(t *testing.T) {
	objs := []client.Object{environment(testProject, true)}
	for i := range 20 {
		objs = append(objs, inFlightBuild(fmt.Sprintf("bld-%02d", i), paasv1beta1.BuildPhasePending))
	}
	svc := build.NewService(newClient(t, objs...))

	_, err := svc.TriggerBuild(context.Background(), triggerInput())

	require.ErrorIs(t, err, build.ErrBuildQueueFull)
}

func TestService_TriggerBuild_OwnRegistryImageFromAnotherProjectMustBePinnedByDigest(t *testing.T) {
	digestRef := "@sha256:" + strings.Repeat("a", 64)
	tests := []struct {
		name    string
		image   string
		wantErr string
	}{
		{"own project repository", "registry.example.com/" + testProject + "/web:1", ""},
		{"own project nested repository by digest", "registry.example.com/" + testProject + "/a/b" + digestRef, ""},
		{"another project's repository by tag", "registry.example.com/other-project/web:1", "digest"},
		{"another project's repository by digest", "registry.example.com/other-project/web" + digestRef, ""},
		{"prefix that only shares the project id as a string prefix, by tag", "registry.example.com/" + testProject + "x/web:1", "digest"},
		{"repository directly under the registry", "registry.example.com/web:1", "<project_id>/<repository>"},
		{"external allowed registry is not scoped", "ghcr.io/other-project/web:1", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			svc := build.NewService(newClient(t, environment(testProject, true)),
				build.WithAllowedImageRegistries([]string{"registry.example.com", "ghcr.io"}),
				build.WithOwnRegistryHost("registry.example.com"))
			in := triggerInput()
			in.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: tc.image}
			in.Builder = ""

			// Act
			_, err := svc.TriggerBuild(context.Background(), in)

			// Assert
			if tc.wantErr != "" {
				require.ErrorIs(t, err, build.ErrInvalidArgument)
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func gitCredential(id, host string) *paasv1beta1.GitCredential {
	return &paasv1beta1.GitCredential{
		Name: id, Namespace: testNS,
		Spec: paasv1beta1.GitCredentialSpec{DisplayName: "pat", Type: paasv1beta1.GitCredentialHTTPSToken, Host: host, SecretRef: id},
	}
}

func TestService_TriggerBuild_WithAnExistingGitCredentialForTheURLHostCreatesTheBuild(t *testing.T) {
	// Arrange
	c := newClient(t, environment(testProject, true), gitCredential("gcr-aaaaaaaaaa", "example.com"))
	in := triggerInput()
	in.Source.Git.CredentialRef = "gcr-aaaaaaaaaa"

	// Act
	got, err := build.NewService(c).TriggerBuild(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "gcr-aaaaaaaaaa", got.Spec.Source.Git.CredentialRef)
}

func TestService_TriggerBuild_RefusesAGitCredentialThatDoesNotExistInTheEnvironment(t *testing.T) {
	// Arrange
	c := newClient(t, environment(testProject, true))
	in := triggerInput()
	in.Source.Git.CredentialRef = "gcr-aaaaaaaaaa"

	// Act
	_, err := build.NewService(c).TriggerBuild(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, build.ErrGitCredentialNotFound)
	var list paasv1beta1.BuildList
	require.NoError(t, c.List(context.Background(), &list))
	require.Empty(t, list.Items, "no Build may be left to fail later")
}

func TestService_TriggerBuild_RefusesAGitCredentialForAnotherHost(t *testing.T) {
	// Arrange
	c := newClient(t, environment(testProject, true), gitCredential("gcr-aaaaaaaaaa", "github.com"))
	in := triggerInput()
	in.Source.Git.CredentialRef = "gcr-aaaaaaaaaa"

	// Act
	_, err := build.NewService(c).TriggerBuild(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, build.ErrInvalidArgument)
	require.Contains(t, err.Error(), "github.com")
}

func TestService_TriggerBuild_StoresAValidContextDir(t *testing.T) {
	// Arrange
	c := newClient(t, environment(testProject, true))
	in := triggerInput()
	in.Source.Git.ContextDir = "services/api-v2"

	// Act
	got, err := build.NewService(c).TriggerBuild(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "services/api-v2", got.Spec.Source.Git.ContextDir)
}

func TestService_TriggerBuild_StoresAValidDockerfilePath(t *testing.T) {
	// Arrange
	c := newClient(t, environment(testProject, true))
	in := triggerInput()
	in.Builder = paasv1beta1.BuilderBuildKit
	in.Source.Git.DockerfilePath = "deploy/Dockerfile.api"

	// Act
	got, err := build.NewService(c).TriggerBuild(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "deploy/Dockerfile.api", got.Spec.Source.Git.DockerfilePath)
}
