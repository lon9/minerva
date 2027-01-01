package config_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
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
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/services/config"
)

const (
	testProject = "proj-1"
	testEnvID   = "env-uuid-1"
	testNS      = "env-env-uuid-1"
)

type fakeDirectory struct{}

func (fakeDirectory) GetEnvironment(_ context.Context, projectID, environmentID string) (envensure.Info, error) {
	if projectID != testProject || environmentID != testEnvID {
		return envensure.Info{}, envensure.ErrEnvironmentNotFound
	}
	return envensure.Info{ID: testEnvID, ProjectID: testProject, Name: "Production"}, nil
}

// fakeSecretStore records what would be written to the SecretStore.
type fakeSecretStore struct {
	mu        sync.Mutex
	secrets   map[config.SecretRef]map[string]string
	createdAt map[config.SecretRef]time.Time
	putErr    error
	deleteErr error
	// deleteErrFor fails Delete for these refs only.
	deleteErrFor map[config.SecretRef]error
	// listed records the namespaces List was called for, in order.
	listed []string
}

func newSecretStore() *fakeSecretStore {
	return &fakeSecretStore{secrets: map[config.SecretRef]map[string]string{}, createdAt: map[config.SecretRef]time.Time{}}
}

func (f *fakeSecretStore) Put(_ context.Context, ref config.SecretRef, values map[string]string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.putErr != nil {
		return f.putErr
	}
	if _, ok := f.secrets[ref]; ok {
		return config.ErrSecretExists
	}
	f.secrets[ref] = values
	return nil
}

func (f *fakeSecretStore) Delete(_ context.Context, ref config.SecretRef) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteErr != nil {
		return f.deleteErr
	}
	if err := f.deleteErrFor[ref]; err != nil {
		return err
	}
	delete(f.secrets, ref)
	delete(f.createdAt, ref)
	return nil
}

func (f *fakeSecretStore) List(_ context.Context, namespace string) ([]config.StoredSecret, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listed = append(f.listed, namespace)
	var out []config.StoredSecret
	for ref := range f.secrets {
		if ref.Namespace == namespace {
			out = append(out, config.StoredSecret{Ref: ref, CreatedAt: f.createdAt[ref]})
		}
	}
	return out, nil
}

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Environment{}).Build()
}

func readyEnvironment(projectID string) *paasv1beta1.Environment {
	env := &paasv1beta1.Environment{
		Name: testNS,
		Spec: paasv1beta1.EnvironmentSpec{ProjectID: projectID, EnvironmentID: testEnvID},
	}
	apimeta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{Type: paasv1beta1.ConditionNamespaceReady, Status: metav1.ConditionTrue, Reason: "Ready"})
	return env
}

func existingRevision(configName string, revision int32) *paasv1beta1.ConfigRevision {
	return &paasv1beta1.ConfigRevision{
		Name: paasv1beta1.ConfigRevisionName(configName, revision), Namespace: testNS,
		Labels: map[string]string{
			paasv1beta1.LabelConfigName: configName, paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: testEnvID,
		},
		Spec: paasv1beta1.ConfigRevisionSpec{ConfigName: configName, Revision: revision, Data: map[string]string{"A": "1"}},
	}
}

func newService(c client.Client, store config.SecretStore) *config.Service {
	return config.NewService(c, fakeDirectory{}, store, config.WithSecretAccessor(&fakeSecretAccessor{values: map[string]string{"s/1": "v"}}))
}

func createInput(configName string) config.CreateInput {
	return config.CreateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, ConfigName: configName,
		Data:          map[string]string{"LOG_LEVEL": "info"},
		Authorization: testAuthorization,
	}
}

func TestCreateConfigRevision_StartsAtRevisionOneAndStoresNonSecretDataInTheCRD(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	svc := newService(c, newSecretStore())

	// Act
	got, err := svc.CreateConfigRevision(context.Background(), createInput("app-settings"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "app-settings-1", got.Name)
	require.Equal(t, testNS, got.Namespace)
	require.Equal(t, int32(1), got.Spec.Revision)
	require.Equal(t, "app-settings", got.Spec.ConfigName)
	require.Equal(t, map[string]string{"LOG_LEVEL": "info"}, got.Spec.Data)
	require.Empty(t, got.Spec.SecretName)
	require.Equal(t, "app-settings", got.Labels[paasv1beta1.LabelConfigName])
	require.Equal(t, testProject, got.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, testEnvID, got.Labels[paasv1beta1.LabelEnvironmentID])
	var stored paasv1beta1.ConfigRevision
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: "app-settings-1"}, &stored))
}

func TestCreateConfigRevision_AssignsNextRevisionAfterTheLatest(t *testing.T) {
	// Arrange: revision 2 is missing (deleted); the next one must follow the highest, not fill the gap.
	c := newClient(t, readyEnvironment(testProject), existingRevision("app", 1), existingRevision("app", 3), existingRevision("other", 7))
	svc := newService(c, newSecretStore())

	// Act
	got, err := svc.CreateConfigRevision(context.Background(), createInput("app"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, int32(4), got.Spec.Revision)
	require.Equal(t, "app-4", got.Name)
}

func TestCreateConfigRevision_DeletesTheSecretWhenTheCRDCannotBeCreated(t *testing.T) {
	// Arrange: a revision with the same name appears between the revision lookup and the Create.
	store := newSecretStore()
	c := newClient(t, readyEnvironment(testProject))
	racing := &racingClient{Client: c, onCreate: func(ctx context.Context, cl client.Client, obj client.Object) {
		if rev, ok := obj.(*paasv1beta1.ConfigRevision); ok {
			_ = cl.Create(ctx, existingRevision(rev.Spec.ConfigName, rev.Spec.Revision))
		}
	}}
	svc := newService(racing, store)
	in := createInput("app")
	in.SecretRefs = []paasv1beta1.SecretRef{secretRef("K", "s", 1)}

	// Act
	_, err := svc.CreateConfigRevision(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, config.ErrConflict)
	require.Empty(t, store.secrets, "a secret without a ConfigRevision must not be left behind")
}

// racingClient lets a test interleave another writer just before a Create.
type racingClient struct {
	client.Client
	onCreate func(context.Context, client.Client, client.Object)
}

func (r *racingClient) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	if r.onCreate != nil {
		r.onCreate(ctx, r.Client, obj)
	}
	return r.Client.Create(ctx, obj, opts...)
}

func TestCreateConfigRevision_ReturnsConflictWhenAFreshSecretAlreadyExists(t *testing.T) {
	// Arrange: a Secret written moments ago may belong to a Create that is still in flight.
	store := newSecretStore()
	ref := config.SecretRef{Namespace: testNS, Name: "cfg-app-1"}
	store.secrets[ref] = map[string]string{"old": "x"}
	store.createdAt[ref] = time.Now()
	svc := newService(newClient(t, readyEnvironment(testProject)), store)
	in := createInput("app")
	in.SecretRefs = []paasv1beta1.SecretRef{secretRef("K", "s", 1)}

	// Act
	_, err := svc.CreateConfigRevision(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, config.ErrConflict)
	require.Equal(t, map[string]string{"old": "x"}, store.secrets[ref], "a fresh secret must not be overwritten or removed")
}

func TestCreateConfigRevision_ReusesAnOrphanedSecretLeftByAnInterruptedCreate(t *testing.T) {
	// Arrange: the Secret was written, then the process stopped before the CRD (REL-022). No
	// ConfigRevision points at it, so nobody has seen it and the retry may take the name.
	store := newSecretStore()
	ref := config.SecretRef{Namespace: testNS, Name: "cfg-app-1"}
	store.secrets[ref] = map[string]string{"old": "x"}
	store.createdAt[ref] = time.Now().Add(-10 * time.Minute)
	c := newClient(t, readyEnvironment(testProject))
	svc := newService(c, store)
	in := createInput("app")
	in.SecretRefs = []paasv1beta1.SecretRef{secretRef("K", "s", 1)}

	// Act
	rev, err := svc.CreateConfigRevision(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, int32(1), rev.Spec.Revision)
	require.Equal(t, map[string]string{"K": "v"}, store.secrets[ref], "the orphan is replaced by the new values")
	var got paasv1beta1.ConfigRevision
	require.NoError(t, c.Get(context.Background(), client.ObjectKey{Namespace: testNS, Name: rev.Name}, &got))
}

func TestCreateConfigRevision_CreatesEnvironmentCRDAndReportsNamespaceNotReady(t *testing.T) {
	// Arrange
	c := newClient(t)
	svc := newService(c, newSecretStore())

	// Act
	_, err := svc.CreateConfigRevision(context.Background(), createInput("app"))

	// Assert
	var notReady *envensure.NamespaceNotReadyError
	require.ErrorAs(t, err, &notReady)
	var env paasv1beta1.Environment
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: testNS}, &env))
}

func TestCreateConfigRevision_ReturnsEnvironmentNotFoundForUnknownEnvironment(t *testing.T) {
	svc := newService(newClient(t), newSecretStore())
	in := createInput("app")
	in.EnvironmentID = "env-unknown"

	_, err := svc.CreateConfigRevision(context.Background(), in)

	require.ErrorIs(t, err, envensure.ErrEnvironmentNotFound)
}

func TestCreateConfigRevision_RejectsInvalidInput(t *testing.T) {
	longValue := strings.Repeat("x", 600*1024)
	manyKeys := map[string]string{}
	for i := range 300 {
		manyKeys[fmt.Sprintf("K%d", i)] = "v"
	}
	tests := map[string]func(*config.CreateInput){
		"empty project":           func(in *config.CreateInput) { in.ProjectID = "" },
		"malformed environment":   func(in *config.CreateInput) { in.EnvironmentID = "../etc" },
		"empty config name":       func(in *config.CreateInput) { in.ConfigName = "" },
		"uppercase config name":   func(in *config.CreateInput) { in.ConfigName = "App" },
		"config name too long":    func(in *config.CreateInput) { in.ConfigName = strings.Repeat("a", 41) },
		"nothing to store":        func(in *config.CreateInput) { in.Data = nil },
		"data key not identifier": func(in *config.CreateInput) { in.Data = map[string]string{"1BAD": "v"} },
		"data key with dash":      func(in *config.CreateInput) { in.Data = map[string]string{"A-B": "v"} },
		"reserved data key":       func(in *config.CreateInput) { in.Data = map[string]string{"MINERVA_API_URL": "v"} },
		"too many keys":           func(in *config.CreateInput) { in.Data = manyKeys },
		"too large":               func(in *config.CreateInput) { in.Data = map[string]string{"K": longValue} },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			svc := newService(newClient(t, readyEnvironment(testProject)), newSecretStore())
			in := createInput("app")
			mutate(&in)

			// Act
			_, err := svc.CreateConfigRevision(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, config.ErrInvalidArgument)
		})
	}
}

func TestGetConfigRevision_ReturnsTheRevisionAndHidesForeignEnvironments(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingRevision("app", 1))
	svc := newService(c, newSecretStore())

	// Act
	got, err := svc.GetConfigRevision(context.Background(), testProject, testEnvID, "app-1")
	_, foreign := svc.GetConfigRevision(context.Background(), "other-project", testEnvID, "app-1")
	_, missing := svc.GetConfigRevision(context.Background(), testProject, testEnvID, "app-9")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "app-1", got.Name)
	require.ErrorIs(t, foreign, config.ErrConfigRevisionNotFound)
	require.ErrorIs(t, missing, config.ErrConfigRevisionNotFound)
}

func TestListConfigRevisions_FiltersByConfigNameAndPagesInNameOrder(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject),
		existingRevision("app", 1), existingRevision("app", 2), existingRevision("app", 3), existingRevision("other", 1))
	svc := newService(c, newSecretStore())

	// Act
	page1, next, err := svc.ListConfigRevisions(context.Background(), testProject, testEnvID, "app", 2, "")
	require.NoError(t, err)
	page2, next2, err := svc.ListConfigRevisions(context.Background(), testProject, testEnvID, "app", 2, next)
	require.NoError(t, err)
	all, _, err := svc.ListConfigRevisions(context.Background(), testProject, testEnvID, "", 0, "")
	require.NoError(t, err)

	// Assert
	require.Equal(t, []string{"app-1", "app-2"}, names(page1))
	require.NotEmpty(t, next)
	require.Equal(t, []string{"app-3"}, names(page2))
	require.Empty(t, next2)
	require.Len(t, all, 4)
}

func TestListConfigRevisions_IsEmptyBeforeTheEnvironmentExists(t *testing.T) {
	svc := newService(newClient(t), newSecretStore())

	got, next, err := svc.ListConfigRevisions(context.Background(), testProject, testEnvID, "", 0, "")

	require.NoError(t, err)
	require.Empty(t, got)
	require.Empty(t, next)
}

func TestListConfigRevisions_RejectsMalformedPageToken(t *testing.T) {
	svc := newService(newClient(t, readyEnvironment(testProject)), newSecretStore())

	_, _, err := svc.ListConfigRevisions(context.Background(), testProject, testEnvID, "", 0, "!!!")

	require.ErrorIs(t, err, config.ErrInvalidArgument)
}

func names(revs []paasv1beta1.ConfigRevision) []string {
	out := make([]string, len(revs))
	for i := range revs {
		out[i] = revs[i].Name
	}
	return out
}

func releaseReferencing(name, configRef string) *paasv1beta1.Release {
	return &paasv1beta1.Release{
		Name: name, Namespace: testNS,
		Spec: paasv1beta1.ReleaseSpec{ConfigRef: configRef},
	}
}

func TestDeleteConfigRevision_DeletesTheRevisionAndItsSecret(t *testing.T) {
	// Arrange
	store := newSecretStore()
	rev := existingRevision("app", 1)
	rev.Spec.SecretName = "cfg-app-1"
	store.secrets[config.SecretRef{Namespace: testNS, Name: "cfg-app-1"}] = map[string]string{"K": "v"}
	c := newClient(t, readyEnvironment(testProject), rev)
	svc := newService(c, store)

	// Act
	deleted, err := svc.DeleteConfigRevision(context.Background(), testProject, testEnvID, "app-1")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "app-1", deleted.Name, "the deleted revision is returned for the audit trail")
	require.Empty(t, store.secrets)
	var gone paasv1beta1.ConfigRevision
	require.True(t, isNotFound(c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: "app-1"}, &gone)))
}

func TestDeleteConfigRevision_RefusesWhileAReleaseReferencesIt(t *testing.T) {
	// Arrange
	store := newSecretStore()
	rev := existingRevision("app", 1)
	rev.Spec.SecretName = "cfg-app-1"
	store.secrets[config.SecretRef{Namespace: testNS, Name: "cfg-app-1"}] = map[string]string{"K": "v"}
	c := newClient(t, readyEnvironment(testProject), rev, releaseReferencing("rel-a", "app-1"))
	svc := newService(c, store)

	// Act
	_, err := svc.DeleteConfigRevision(context.Background(), testProject, testEnvID, "app-1")

	// Assert
	require.ErrorIs(t, err, config.ErrConfigRevisionInUse)
	require.Len(t, store.secrets, 1)
	var still paasv1beta1.ConfigRevision
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: "app-1"}, &still))
}

func TestDeleteConfigRevision_IgnoresReleasesReferencingOtherRevisions(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), existingRevision("app", 1), releaseReferencing("rel-a", "app-2"))
	svc := newService(c, newSecretStore())

	_, err := svc.DeleteConfigRevision(context.Background(), testProject, testEnvID, "app-1")

	require.NoError(t, err)
}

func TestDeleteConfigRevision_ReturnsNotFoundForMissingOrForeign(t *testing.T) {
	svc := newService(newClient(t, readyEnvironment(testProject), existingRevision("app", 1)), newSecretStore())

	_, missing := svc.DeleteConfigRevision(context.Background(), testProject, testEnvID, "app-9")
	_, foreign := svc.DeleteConfigRevision(context.Background(), "other-project", testEnvID, "app-1")

	require.ErrorIs(t, missing, config.ErrConfigRevisionNotFound)
	require.ErrorIs(t, foreign, config.ErrConfigRevisionNotFound)
}

func TestDeleteConfigRevision_KeepsTheRevisionWhenSecretDeletionFails(t *testing.T) {
	// Arrange: the secret is deleted first, so its failure leaves the revision complete and the delete retryable.
	store := newSecretStore()
	store.deleteErr = errors.New("kube unavailable")
	rev := existingRevision("app", 1)
	rev.Spec.SecretName = "cfg-app-1"
	c := newClient(t, readyEnvironment(testProject), rev)
	svc := newService(c, store)

	// Act
	_, err := svc.DeleteConfigRevision(context.Background(), testProject, testEnvID, "app-1")

	// Assert
	require.ErrorContains(t, err, "kube unavailable")
	var still paasv1beta1.ConfigRevision
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: "app-1"}, &still))
}

func isNotFound(err error) bool { return client.IgnoreNotFound(err) == nil && err != nil }

func existingDatabase(id string) *paasv1beta1.Database {
	return &paasv1beta1.Database{Name: id, Namespace: testNS}
}

const testDatabaseID = "db-0000000001"

func TestCreateConfigRevision_StoresDatabaseRefsSortedByNameWithoutAnyValue(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(testDatabaseID))
	in := createInput("app")
	in.Data = nil
	in.DatabaseRefs = []paasv1beta1.DatabaseRef{
		{Name: "DB_URL", DatabaseID: testDatabaseID, Key: paasv1beta1.DatabaseKeyURI},
		{Name: "DB_CA", DatabaseID: testDatabaseID, Key: paasv1beta1.DatabaseKeyCACert},
	}

	// Act
	got, err := newService(c, newSecretStore()).CreateConfigRevision(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []paasv1beta1.DatabaseRef{in.DatabaseRefs[1], in.DatabaseRefs[0]}, got.Spec.DatabaseRefs)
	require.Empty(t, got.Spec.SecretName)
}

func TestCreateConfigRevision_RejectsDatabaseRefsThatCannotBeResolved(t *testing.T) {
	ref := func(mutate func(*paasv1beta1.DatabaseRef)) paasv1beta1.DatabaseRef {
		r := paasv1beta1.DatabaseRef{Name: "DB_URL", DatabaseID: testDatabaseID, Key: paasv1beta1.DatabaseKeyURI}
		mutate(&r)
		return r
	}
	cases := map[string]struct {
		refs []paasv1beta1.DatabaseRef
		data map[string]string
	}{
		"database not in this environment": {refs: []paasv1beta1.DatabaseRef{ref(func(r *paasv1beta1.DatabaseRef) { r.DatabaseID = "db-0000000009" })}},
		"malformed database id":            {refs: []paasv1beta1.DatabaseRef{ref(func(r *paasv1beta1.DatabaseRef) { r.DatabaseID = "../x" })}},
		"unknown key":                      {refs: []paasv1beta1.DatabaseRef{ref(func(r *paasv1beta1.DatabaseRef) { r.Key = "superuser" })}},
		"bad variable name":                {refs: []paasv1beta1.DatabaseRef{ref(func(r *paasv1beta1.DatabaseRef) { r.Name = "1-bad" })}},
		"duplicate name": {refs: []paasv1beta1.DatabaseRef{
			ref(func(*paasv1beta1.DatabaseRef) {}), ref(func(r *paasv1beta1.DatabaseRef) { r.Key = paasv1beta1.DatabaseKeyHost }),
		}},
		"name also in data": {refs: []paasv1beta1.DatabaseRef{ref(func(*paasv1beta1.DatabaseRef) {})}, data: map[string]string{"DB_URL": "x"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			store := newSecretStore()
			c := newClient(t, readyEnvironment(testProject), existingDatabase(testDatabaseID))
			in := createInput("app")
			in.DatabaseRefs = tc.refs
			if tc.data != nil {
				in.Data = tc.data
			}

			// Act
			_, err := newService(c, store).CreateConfigRevision(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, config.ErrInvalidArgument)
			require.Empty(t, store.secrets, "nothing may be written when the refs are rejected")
		})
	}
}
