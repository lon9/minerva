package kv_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	corev1 "k8s.io/api/core/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/kv"
)

const (
	testProject = "proj-1"
	testEnvID   = "env-uuid-1"
	testNS      = "env-" + testEnvID
)

type fakeEnvironmentDirectory struct{ envs map[string]envensure.Info }

func (f *fakeEnvironmentDirectory) GetEnvironment(_ context.Context, projectID, environmentID string) (envensure.Info, error) {
	info, ok := f.envs[projectID+"/"+environmentID]
	if !ok {
		return envensure.Info{}, envensure.ErrEnvironmentNotFound
	}
	return info, nil
}

func newDirectory() *fakeEnvironmentDirectory {
	return &fakeEnvironmentDirectory{envs: map[string]envensure.Info{
		testProject + "/" + testEnvID: {ID: testEnvID, ProjectID: testProject, Name: "Production"},
	}}
}

// fakeQuota records ReserveKVStores calls. reserveErr refuses a reservation (positive delta).
type fakeQuota struct {
	deltas     []int
	reserveErr error
}

func (q *fakeQuota) ReserveKVStores(_ context.Context, _ string, delta int) error {
	q.deltas = append(q.deltas, delta)
	if delta > 0 {
		return q.reserveErr
	}
	return nil
}

func newScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return scheme
}

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	return fake.NewClientBuilder().WithScheme(newScheme(t)).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Environment{}, &paasv1beta1.KVStore{}).Build()
}

func readyEnvironment(projectID string) *paasv1beta1.Environment {
	env := &paasv1beta1.Environment{
		ObjectMeta: metav1.ObjectMeta{Name: testNS},
		Spec:       paasv1beta1.EnvironmentSpec{ProjectID: projectID, EnvironmentID: testEnvID},
	}
	apimeta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{Type: paasv1beta1.ConditionNamespaceReady, Status: metav1.ConditionTrue, Reason: "Ready"})
	return env
}

// kvID is the n-th well-formed KVStore id.
func kvID(n int) string { return fmt.Sprintf("kv-%010d", n) }

func sequentialIDs() func() string {
	var n atomic.Int64
	return func() string { return kvID(int(n.Add(1))) }
}

// existingKV is a stored KVStore in the test Environment: kv.small, allkeys-lru.
func existingKV(n int, name string, mutate ...func(*paasv1beta1.KVStore)) *paasv1beta1.KVStore {
	kv := &paasv1beta1.KVStore{
		ObjectMeta: metav1.ObjectMeta{
			Name: kvID(n), Namespace: testNS,
			Labels: map[string]string{
				paasv1beta1.LabelProjectID:     testProject,
				paasv1beta1.LabelEnvironmentID: testEnvID,
				paasv1beta1.LabelKVID:          kvID(n),
				paasv1beta1.LabelName:          name,
			},
		},
		Spec: paasv1beta1.KVStoreSpec{
			Name: name, DisplayName: name, Plan: paasv1beta1.KVPlanSmall,
			EvictionPolicy: paasv1beta1.KVEvictionAllKeysLRU, Persistence: paasv1beta1.KVPersistenceNone,
		},
	}
	for _, m := range mutate {
		m(kv)
	}
	return kv
}

func newService(t *testing.T, c client.Client, opts ...kv.Option) *kv.Service {
	t.Helper()
	fixed := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	return kv.NewService(c, newDirectory(), append([]kv.Option{kv.WithIDGenerator(sequentialIDs()), kv.WithClock(func() time.Time { return fixed })}, opts...)...)
}

func getKV(t *testing.T, c client.Client, id string) *paasv1beta1.KVStore {
	t.Helper()
	var out paasv1beta1.KVStore
	require.NoError(t, c.Get(context.Background(), client.ObjectKey{Namespace: testNS, Name: id}, &out))
	return &out
}

func getSecret(t *testing.T, c client.Client, name string) *corev1.Secret {
	t.Helper()
	var out corev1.Secret
	require.NoError(t, c.Get(context.Background(), client.ObjectKey{Namespace: testNS, Name: name}, &out))
	return &out
}

func withCaller[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func maskUpdate(id string, res *kvv1.KVStore, paths ...string) kv.UpdateInput {
	return kv.UpdateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, KVID: id,
		Resource: res, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
	}
}

func metav1Now() metav1.Time { return metav1.NewTime(time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)) }

func getSecretErr(c client.Client, name string) (*corev1.Secret, error) {
	var out corev1.Secret
	err := c.Get(context.Background(), client.ObjectKey{Namespace: testNS, Name: name}, &out)
	return &out, err
}
