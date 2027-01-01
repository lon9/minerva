package e2e

import (
	"context"
	"os"
	"testing"
	"uuid"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	projectdbtest "github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/application/webhook"
	"github.com/lon9/minerva/services/orchestrator"
	"github.com/lon9/minerva/services/orchestrator/orchestratortest"
)

const webhookSecretNamespace = "platform-webhooks"

// quotaRepoReserver lets EnvironmentDeleter return units straight to Project
// Service's real project_quotas table, without the gRPC hop.
type quotaRepoReserver struct{ quotas *projectrepo.QuotaRepository }

func (r quotaRepoReserver) ReserveFunctions(ctx context.Context, projectID string, delta int) error {
	_, err := r.quotas.Reserve(ctx, projectID, projectrepo.QuotaKindFunction, delta)
	return err
}

func (r quotaRepoReserver) ReserveApplications(ctx context.Context, projectID string, delta int) error {
	_, err := r.quotas.Reserve(ctx, projectID, projectrepo.QuotaKindApplication, delta)
	return err
}

func startEnvironmentEnvtest(t *testing.T) client.Client {
	t.Helper()
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set; fetch with setup-envtest")
	}
	env := &envtest.Environment{CRDDirectoryPaths: []string{"../config/crd/bases"}, ErrorIfCRDPathMissing: true}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })

	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	// The Orchestrator readies no Environment in a cluster without the isolation policies (IMP-13).
	orchestratortest.InstallIsolationPolicies(t, c, orchestrator.IsolationPolicies)
	return c
}

func orchestratorConfig() orchestrator.Config {
	return orchestrator.Config{
		TraefikNamespace:         "traefik",
		StorageNamespace:         "storage",
		StoragePodLabels:         map[string]string{"app": "seaweedfs-s3"},
		StoragePort:              8333,
		GatewayPort:              443,
		PodSecurityVersion:       "v1.34",
		EgressDenyCIDRs:          []string{"10.244.0.0/16", "fd00:10::/64"},
		DefaultQuota:             orchestrator.DefaultQuota(),
		WorkloadIdentityAudience: "minerva-platform",
		AppsBaseDomain:           "apps.example.com",
		SecretReaders:            orchestratortest.SecretReaders(orchestrator.SecretReaderServices),
	}
}

// environmentCascadeHarness is a real kube-apiserver with the Orchestrator's
// Environment finalizer, the webhook secret store and Project Service's real
// quota table.
type environmentCascadeHarness struct {
	kube       client.Client
	secrets    *webhook.SecretStore
	quotas     *projectrepo.QuotaRepository
	projects   *projectrepo.ProjectRepository
	reconciler *orchestrator.EnvironmentReconciler
	deleter    *application.EnvironmentDeleter
}

func newEnvironmentCascadeHarness(t *testing.T) *environmentCascadeHarness {
	t.Helper()
	kube := startEnvironmentEnvtest(t)
	require.NoError(t, kube.Create(context.Background(), &corev1.Namespace{Name: webhookSecretNamespace}))
	secrets := webhook.NewSecretStore(kube, webhookSecretNamespace)
	projectPool := projectdbtest.NewPostgres(t)
	quotas := projectrepo.NewQuotaRepository(projectPool)
	return &environmentCascadeHarness{
		kube:       kube,
		secrets:    secrets,
		quotas:     quotas,
		projects:   projectrepo.NewProjectRepository(projectPool),
		reconciler: &orchestrator.EnvironmentReconciler{Client: kube, Config: orchestratorConfig()},
		deleter: application.NewEnvironmentDeleter(kube,
			application.WithEnvironmentQuota(quotaRepoReserver{quotas: quotas}),
			application.WithEnvironmentFunctionQuota(quotaRepoReserver{quotas: quotas}),
			application.WithEnvironmentWebhookSecrets(secrets)),
	}
}

func (h *environmentCascadeHarness) newProject(t *testing.T, name string) string {
	t.Helper()
	created, err := h.projects.Create(context.Background(), name, "creator", "org-1")
	require.NoError(t, err)
	return created.ID
}

// reconcile runs the Orchestrator's Environment reconciler once.
func (h *environmentCascadeHarness) reconcile(t *testing.T, env *paasv1beta1.Environment) {
	t.Helper()
	_, err := h.reconciler.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKeyFromObject(env)})
	require.NoError(t, err)
}

// finishNamespaceTermination stands in for the namespace controller envtest
// lacks: it clears the "kubernetes" finalizer of every Namespace that is being
// deleted, so the API server removes it as a real cluster would.
func (h *environmentCascadeHarness) finishNamespaceTermination(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	var namespaces corev1.NamespaceList
	require.NoError(t, h.kube.List(ctx, &namespaces))
	for i := range namespaces.Items {
		ns := &namespaces.Items[i]
		if ns.DeletionTimestamp.IsZero() {
			continue
		}
		ns.Spec.Finalizers = nil
		require.NoError(t, h.kube.SubResource("finalize").Update(ctx, ns))
	}
}

// bootstrap creates an Environment of the project with the given number of
// Applications, a webhook secret for each, and one reserved quota unit for each.
func (h *environmentCascadeHarness) bootstrap(t *testing.T, projectID string, applicationCount int) (*paasv1beta1.Environment, []string) {
	t.Helper()
	ctx := context.Background()
	id := uuid.New().String()
	env := &paasv1beta1.Environment{
		Name:   paasv1beta1.NamespaceName(id),
		Labels: map[string]string{paasv1beta1.LabelProjectID: projectID},
		Spec:   paasv1beta1.EnvironmentSpec{ProjectID: projectID, EnvironmentID: id},
	}
	require.NoError(t, h.kube.Create(ctx, env))
	h.reconcile(t, env)
	var appIDs []string
	for range applicationCount {
		appID := uuid.New().String()
		require.NoError(t, h.kube.Create(ctx, &paasv1beta1.Application{
			Name: appID, Namespace: paasv1beta1.NamespaceName(id),
			Spec: paasv1beta1.ApplicationSpec{Name: "web", DisplayName: "web"},
		}))
		_, err := h.secrets.Rotate(ctx, appID)
		require.NoError(t, err)
		_, err = h.quotas.Reserve(ctx, projectID, projectrepo.QuotaKindApplication, 1)
		require.NoError(t, err)
		appIDs = append(appIDs, appID)
	}
	return env, appIDs
}

// requireReclaimed asserts everything the deletion of env must have released.
func (h *environmentCascadeHarness) requireReclaimed(t *testing.T, env *paasv1beta1.Environment, appIDs []string) {
	t.Helper()
	ctx := context.Background()
	var gone paasv1beta1.Environment
	require.True(t, apierrors.IsNotFound(h.kube.Get(ctx, client.ObjectKeyFromObject(env), &gone)), "Environment CRD must be released")
	var ns corev1.Namespace
	err := h.kube.Get(ctx, client.ObjectKey{Name: paasv1beta1.NamespaceName(env.Spec.EnvironmentID)}, &ns)
	// envtest runs no namespace controller, so the Namespace stays Terminating.
	require.True(t, apierrors.IsNotFound(err) || !ns.DeletionTimestamp.IsZero(), "Namespace must be handed to the garbage collector")
	for _, appID := range appIDs {
		_, err := h.secrets.WebhookSecret(ctx, appID)
		require.ErrorIs(t, err, webhook.ErrSecretNotFound, "webhook secret of a deleted Environment's Application must be gone")
	}
}

// requireUntouched asserts env, its webhook secrets and its Namespace are intact.
func (h *environmentCascadeHarness) requireUntouched(t *testing.T, env *paasv1beta1.Environment, appIDs []string) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, h.kube.Get(ctx, client.ObjectKeyFromObject(env), &paasv1beta1.Environment{}))
	var ns corev1.Namespace
	require.NoError(t, h.kube.Get(ctx, client.ObjectKey{Name: paasv1beta1.NamespaceName(env.Spec.EnvironmentID)}, &ns))
	require.True(t, ns.DeletionTimestamp.IsZero(), "an untouched Environment's Namespace must not be deleted")
	for _, appID := range appIDs {
		_, err := h.secrets.WebhookSecret(ctx, appID)
		require.NoError(t, err, "an untouched Environment's webhook secret must stay")
	}
}

func (h *environmentCascadeHarness) reserved(t *testing.T, projectID string) int {
	t.Helper()
	n, err := h.quotas.Reserved(context.Background(), projectID, projectrepo.QuotaKindApplication)
	require.NoError(t, err)
	return n
}

// TestEnvironmentDeletionCascade_ReclaimsNamespaceWebhookSecretsAndQuota drives
// a real kube-apiserver and Project Service's real quota table through
// application's EnvironmentDeleter and the Orchestrator's finalizer: deleting
// one Environment must hand its Namespace to the garbage collector, remove the
// webhook secrets of its Applications (which live outside the Namespace) and
// return their quota units, while a sibling Environment and its secret stay.
func TestEnvironmentDeletionCascade_ReclaimsNamespaceWebhookSecretsAndQuota(t *testing.T) {
	// Arrange
	ctx := context.Background()
	h := newEnvironmentCascadeHarness(t)
	projectID := h.newProject(t, "env-cascade-e2e")
	doomed, doomedApps := h.bootstrap(t, projectID, 2)
	sibling, siblingApps := h.bootstrap(t, projectID, 1)

	// Act
	require.NoError(t, h.deleter.DeleteEnvironment(ctx, projectID, doomed.Spec.EnvironmentID))
	h.reconcile(t, doomed) // the Orchestrator's finalizer

	// Assert
	h.requireReclaimed(t, doomed, doomedApps)
	require.Equal(t, len(siblingApps), h.reserved(t, projectID), "only the deleted Environment's units are returned")
	h.requireUntouched(t, sibling, siblingApps)
}

// TestProjectDeletionCascade_ApplicationServiceReclaimsEveryEnvironmentOfTheProject
// runs the Application Service's OnProjectDeleted step against a real
// kube-apiserver: every Environment of the Project goes (Namespace, webhook
// secrets, quota units), another Project's Environment is untouched, and the
// step reports done only once the Environments are gone.
func TestProjectDeletionCascade_ApplicationServiceReclaimsEveryEnvironmentOfTheProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	h := newEnvironmentCascadeHarness(t)
	doomedProject := h.newProject(t, "project-cascade-e2e")
	otherProject := h.newProject(t, "project-cascade-other")
	first, firstApps := h.bootstrap(t, doomedProject, 2)
	second, secondApps := h.bootstrap(t, doomedProject, 1)
	other, otherApps := h.bootstrap(t, otherProject, 1)
	projectDeleter := application.NewProjectEnvironmentDeleter(h.kube, h.deleter)

	// Act
	foundFirstPass, err := projectDeleter.DeleteProjectEnvironments(ctx, doomedProject)
	require.NoError(t, err)
	h.reconcile(t, first)
	h.reconcile(t, second)
	// The step keeps reporting while a Namespace is still terminating (ADR-0074),
	// so let the (absent) namespace controller finish before the second pass.
	h.finishNamespaceTermination(t)
	foundSecondPass, err := projectDeleter.DeleteProjectEnvironments(ctx, doomedProject)
	require.NoError(t, err)

	// Assert
	require.Equal(t, 2, foundFirstPass, "both Environments are found and deleted")
	require.Zero(t, foundSecondPass, "nothing is left once the finalizers ran, so the step can report DONE")
	h.requireReclaimed(t, first, firstApps)
	h.requireReclaimed(t, second, secondApps)
	require.Zero(t, h.reserved(t, doomedProject), "every unit of the deleted Project is returned")
	h.requireUntouched(t, other, otherApps)
	require.Equal(t, len(otherApps), h.reserved(t, otherProject), "another Project's units stay reserved")
}

// TestEnvironmentDeletionCascade_ReturnsFunctionQuotaUnits: Functions go down
// with the Namespace like Applications, and Function Service has no deletion
// hook, so the Environment deleter must return their units to the real table.
func TestEnvironmentDeletionCascade_ReturnsFunctionQuotaUnits(t *testing.T) {
	// Arrange
	ctx := context.Background()
	h := newEnvironmentCascadeHarness(t)
	projectID := h.newProject(t, "env-cascade-functions-e2e")
	doomed, _ := h.bootstrap(t, projectID, 0)
	sibling, _ := h.bootstrap(t, projectID, 0)
	for _, env := range []*paasv1beta1.Environment{doomed, doomed, sibling} {
		require.NoError(t, h.kube.Create(ctx, &paasv1beta1.Function{
			Name: uuid.New().String(), Namespace: paasv1beta1.NamespaceName(env.Spec.EnvironmentID),
			Spec: paasv1beta1.FunctionSpec{DisplayName: "fn", Name: "fn"},
		}))
		_, err := h.quotas.Reserve(ctx, projectID, projectrepo.QuotaKindFunction, 1)
		require.NoError(t, err)
	}

	// Act
	require.NoError(t, h.deleter.DeleteEnvironment(ctx, projectID, doomed.Spec.EnvironmentID))
	h.reconcile(t, doomed)

	// Assert
	reserved, err := h.quotas.Reserved(ctx, projectID, projectrepo.QuotaKindFunction)
	require.NoError(t, err)
	require.Equal(t, 1, reserved, "only the sibling Environment's Function stays reserved")
}

// TestEnvironmentDeletionCascade_RefusesWhileAProtectedDatabaseRemains (TST-02):
// the Namespace deletion would take a Database down without passing Database
// Service's DeleteDatabase, so the deleter must refuse first and leave the
// Environment, its Namespace and its quota untouched. Once the protection is
// lifted the same call goes through.
func TestEnvironmentDeletionCascade_RefusesWhileAProtectedDatabaseRemains(t *testing.T) {
	// Arrange
	ctx := context.Background()
	h := newEnvironmentCascadeHarness(t)
	projectID := h.newProject(t, "env-protected-db-e2e")
	env, appIDs := h.bootstrap(t, projectID, 1)
	db := &paasv1beta1.Database{
		Name: "db-" + uuid.New().String()[:10], Namespace: paasv1beta1.NamespaceName(env.Spec.EnvironmentID),
		Spec: paasv1beta1.DatabaseSpec{Name: "orders", DisplayName: "orders", Version: "17", Plan: paasv1beta1.DatabasePlanSmall, StorageGB: 20, DeletionProtection: true},
	}
	require.NoError(t, h.kube.Create(ctx, db))

	// Act
	err := h.deleter.DeleteEnvironment(ctx, projectID, env.Spec.EnvironmentID)

	// Assert: refused, nothing was touched
	require.ErrorIs(t, err, application.ErrEnvironmentHasProtectedDatabase)
	h.requireUntouched(t, env, appIDs)
	require.Equal(t, 1, h.reserved(t, projectID))

	// Act: lift the protection and retry
	db.Spec.DeletionProtection = false
	require.NoError(t, h.kube.Update(ctx, db))
	require.NoError(t, h.deleter.DeleteEnvironment(ctx, projectID, env.Spec.EnvironmentID))
	h.reconcile(t, env)

	// Assert
	h.requireReclaimed(t, env, appIDs)
}
