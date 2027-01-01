package e2e

import (
	"context"
	"testing"
	"uuid"

	"github.com/stretchr/testify/require"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	"github.com/lon9/minerva/services/build"
	"github.com/lon9/minerva/services/function"
	"github.com/lon9/minerva/services/orchestrator"
)

// staticEnvironments answers Project Service's GetEnvironment for one Environment.
type staticEnvironments struct{ info envensure.Info }

func (d staticEnvironments) GetEnvironment(_ context.Context, projectID, environmentID string) (envensure.Info, error) {
	if projectID != d.info.ProjectID || environmentID != d.info.ID {
		return envensure.Info{}, envensure.ErrEnvironmentNotFound
	}
	return d.info, nil
}

func inlineDeployInput(projectID, environmentID, functionID string, files ...*buildv1.InlineFile) function.DeployInput {
	return function.DeployInput{
		ProjectID: projectID, EnvironmentID: environmentID, FunctionID: functionID,
		Source:     &buildv1.BuildSource{Source: &buildv1.BuildSource_Inline{Inline: &buildv1.InlineSource{Files: files}}},
		EntryPoint: "hello", Runtime: "nodejs",
	}
}

// markBuildSucceeded plays the build-controller: the Build Pod is not run here.
func markBuildSucceeded(t *testing.T, kube client.Client, key types.NamespacedName) {
	t.Helper()
	ctx := context.Background()
	var b paasv1beta1.Build
	require.NoError(t, kube.Get(ctx, key, &b))
	b.Status.Phase = paasv1beta1.BuildPhaseSucceeded
	b.Status.ImageRef = "registry.test/hello@sha256:0123456789abcdef"
	require.NoError(t, kube.Status().Update(ctx, &b))
}

// functionInlineHarness is a real kube-apiserver with the real CRDs, a
// namespace bootstrapped by the real Orchestrator Environment reconciler, and
// the Function Service wired to the real Build Service.
type functionInlineHarness struct {
	kube          client.Client
	svc           *function.Service
	namespace     string
	projectID     string
	environmentID string
	functionID    string
}

func newFunctionInlineHarness(t *testing.T) *functionInlineHarness {
	t.Helper()
	ctx := context.Background()
	kube := startEnvironmentEnvtest(t)
	projectID, environmentID := uuid.New().String(), uuid.New().String()
	env := &paasv1beta1.Environment{
		Name: paasv1beta1.NamespaceName(environmentID),
		Spec: paasv1beta1.EnvironmentSpec{ProjectID: projectID, EnvironmentID: environmentID},
	}
	require.NoError(t, kube.Create(ctx, env))
	reconciler := &orchestrator.EnvironmentReconciler{Client: kube, Config: orchestratorConfig()}
	_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(env)})
	require.NoError(t, err)
	require.NoError(t, kube.Get(ctx, client.ObjectKeyFromObject(env), env))
	require.True(t, apimeta.IsStatusConditionTrue(env.Status.Conditions, paasv1beta1.ConditionNamespaceReady))

	dir := staticEnvironments{info: envensure.Info{ID: environmentID, ProjectID: projectID, Name: "Prod"}}
	svc := function.NewService(kube, dir, function.WithBuildTrigger(build.NewService(kube)))
	fn, err := svc.CreateFunction(ctx, function.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, Name: "hello",
		Settings: function.Settings{DisplayName: "hello"},
	})
	require.NoError(t, err)
	return &functionInlineHarness{kube: kube, svc: svc, namespace: env.Name, projectID: projectID, environmentID: environmentID, functionID: fn.Name}
}

// TestFunctionInlineSource_DeployBecomesAVersionAndItsSourceCanBeRead drives
// ADR-0114 against a real kube-apiserver with the real Build CRD (so its
// OpenAPI/CEL rules apply): DeployFunction(inline) creates a Build carrying the
// files, the Deployer turns the succeeded Build into the active
// FunctionVersion, and GetFunctionSource returns the same files for it.
func TestFunctionInlineSource_DeployBecomesAVersionAndItsSourceCanBeRead(t *testing.T) {
	// Arrange
	ctx := context.Background()
	h := newFunctionInlineHarness(t)
	files := []*buildv1.InlineFile{
		{Path: "index.js", Content: "exports.hello = (req, res) => res.send('hi')"},
		{Path: "lib/util.js", Content: "module.exports = {}"},
	}

	// Act
	deployed, err := h.svc.DeployFunction(ctx, inlineDeployInput(h.projectID, h.environmentID, h.functionID, files...))
	require.NoError(t, err)
	buildKey := types.NamespacedName{Namespace: h.namespace, Name: deployed.BuildID}
	markBuildSucceeded(t, h.kube, buildKey)
	require.NoError(t, function.NewDeployer(h.kube).DeployFromBuild(ctx, buildKey))
	got, err := h.svc.GetFunctionSource(ctx, h.projectID, h.environmentID, h.functionID, "")

	// Assert
	require.NoError(t, err)
	var stored paasv1beta1.Build
	require.NoError(t, h.kube.Get(ctx, buildKey, &stored))
	require.Equal(t, paasv1beta1.BuildSourceInline, stored.Spec.Source.Type)
	var active paasv1beta1.Function
	require.NoError(t, h.kube.Get(ctx, types.NamespacedName{Namespace: h.namespace, Name: h.functionID}, &active))
	require.NotEmpty(t, active.Spec.ActiveVersionRef)
	require.Equal(t, function.SourceResult{
		VersionID: active.Spec.ActiveVersionRef, Runtime: "nodejs", EntryPoint: "hello",
		Files: []paasv1beta1.InlineFile{
			{Path: "index.js", Content: "exports.hello = (req, res) => res.send('hi')"},
			{Path: "lib/util.js", Content: "module.exports = {}"},
		},
	}, got)
}

// TestFunctionInlineSource_UnsafePathCreatesNoBuild checks that a path escaping
// the workspace is refused before any Build exists.
func TestFunctionInlineSource_UnsafePathCreatesNoBuild(t *testing.T) {
	// Arrange
	ctx := context.Background()
	h := newFunctionInlineHarness(t)

	// Act
	_, err := h.svc.DeployFunction(ctx, inlineDeployInput(h.projectID, h.environmentID, h.functionID,
		&buildv1.InlineFile{Path: "../escape.js", Content: "x"}))

	// Assert
	require.ErrorIs(t, err, function.ErrInvalidArgument)
	var builds paasv1beta1.BuildList
	require.NoError(t, h.kube.List(ctx, &builds, client.InNamespace(h.namespace)))
	require.Empty(t, builds.Items)
}
