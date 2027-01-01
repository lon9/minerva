// Package storage implements StorageService: creating and reading Bucket CRDs.
// There is no database; the CRD in the project's storage Namespace is the
// source of truth (docs/design/storage-service-design.md, ADR-0072). Creating the
// bucket in SeaweedFS is the separate storage-controller process's job.
package storage

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/pagetoken"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200

	// DefaultMaxBuckets is the per-project bucket-count limit written into a
	// new storage Namespace's ResourceQuota (docs/adr/0072).
	DefaultMaxBuckets = 50

	bucketQuotaName     = "bucket-quota"
	bucketCountResource = corev1.ResourceName("count/buckets.paas.dev")
)

// NamespaceName is the project's storage Namespace. It is the only Namespace
// name this service ever creates.
func NamespaceName(projectID string) string { return "proj-" + projectID + "-storage" }

// Service implements the Bucket operations.
type Service struct {
	client client.Client
	now    func() time.Time
	cells  CellResolver

	maxBuckets int
}

// ServiceOption customises a Service.
type ServiceOption func(*Service)

// WithClock replaces the time source (for tests).
func WithClock(now func() time.Time) ServiceOption {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}

// WithMaxBuckets sets the bucket-count limit written into the ResourceQuota of
// each newly created project Namespace. Non-positive values are ignored.
func WithMaxBuckets(n int) ServiceOption {
	return func(s *Service) {
		if n > 0 {
			s.maxBuckets = n
		}
	}
}

// NewService wires a Service over a Kubernetes client.
func NewService(c client.Client, opts ...ServiceOption) *Service {
	s := &Service{client: c, now: time.Now, maxBuckets: DefaultMaxBuckets}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// CreateBucket ensures the project's storage Namespace exists and creates the
// Bucket CRD in it.
func (s *Service) CreateBucket(ctx context.Context, projectID, name, environmentRef string, labels map[string]string, taskID string) (*paasv1beta1.Bucket, error) {
	if err := validateProjectID(projectID); err != nil {
		return nil, err
	}
	if err := validateBucketName(name); err != nil {
		return nil, err
	}
	if err := validateEnvironmentRef(environmentRef); err != nil {
		return nil, err
	}
	if err := validateLabels(labels); err != nil {
		return nil, err
	}
	if err := s.ensureNamespace(ctx, projectID); err != nil {
		return nil, err
	}
	b := &paasv1beta1.Bucket{
		Name:       name,
		Namespace:  NamespaceName(projectID),
		Labels:     managedlabel.Merge(map[string]string{paasv1beta1.LabelProjectID: projectID}, labels),
		Finalizers: []string{paasv1beta1.BucketFinalizer},
		Spec:       paasv1beta1.BucketSpec{ProjectID: projectID, EnvironmentRef: environmentRef},
	}
	if taskID != "" {
		b.Labels[labelTaskID] = taskID
	}
	err := s.client.Create(ctx, b)
	if apierrors.IsAlreadyExists(err) {
		return nil, ErrBucketAlreadyExists
	}
	if isQuotaExceeded(err) {
		return nil, quotaExceededError(err)
	}
	if err != nil {
		return nil, fmt.Errorf("storage: create bucket: %w", err)
	}
	return b, nil
}

func (s *Service) ensureNamespace(ctx context.Context, projectID string) error {
	ns := &corev1.Namespace{
		Name:   NamespaceName(projectID),
		Labels: map[string]string{paasv1beta1.LabelProjectID: projectID}}
	if err := s.client.Create(ctx, ns); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("storage: ensure namespace: %w", err)
	}
	// An existing quota is left alone so an operator's override survives.
	quota := &corev1.ResourceQuota{
		Name: bucketQuotaName, Namespace: NamespaceName(projectID),
		Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{
			bucketCountResource: *resource.NewQuantity(int64(s.maxBuckets), resource.DecimalSI),
		}},
	}
	if err := s.client.Create(ctx, quota); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("storage: ensure bucket quota: %w", err)
	}
	return nil
}

// quotaUsagePattern picks the used and limited counts out of the quota admission
// plugin's message ("used: count/buckets.paas.dev=50, limited: count/buckets.paas.dev=50").
var quotaUsagePattern = regexp.MustCompile(`used: [^,=]+=(\d+), limited: [^,=]+=(\d+)`)

// quotaExceededError is ErrBucketQuotaExceeded with how many Buckets are in use, so a
// caller sees where the Project stands without a second call. The counts are left out
// when the plugin's message has no recognisable form.
func quotaExceededError(err error) error {
	m := quotaUsagePattern.FindStringSubmatch(err.Error())
	if m == nil {
		return ErrBucketQuotaExceeded
	}
	return fmt.Errorf("%w: %s of %s buckets are in use", ErrBucketQuotaExceeded, m[1], m[2])
}

// isQuotaExceeded recognises the 403 the ResourceQuota admission plugin returns.
func isQuotaExceeded(err error) bool {
	return apierrors.IsForbidden(err) && strings.Contains(err.Error(), "exceeded quota")
}

// GetBucket returns one Bucket of the project.
func (s *Service) GetBucket(ctx context.Context, projectID, name string) (*paasv1beta1.Bucket, error) {
	if err := validateProjectID(projectID); err != nil {
		return nil, err
	}
	if err := validateBucketName(name); err != nil {
		return nil, err
	}
	return s.bucket(ctx, projectID, name)
}

// bucket reads a Bucket and treats one whose spec names another project as absent.
func (s *Service) bucket(ctx context.Context, projectID, name string) (*paasv1beta1.Bucket, error) {
	var b paasv1beta1.Bucket
	err := s.client.Get(ctx, types.NamespacedName{Namespace: NamespaceName(projectID), Name: name}, &b)
	if apierrors.IsNotFound(err) {
		return nil, ErrBucketNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("storage: get bucket %s: %w", name, err)
	}
	if b.Spec.ProjectID != projectID {
		return nil, ErrBucketNotFound
	}
	return &b, nil
}

// ListBuckets pages through the project's Buckets in name order. A project
// that has never created a bucket simply has none.
func (s *Service) ListBuckets(ctx context.Context, projectID string, pageSize int, pageToken string) ([]paasv1beta1.Bucket, string, error) {
	if err := validateProjectID(projectID); err != nil {
		return nil, "", err
	}
	after, err := decodePageToken(pageToken)
	if err != nil {
		return nil, "", err
	}
	var list paasv1beta1.BucketList
	if err := s.client.List(ctx, &list, client.InNamespace(NamespaceName(projectID))); err != nil {
		return nil, "", fmt.Errorf("storage: list buckets: %w", err)
	}
	items := make([]paasv1beta1.Bucket, 0, len(list.Items))
	for i := range list.Items {
		if list.Items[i].Spec.ProjectID == projectID && list.Items[i].DeletionTimestamp == nil {
			items = append(items, list.Items[i])
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	start := sort.Search(len(items), func(i int) bool { return items[i].Name > after })
	items = items[start:]
	limit := apipage.Clamp(pageSize, defaultPageSize, maxPageSize)
	if len(items) <= limit {
		return items, "", nil
	}
	return items[:limit], encodePageToken(items[limit-1].Name), nil
}

// DeleteBucket soft-deletes a Bucket by stamping spec.deletionRequestedAt.
// Calling it again keeps the original time, so the grace period never extends.
func (s *Service) DeleteBucket(ctx context.Context, projectID, name string) (*paasv1beta1.Bucket, error) {
	b, err := s.GetBucket(ctx, projectID, name)
	if err != nil {
		return nil, err
	}
	if b.DeletionTimestamp != nil {
		return nil, ErrBucketNotFound
	}
	if b.Spec.DeletionRequestedAt != nil {
		return b, nil
	}
	at := metav1.NewTime(s.now())
	b.Spec.DeletionRequestedAt = &at
	if err := s.client.Update(ctx, b); err != nil {
		return nil, fmt.Errorf("storage: delete bucket %s: %w", name, err)
	}
	return b, nil
}

// BucketETag covers what UpdateBucket can change. resourceVersion is not used:
// storage-controller moves it on writes that change nothing the caller can edit.
func BucketETag(b *paasv1beta1.Bucket) string {
	return etag.FromContent(managedlabel.Extract(b.Labels))
}

// UpdateBucketLabels replaces the reserved managed-by label of a Bucket (ADR-0130
// decision 16). Nothing else about a Bucket can change. A Bucket being purged is gone,
// like for RestoreBucket.
func (s *Service) UpdateBucketLabels(ctx context.Context, projectID, name string, labels map[string]string, tag string) (*paasv1beta1.Bucket, error) {
	if err := validateLabels(labels); err != nil {
		return nil, err
	}
	var updated *paasv1beta1.Bucket
	// storage-controller writes the same object (finalizers, status), so a conflict is routine:
	// read again, check the etag against the fresh labels and write.
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		b, err := s.GetBucket(ctx, projectID, name)
		if err != nil {
			return err
		}
		if b.DeletionTimestamp != nil {
			return ErrBucketNotFound
		}
		if err := etag.Check(BucketETag(b), tag); err != nil {
			return err
		}
		b.Labels = managedlabel.Merge(b.Labels, labels)
		if err := s.client.Update(ctx, b); err != nil {
			return err
		}
		updated = b
		return nil
	})
	switch {
	case apierrors.IsConflict(err):
		return nil, ErrConflict
	case errors.Is(err, ErrBucketNotFound), errors.Is(err, ErrInvalidArgument),
		errors.Is(err, etag.ErrRequired), errors.Is(err, etag.ErrMismatch):
		return nil, err
	case err != nil:
		return nil, fmt.Errorf("storage: update bucket %s labels: %w", name, err)
	}
	return updated, nil
}

// RestoreBucket cancels a pending soft delete. A bucket that is not pending
// deletion is returned unchanged; one already being purged is gone.
func (s *Service) RestoreBucket(ctx context.Context, projectID, name string) (*paasv1beta1.Bucket, error) {
	b, err := s.GetBucket(ctx, projectID, name)
	if err != nil {
		return nil, err
	}
	if b.DeletionTimestamp != nil {
		return nil, ErrBucketNotFound
	}
	if b.Spec.DeletionRequestedAt == nil {
		return b, nil
	}
	b.Spec.DeletionRequestedAt = nil
	if err := s.client.Update(ctx, b); err != nil {
		return nil, fmt.Errorf("storage: restore bucket %s: %w", name, err)
	}
	return b, nil
}

func encodePageToken(lastName string) string {
	return pagetoken.EncodeName(lastName)
}

func decodePageToken(token string) (string, error) {
	name, err := pagetoken.DecodeName(token)
	if err != nil {
		return "", invalidArgument("page_token is malformed")
	}
	return name, nil
}

// ResourceLimit is one count limit of a Project and how much of it is used
// (IMP-48).
type ResourceLimit struct {
	Resource string
	Limit    int
	Used     int
}

// GetLimits returns the Project's Bucket count limit and how many Buckets it
// has. The limit comes from the namespace's ResourceQuota, so an operator's
// override shows; before the first Bucket there is no quota yet and the
// configured limit is reported. The count is taken from the Buckets
// themselves: the quota's status.used is filled in by a kube-controller-manager
// loop and is empty whenever that has not synced.
func (s *Service) GetLimits(ctx context.Context, projectID string) ([]ResourceLimit, error) {
	if err := validateProjectID(projectID); err != nil {
		return nil, err
	}
	ns := NamespaceName(projectID)
	limit := ResourceLimit{Resource: "buckets", Limit: s.maxBuckets}

	var q corev1.ResourceQuota
	err := s.client.Get(ctx, types.NamespacedName{Namespace: ns, Name: bucketQuotaName}, &q)
	switch {
	case apierrors.IsNotFound(err):
		// No quota yet: nothing has been created in this Project.
	case err != nil:
		return nil, fmt.Errorf("storage: read bucket quota: %w", err)
	default:
		// status.hard is what the quota controller enforces; spec.hard is
		// authoritative until the controller has caught up.
		hard, ok := q.Status.Hard[bucketCountResource]
		if !ok {
			hard, ok = q.Spec.Hard[bucketCountResource]
		}
		if ok {
			limit.Limit = int(hard.Value())
		}
	}

	var buckets paasv1beta1.BucketList
	if err := s.client.List(ctx, &buckets, client.InNamespace(ns)); err != nil {
		return nil, fmt.Errorf("storage: count buckets: %w", err)
	}
	limit.Used = len(buckets.Items)
	return []ResourceLimit{limit}, nil
}
