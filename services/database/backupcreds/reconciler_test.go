package backupcreds

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

const (
	testStoreName  = "database-backups"
	testSecretName = "database-backup-s3"
	testNamespace  = "env-aaaaaaaaaa"
)

var t0 = time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)

type fakeStorage struct {
	ensureCalls int
	ensureErr   error
	ensured     *storagev1.EnsureSystemBucketRequest

	credCalls int
	credErr   error
	requested *storagev1.GetSystemBucketCredentialsRequest
	expiresIn time.Duration
	generated int
	now       func() time.Time
}

func (f *fakeStorage) EnsureSystemBucket(_ context.Context, in *storagev1.EnsureSystemBucketRequest, _ ...grpc.CallOption) (*storagev1.EnsureSystemBucketResponse, error) {
	f.ensureCalls++
	f.ensured = in
	if f.ensureErr != nil {
		return nil, f.ensureErr
	}
	return &storagev1.EnsureSystemBucketResponse{}, nil
}

func (f *fakeStorage) GetSystemBucketCredentials(_ context.Context, in *storagev1.GetSystemBucketCredentialsRequest, _ ...grpc.CallOption) (*storagev1.GetStorageCredentialsResponse, error) {
	f.credCalls++
	f.requested = in
	if f.credErr != nil {
		return nil, f.credErr
	}
	f.generated++
	return &storagev1.GetStorageCredentialsResponse{
		AccessKeyId:     "AKIA" + string(rune('0'+f.generated)),
		SecretAccessKey: "secret" + string(rune('0'+f.generated)),
		SessionToken:    "token" + string(rune('0'+f.generated)),
		ExpireTime:      timestamppb.New(f.now().Add(f.expiresIn)),
	}, nil
}

type harness struct {
	clock   time.Time
	storage *fakeStorage
	kube    client.Client
	r       *Reconciler
}

func newHarness(t *testing.T, objs ...client.Object) *harness {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	h := &harness{clock: t0}
	h.storage = &fakeStorage{expiresIn: time.Hour, now: func() time.Time { return h.clock }}
	h.kube = fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
	h.r = &Reconciler{
		Client:          h.kube,
		Storage:         h.storage,
		ObjectStoreName: testStoreName,
		SecretName:      testSecretName,
		Now:             func() time.Time { return h.clock },
	}
	return h
}

const testProject = "11111111-aaaa-4bbb-8ccc-000000000001"

func objectStore(namespace string) *unstructured.Unstructured {
	return objectStoreOf(namespace, testProject)
}

// objectStoreOf is the ObjectStore the Orchestrator creates for a Project's Namespace; the
// Project label is what the credentials are confined to.
func objectStoreOf(namespace, project string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	if project != "" {
		u.SetLabels(map[string]string{paasv1beta1.LabelProjectID: project})
	}
	u.SetGroupVersionKind(ObjectStoreGVK)
	u.SetNamespace(namespace)
	u.SetName(testStoreName)
	u.SetUID(types.UID("uid-" + namespace))
	return u
}

func request(namespace, name string) ctrl.Request {
	return ctrl.Request{Namespace: namespace, Name: name}
}

func (h *harness) reconcile(t *testing.T, namespace string) ctrl.Result {
	t.Helper()
	res, err := h.r.Reconcile(context.Background(), request(namespace, testStoreName))
	require.NoError(t, err)
	return res
}

func (h *harness) secret(t *testing.T, namespace string) *corev1.Secret {
	t.Helper()
	s := &corev1.Secret{}
	require.NoError(t, h.kube.Get(context.Background(), client.ObjectKey{Namespace: namespace, Name: testSecretName}, s))
	return s
}

func (h *harness) requireNoSecret(t *testing.T, namespace string) {
	t.Helper()
	err := h.kube.Get(context.Background(), client.ObjectKey{Namespace: namespace, Name: testSecretName}, &corev1.Secret{})
	require.True(t, apierrors.IsNotFound(err), "no Secret should have been written")
}

func firstSet() map[string][]byte {
	return map[string][]byte{
		"ACCESS_KEY_ID":        []byte("AKIA1"),
		"ACCESS_SECRET_KEY":    []byte("secret1"),
		"ACCESS_SESSION_TOKEN": []byte("token1"),
	}
}

func TestReconcile_writesTheCredentialSecretNextToTheObjectStore(t *testing.T) {
	// Arrange
	h := newHarness(t, objectStore(testNamespace))

	// Act
	h.reconcile(t, testNamespace)

	// Assert
	require.Equal(t, firstSet(), h.secret(t, testNamespace).Data)
}

func TestReconcile_ownsTheSecretThroughTheObjectStoreSoItIsCollectedWithIt(t *testing.T) {
	h := newHarness(t, objectStore(testNamespace))

	h.reconcile(t, testNamespace)

	owners := h.secret(t, testNamespace).OwnerReferences
	require.Len(t, owners, 1)
	require.Equal(t, "ObjectStore", owners[0].Kind)
	require.Equal(t, "barmancloud.cnpg.io/v1", owners[0].APIVersion)
	require.Equal(t, testStoreName, owners[0].Name)
	require.Equal(t, types.UID("uid-"+testNamespace), owners[0].UID)
}

func TestReconcile_asksStorageForTheBackupsBucketWithReadWriteAndDelete(t *testing.T) {
	h := newHarness(t, objectStore(testNamespace))

	h.reconcile(t, testNamespace)

	require.Equal(t, "backups", h.storage.ensured.GetPurpose())
	require.Equal(t, "backups", h.storage.requested.GetPurpose())
	// Delete is for Barman's retention pruning, read for restore, write for archiving.
	require.ElementsMatch(t, []storagev1.DataAccess{
		storagev1.DataAccess_DATA_ACCESS_READ,
		storagev1.DataAccess_DATA_ACCESS_WRITE,
		storagev1.DataAccess_DATA_ACCESS_DELETE,
	}, h.storage.requested.GetAccesses())
}

func TestReconcile_requeuesBeforeTheCredentialsNeedRenewing(t *testing.T) {
	h := newHarness(t, objectStore(testNamespace))

	res := h.reconcile(t, testNamespace)

	// A one-hour set is renewed with refreshMargin left, so the Secret is rewritten
	// well before the plugin could use an expired key.
	require.Equal(t, time.Hour-refreshMargin, res.RequeueAfter)
}

func TestReconcile_sharesOneFetchAcrossNamespacesOfOneProject(t *testing.T) {
	h := newHarness(t, objectStore("env-aaaaaaaaaa"), objectStore("env-bbbbbbbbbb"))

	h.reconcile(t, "env-aaaaaaaaaa")
	h.reconcile(t, "env-bbbbbbbbbb")

	require.Equal(t, 1, h.storage.credCalls)
	require.Equal(t, 1, h.storage.ensureCalls, "the bucket is ensured once, not per Namespace")
	require.Equal(t, h.secret(t, "env-aaaaaaaaaa").Data, h.secret(t, "env-bbbbbbbbbb").Data)
}

func TestReconcile_fetchesNewCredentialsOnceTheHeldSetIsInsideTheRefreshMargin(t *testing.T) {
	h := newHarness(t, objectStore(testNamespace))
	h.reconcile(t, testNamespace)

	h.clock = t0.Add(time.Hour - refreshMargin)
	res := h.reconcile(t, testNamespace)

	require.Equal(t, 2, h.storage.credCalls)
	require.Equal(t, []byte("AKIA2"), h.secret(t, testNamespace).Data["ACCESS_KEY_ID"])
	require.Equal(t, time.Hour-refreshMargin, res.RequeueAfter)
}

func TestReconcile_keepsTheHeldSetWhenStorageFailsWhileItIsStillValid(t *testing.T) {
	h := newHarness(t, objectStore(testNamespace))
	h.reconcile(t, testNamespace)
	h.clock = t0.Add(time.Hour - refreshMargin)
	h.storage.credErr = errors.New("storage down")

	res := h.reconcile(t, testNamespace)

	require.Equal(t, []byte("AKIA1"), h.secret(t, testNamespace).Data["ACCESS_KEY_ID"])
	require.Positive(t, res.RequeueAfter, "retry soon rather than wait out the interval")
	require.LessOrEqual(t, res.RequeueAfter, retryInterval)
}

func TestReconcile_failsWhenStorageFailsAndNothingValidIsHeld(t *testing.T) {
	h := newHarness(t, objectStore(testNamespace))
	h.storage.credErr = errors.New("storage down")

	_, err := h.r.Reconcile(context.Background(), request(testNamespace, testStoreName))

	require.Error(t, err)
	h.requireNoSecret(t, testNamespace)
}

func TestReconcile_failsWhenTheBucketCannotBeEnsured(t *testing.T) {
	h := newHarness(t, objectStore(testNamespace))
	h.storage.ensureErr = errors.New("storage down")

	_, err := h.r.Reconcile(context.Background(), request(testNamespace, testStoreName))

	require.Error(t, err)
	require.Zero(t, h.storage.credCalls)
}

func TestReconcile_retriesEnsuringTheBucketAfterAFailure(t *testing.T) {
	h := newHarness(t, objectStore(testNamespace))
	h.storage.ensureErr = errors.New("storage down")
	_, err := h.r.Reconcile(context.Background(), request(testNamespace, testStoreName))
	require.Error(t, err)
	h.storage.ensureErr = nil

	h.reconcile(t, testNamespace)

	require.Equal(t, 2, h.storage.ensureCalls)
	require.Equal(t, firstSet(), h.secret(t, testNamespace).Data)
}

func TestReconcile_recreatesADeletedSecret(t *testing.T) {
	h := newHarness(t, objectStore(testNamespace))
	h.reconcile(t, testNamespace)
	require.NoError(t, h.kube.Delete(context.Background(), h.secret(t, testNamespace)))

	h.reconcile(t, testNamespace)

	require.Equal(t, firstSet(), h.secret(t, testNamespace).Data)
	require.Equal(t, 1, h.storage.credCalls, "the held set still serves")
}

func TestReconcile_repairsASecretWhoseDataWasChanged(t *testing.T) {
	h := newHarness(t, objectStore(testNamespace))
	h.reconcile(t, testNamespace)
	tampered := h.secret(t, testNamespace)
	tampered.Data = map[string][]byte{"ACCESS_KEY_ID": []byte("stale")}
	require.NoError(t, h.kube.Update(context.Background(), tampered))

	h.reconcile(t, testNamespace)

	require.Equal(t, firstSet(), h.secret(t, testNamespace).Data)
}

func TestReconcile_ignoresAnObjectStoreWithAnotherName(t *testing.T) {
	other := objectStore(testNamespace)
	other.SetName("somebody-elses")
	h := newHarness(t, other)

	res, err := h.r.Reconcile(context.Background(), request(testNamespace, "somebody-elses"))

	require.NoError(t, err)
	require.Equal(t, ctrl.Result{}, res)
	require.Zero(t, h.storage.credCalls)
}

func TestReconcile_doesNothingWhenTheObjectStoreIsGone(t *testing.T) {
	h := newHarness(t)

	res := h.reconcile(t, testNamespace)

	require.Equal(t, ctrl.Result{}, res)
	require.Zero(t, h.storage.credCalls)
}

func TestReconcile_doesNothingForADeletingObjectStore(t *testing.T) {
	store := objectStore(testNamespace)
	deleted := metav1.NewTime(t0)
	store.SetDeletionTimestamp(&deleted)
	store.SetFinalizers([]string{"test/hold"})
	h := newHarness(t, store)

	res := h.reconcile(t, testNamespace)

	require.Equal(t, ctrl.Result{}, res)
	require.Zero(t, h.storage.credCalls)
}

func TestReconcile_rejectsCredentialsThatAreAlreadyExpired(t *testing.T) {
	h := newHarness(t, objectStore(testNamespace))
	h.storage.expiresIn = -time.Minute

	_, err := h.r.Reconcile(context.Background(), request(testNamespace, testStoreName))

	require.Error(t, err)
	h.requireNoSecret(t, testNamespace)
}

func TestReconcile_confinesTheCredentialsToTheProjectsPrefix(t *testing.T) {
	h := newHarness(t, objectStore(testNamespace))

	h.reconcile(t, testNamespace)

	require.Equal(t, testProject, h.storage.requested.GetPrefix(),
		"one set for the whole bucket would let one Project's Namespace read and delete every other Project's backups")
}

func TestReconcile_issuesASeparateSetPerProject(t *testing.T) {
	h := newHarness(t, objectStoreOf("env-aaaaaaaaaa", "proj-a"), objectStoreOf("env-bbbbbbbbbb", "proj-b"))

	h.reconcile(t, "env-aaaaaaaaaa")
	h.reconcile(t, "env-bbbbbbbbbb")

	require.Equal(t, 2, h.storage.credCalls)
	require.NotEqual(t, h.secret(t, "env-aaaaaaaaaa").Data, h.secret(t, "env-bbbbbbbbbb").Data)
	require.Equal(t, "proj-b", h.storage.requested.GetPrefix())
}

func TestReconcile_refusesAnObjectStoreWithoutAProjectAndWritesNoSecret(t *testing.T) {
	h := newHarness(t, objectStoreOf(testNamespace, ""))

	_, err := h.r.Reconcile(context.Background(), request(testNamespace, testStoreName))

	require.Error(t, err)
	require.Zero(t, h.storage.credCalls)
	h.requireNoSecret(t, testNamespace)
}

// backup-replicator copies the bucket in every installation, one with no Database included.
func TestEnsureBucket_createsTheBucketWithoutAnyObjectStore(t *testing.T) {
	h := newHarness(t)

	require.NoError(t, h.r.EnsureBucket(context.Background()))

	require.Equal(t, 1, h.storage.ensureCalls)
	require.Equal(t, BucketPurpose, h.storage.ensured.GetPurpose())
	require.Zero(t, h.storage.credCalls)
}

func TestEnsureBucket_retriesUntilStorageAnswers(t *testing.T) {
	h := newHarness(t)
	h.storage.ensureErr = errors.New("storage down")
	h.r.RetryInterval = time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	// Still failing when the process stops: not an error, the next start tries again.
	require.NoError(t, h.r.EnsureBucket(ctx))

	require.Greater(t, h.storage.ensureCalls, 1)
}
