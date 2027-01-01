package storage_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/storage"
)

const (
	testProject = "0b0e4c3a-1111-4222-8333-444455556666"
	testNS      = "proj-0b0e4c3a-1111-4222-8333-444455556666-storage"
)

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Bucket{}).Build()
}

func existingBucket(name, projectID string) *paasv1beta1.Bucket {
	return &paasv1beta1.Bucket{
		Name: name, Namespace: storage.NamespaceName(projectID),
		Labels: map[string]string{paasv1beta1.LabelProjectID: projectID},
		Spec:   paasv1beta1.BucketSpec{ProjectID: projectID},
	}
}

func getBucket(t *testing.T, c client.Client, name string) *paasv1beta1.Bucket {
	t.Helper()
	var b paasv1beta1.Bucket
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: name}, &b))
	return &b
}

func TestNamespaceName_usesFixedProjectFormat(t *testing.T) {
	require.Equal(t, testNS, storage.NamespaceName(testProject))
}

func TestCreateBucket_createsNamespaceAndBucket(t *testing.T) {
	c := newClient(t)
	svc := storage.NewService(c)

	b, err := svc.CreateBucket(context.Background(), testProject, "assets", "env-1", nil, "")

	require.NoError(t, err)
	require.Equal(t, "assets", b.Name)
	require.Equal(t, testNS, b.Namespace)
	require.Equal(t, testProject, b.Spec.ProjectID)
	require.Equal(t, "env-1", b.Spec.EnvironmentRef)
	require.Equal(t, testProject, b.Labels[paasv1beta1.LabelProjectID])
	require.Contains(t, b.Finalizers, paasv1beta1.BucketFinalizer)
	var ns corev1.Namespace
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: testNS}, &ns))
	require.Equal(t, testProject, ns.Labels[paasv1beta1.LabelProjectID])
}

func TestCreateBucket_isIdempotentOnNamespace(t *testing.T) {
	c := newClient(t, &corev1.Namespace{Name: testNS})
	svc := storage.NewService(c)

	_, err := svc.CreateBucket(context.Background(), testProject, "assets", "", nil, "")

	require.NoError(t, err)
}

func TestCreateBucket_rejectsDuplicateName(t *testing.T) {
	svc := storage.NewService(newClient(t, existingBucket("assets", testProject)))

	_, err := svc.CreateBucket(context.Background(), testProject, "assets", "", nil, "")

	require.ErrorIs(t, err, storage.ErrBucketAlreadyExists)
}

func TestCreateBucket_rejectsInvalidInputWithoutCreatingNamespace(t *testing.T) {
	tooLongProject := strings.Repeat("a", 50)
	cases := map[string]struct{ project, name string }{
		"empty project":           {"", "assets"},
		"project with slash":      {"a/b", "assets"},
		"project with uppercase":  {"Proj", "assets"},
		"project over 49 chars":   {tooLongProject, "assets"},
		"project crafted as ns":   {"x-storage\nkube-system", "assets"},
		"empty name":              {testProject, ""},
		"name with uppercase":     {testProject, "Assets"},
		"name with underscore":    {testProject, "my_bucket"},
		"name over 63 chars":      {testProject, strings.Repeat("a", 64)},
		"name starting with dash": {testProject, "-assets"},
	}
	for label, tc := range cases {
		t.Run(label, func(t *testing.T) {
			c := newClient(t)
			svc := storage.NewService(c)

			_, err := svc.CreateBucket(context.Background(), tc.project, tc.name, "", nil, "")

			require.ErrorIs(t, err, storage.ErrInvalidArgument)
			var nss corev1.NamespaceList
			require.NoError(t, c.List(context.Background(), &nss))
			require.Empty(t, nss.Items)
		})
	}
}

func TestGetBucket_returnsBucket(t *testing.T) {
	svc := storage.NewService(newClient(t, existingBucket("assets", testProject)))

	b, err := svc.GetBucket(context.Background(), testProject, "assets")

	require.NoError(t, err)
	require.Equal(t, "assets", b.Name)
}

func TestGetBucket_reportsMissingAsNotFound(t *testing.T) {
	svc := storage.NewService(newClient(t))

	_, err := svc.GetBucket(context.Background(), testProject, "assets")

	require.ErrorIs(t, err, storage.ErrBucketNotFound)
}

func TestGetBucket_doesNotReturnAnotherProjectsBucket(t *testing.T) {
	other := "other-project"
	svc := storage.NewService(newClient(t, existingBucket("assets", other)))

	_, err := svc.GetBucket(context.Background(), testProject, "assets")

	require.ErrorIs(t, err, storage.ErrBucketNotFound)
}

func TestGetBucket_hidesBucketWhoseSpecProjectDiffersFromItsNamespace(t *testing.T) {
	b := existingBucket("assets", testProject)
	b.Spec.ProjectID = "someone-else"
	svc := storage.NewService(newClient(t, b))

	_, err := svc.GetBucket(context.Background(), testProject, "assets")

	require.ErrorIs(t, err, storage.ErrBucketNotFound)
}

func TestListBuckets_returnsOnlyThisProjectsBucketsInNameOrder(t *testing.T) {
	svc := storage.NewService(newClient(t,
		existingBucket("b", testProject), existingBucket("a", testProject), existingBucket("z", "other-project")))

	got, next, err := svc.ListBuckets(context.Background(), testProject, 0, "")

	require.NoError(t, err)
	require.Empty(t, next)
	require.Len(t, got, 2)
	require.Equal(t, []string{"a", "b"}, []string{got[0].Name, got[1].Name})
}

func TestListBuckets_pagesThroughResults(t *testing.T) {
	var objs []client.Object
	for i := range 5 {
		objs = append(objs, existingBucket(fmt.Sprintf("b%d", i), testProject))
	}
	svc := storage.NewService(newClient(t, objs...))

	first, token, err := svc.ListBuckets(context.Background(), testProject, 2, "")
	require.NoError(t, err)
	require.Len(t, first, 2)
	require.NotEmpty(t, token)
	second, token2, err := svc.ListBuckets(context.Background(), testProject, 2, token)
	require.NoError(t, err)
	third, token3, err := svc.ListBuckets(context.Background(), testProject, 2, token2)

	require.NoError(t, err)
	require.Equal(t, []string{"b2", "b3"}, []string{second[0].Name, second[1].Name})
	require.Equal(t, []string{"b4"}, []string{third[0].Name})
	require.Empty(t, token3)
}

func TestListBuckets_withNoNamespaceIsEmpty(t *testing.T) {
	svc := storage.NewService(newClient(t))

	got, next, err := svc.ListBuckets(context.Background(), testProject, 0, "")

	require.NoError(t, err)
	require.Empty(t, got)
	require.Empty(t, next)
}

func TestListBuckets_rejectsMalformedPageToken(t *testing.T) {
	svc := storage.NewService(newClient(t))

	_, _, err := svc.ListBuckets(context.Background(), testProject, 0, "!!!")

	require.ErrorIs(t, err, storage.ErrInvalidArgument)
}

func TestDeleteBucket_marksDeletionRequestedAtWithoutRemovingTheBucket(t *testing.T) {
	c := newClient(t, existingBucket("assets", testProject))
	fixed := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	svc := storage.NewService(c, storage.WithClock(func() time.Time { return fixed }))

	b, err := svc.DeleteBucket(context.Background(), testProject, "assets")

	require.NoError(t, err)
	require.NotNil(t, b.Spec.DeletionRequestedAt)
	require.True(t, b.Spec.DeletionRequestedAt.Time.Equal(fixed))
	require.NotNil(t, getBucket(t, c, "assets").Spec.DeletionRequestedAt)
}

func TestDeleteBucket_keepsTheOriginalTimeWhenCalledAgain(t *testing.T) {
	c := newClient(t, existingBucket("assets", testProject))
	first := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	now := first
	svc := storage.NewService(c, storage.WithClock(func() time.Time { return now }))
	_, err := svc.DeleteBucket(context.Background(), testProject, "assets")
	require.NoError(t, err)

	now = first.Add(24 * time.Hour)
	b, err := svc.DeleteBucket(context.Background(), testProject, "assets")

	require.NoError(t, err)
	require.True(t, b.Spec.DeletionRequestedAt.Time.Equal(first))
}

func TestDeleteBucket_reportsMissingAsNotFound(t *testing.T) {
	svc := storage.NewService(newClient(t))

	_, err := svc.DeleteBucket(context.Background(), testProject, "assets")

	require.ErrorIs(t, err, storage.ErrBucketNotFound)
}

func TestRestoreBucket_clearsDeletionRequestedAt(t *testing.T) {
	b := existingBucket("assets", testProject)
	at := metav1.NewTime(time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC))
	b.Spec.DeletionRequestedAt = &at
	c := newClient(t, b)
	svc := storage.NewService(c)

	got, err := svc.RestoreBucket(context.Background(), testProject, "assets")

	require.NoError(t, err)
	require.Nil(t, got.Spec.DeletionRequestedAt)
	require.Nil(t, getBucket(t, c, "assets").Spec.DeletionRequestedAt)
}

func TestRestoreBucket_onLiveBucketIsANoOp(t *testing.T) {
	svc := storage.NewService(newClient(t, existingBucket("assets", testProject)))

	got, err := svc.RestoreBucket(context.Background(), testProject, "assets")

	require.NoError(t, err)
	require.Nil(t, got.Spec.DeletionRequestedAt)
}

func TestRestoreBucket_reportsMissingAsNotFound(t *testing.T) {
	svc := storage.NewService(newClient(t))

	_, err := svc.RestoreBucket(context.Background(), testProject, "assets")

	require.ErrorIs(t, err, storage.ErrBucketNotFound)
}

func TestRestoreBucket_refusesABucketBeingPurged(t *testing.T) {
	b := existingBucket("assets", testProject)
	now := metav1.Now()
	b.DeletionTimestamp = &now
	b.Finalizers = []string{paasv1beta1.BucketFinalizer}
	svc := storage.NewService(newClient(t, b))

	_, err := svc.RestoreBucket(context.Background(), testProject, "assets")

	require.ErrorIs(t, err, storage.ErrBucketNotFound)
}

func bucketQuota(t *testing.T, c client.Client) *corev1.ResourceQuota {
	t.Helper()
	var q corev1.ResourceQuota
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: "bucket-quota"}, &q))
	return &q
}

func TestCreateBucket_createsBucketCountQuotaWithPlatformDefault(t *testing.T) {
	c := newClient(t)
	svc := storage.NewService(c)

	_, err := svc.CreateBucket(context.Background(), testProject, "assets", "", nil, "")

	require.NoError(t, err)
	got := bucketQuota(t, c).Spec.Hard["count/buckets.paas.dev"]
	require.Equal(t, int64(50), got.Value())
}

func TestCreateBucket_usesConfiguredMaxBuckets(t *testing.T) {
	c := newClient(t)
	svc := storage.NewService(c, storage.WithMaxBuckets(7))

	_, err := svc.CreateBucket(context.Background(), testProject, "assets", "", nil, "")

	require.NoError(t, err)
	got := bucketQuota(t, c).Spec.Hard["count/buckets.paas.dev"]
	require.Equal(t, int64(7), got.Value())
}

func TestCreateBucket_keepsAnOperatorOverriddenQuota(t *testing.T) {
	override := &corev1.ResourceQuota{
		Name: "bucket-quota", Namespace: testNS,
		Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{
			"count/buckets.paas.dev": *resource.NewQuantity(200, resource.DecimalSI),
		}},
	}
	c := newClient(t, &corev1.Namespace{Name: testNS}, override)
	svc := storage.NewService(c)

	_, err := svc.CreateBucket(context.Background(), testProject, "assets", "", nil, "")

	require.NoError(t, err)
	got := bucketQuota(t, c).Spec.Hard["count/buckets.paas.dev"]
	require.Equal(t, int64(200), got.Value())
}

func TestCreateBucket_reportsExceededQuotaAsErrBucketQuotaExceeded(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	quotaErr := apierrors.NewForbidden(schema.GroupResource{Group: "paas.dev", Resource: "buckets"}, "assets",
		fmt.Errorf("exceeded quota: bucket-quota, requested: count/buckets.paas.dev=1, used: count/buckets.paas.dev=50, limited: count/buckets.paas.dev=50"))
	c := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if _, ok := obj.(*paasv1beta1.Bucket); ok {
				return quotaErr
			}
			return cl.Create(ctx, obj, opts...)
		},
	}).Build()
	svc := storage.NewService(c)

	_, err := svc.CreateBucket(context.Background(), testProject, "assets", "", nil, "")

	require.ErrorIs(t, err, storage.ErrBucketQuotaExceeded)
	require.Contains(t, err.Error(), "50 of 50 buckets are in use")
}

func TestCreateBucket_doesNotTreatOtherForbiddenErrorsAsQuota(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	rbacErr := apierrors.NewForbidden(schema.GroupResource{Group: "paas.dev", Resource: "buckets"}, "assets", fmt.Errorf("RBAC: denied"))
	c := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if _, ok := obj.(*paasv1beta1.Bucket); ok {
				return rbacErr
			}
			return cl.Create(ctx, obj, opts...)
		},
	}).Build()
	svc := storage.NewService(c)

	_, err := svc.CreateBucket(context.Background(), testProject, "assets", "", nil, "")

	require.Error(t, err)
	require.NotErrorIs(t, err, storage.ErrBucketQuotaExceeded)
}

func TestGetLimits_readsTheOperatorOverriddenLimitAndCountsTheBucketsItself(t *testing.T) {
	// Arrange: the quota's status.used is empty (its controller has not synced), so the
	// count must come from the Buckets, not from the quota.
	quota := &corev1.ResourceQuota{
		Name: "bucket-quota", Namespace: testNS,
		Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{"count/buckets.paas.dev": *resource.NewQuantity(200, resource.DecimalSI)}},
		Status: corev1.ResourceQuotaStatus{
			Hard: corev1.ResourceList{"count/buckets.paas.dev": *resource.NewQuantity(200, resource.DecimalSI)},
		},
	}
	svc := storage.NewService(newClient(t, &corev1.Namespace{Name: testNS}, quota,
		existingBucket("a", testProject), existingBucket("b", testProject)))

	// Act
	limits, err := svc.GetLimits(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []storage.ResourceLimit{{Resource: "buckets", Limit: 200, Used: 2}}, limits)
}

func TestGetLimits_reportsTheConfiguredLimitWithNothingUsedBeforeTheFirstBucket(t *testing.T) {
	// Arrange
	svc := storage.NewService(newClient(t), storage.WithMaxBuckets(7))

	// Act
	limits, err := svc.GetLimits(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []storage.ResourceLimit{{Resource: "buckets", Limit: 7, Used: 0}}, limits)
}
