package kv

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/kvsecret"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/namereserve"
	"github.com/lon9/minerva/pkg/pagetoken"
	"github.com/lon9/minerva/pkg/resname"
	"github.com/lon9/minerva/pkg/workloadid"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
	// kvNameScope is the namereserve scope of KVStore names: KVStores are unique among
	// themselves only.
	kvNameScope = "kv"
)

// Service implements the KVStore operations. There is no database of its own: the KVStore CRDs
// in the environments' Namespaces are the source of truth.
type Service struct {
	client client.Client
	envs   *envensure.Ensurer
	newID  func() string
	// quota is nil unless Project Service quota is wired in (WithQuota).
	quota  QuotaReserver
	limits Limits
	now    func() time.Time
}

// Option customises a Service.
type Option func(*Service)

// WithIDGenerator replaces the KVStore id generator (tests use it to get predictable ids).
func WithIDGenerator(newID func() string) Option {
	return func(s *Service) { s.newID = newID }
}

// WithLimits replaces DefaultLimits.
func WithLimits(l Limits) Option {
	return func(s *Service) { s.limits = l }
}

// WithClock replaces the wall clock, which dates the certificates issued for a KVStore.
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// NewService wires a Service over a Kubernetes client and Project Service's environment directory.
func NewService(c client.Client, envs envensure.Directory, opts ...Option) *Service {
	s := &Service{
		client: c,
		envs:   envensure.New(c, envs),
		newID:  func() string { return workloadid.New(workloadid.KV) },
		limits: DefaultLimits,
		now:    time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// CreateKVStore creates the KVStore's Secrets and then the KVStore in the environment's
// Namespace. The Secrets come first so the Pod finds them mounted; the Reconciler leaves the
// KVStore Provisioning until they exist. It returns *envensure.NamespaceNotReadyError
// (retryable) until the Orchestrator has created that Namespace.
func (s *Service) CreateKVStore(ctx context.Context, in CreateInput) (*paasv1beta1.KVStore, error) {
	spec, err := resolveCreate(in)
	if err != nil {
		return nil, err
	}
	if err := validateLabels(in.Labels); err != nil {
		return nil, err
	}
	if err := s.envs.Ensure(ctx, in.ProjectID, in.EnvironmentID); err != nil {
		return nil, err
	}
	namespace := paasv1beta1.NamespaceName(in.EnvironmentID)
	if err := s.requireFreeName(ctx, namespace, spec.Name); err != nil {
		return nil, err
	}
	kvName := s.newID()
	reservation, err := namereserve.Reserve(ctx, s.client, namespace, kvNameScope, spec.Name, kvName, s.kvExists(namespace))
	if errors.Is(err, namereserve.ErrTaken) {
		return nil, ErrDuplicateName
	}
	if err != nil {
		return nil, fmt.Errorf("kv: reserve name: %w", err)
	}
	kv, err := s.createReserved(ctx, in, spec, namespace, kvName, reservation)
	if err != nil {
		if relErr := reservation.Release(ctx); relErr != nil {
			err = fmt.Errorf("%w (and releasing the name failed: %v)", err, relErr)
		}
		return nil, err
	}
	return kv, nil
}

// createReserved checks the limits, reserves the quota and creates the Secrets and the KVStore,
// for a caller that already holds the name. It returns the quota it took if it fails, and leaves
// releasing the name to the caller.
func (s *Service) createReserved(ctx context.Context, in CreateInput, spec paasv1beta1.KVStoreSpec, namespace, kvName string, reservation *namereserve.Reservation) (*paasv1beta1.KVStore, error) {
	existing, err := s.projectKVStores(ctx, in.ProjectID)
	if err != nil {
		return nil, err
	}
	if err := s.limits.checkCreate(usageOf(existing, ""), spec); err != nil {
		return nil, err
	}
	units := QuotaUnits(spec)
	if s.quota != nil {
		if err := s.quota.ReserveKVStores(ctx, in.ProjectID, units); err != nil {
			return nil, err
		}
	}
	kv := newKVStore(kvName, namespace, in, spec)
	secrets, err := s.createSecrets(ctx, kv)
	if err != nil {
		s.returnUnits(ctx, in.ProjectID, units)
		return nil, err
	}
	if err := s.client.Create(ctx, kv); err != nil {
		// A timeout does not say whether the KVStore was made, and one without its
		// Secrets would never start: remove it before them.
		if !apierrors.IsAlreadyExists(err) {
			cleanup, cancel := finishing(ctx)
			defer cancel()
			if delErr := s.client.Delete(cleanup, kv); delErr != nil && !apierrors.IsNotFound(delErr) {
				// It may exist, so its Secrets stay; the quota is corrected by the periodic report.
				return nil, fmt.Errorf("kv: create kvstore: %w (and removing it failed: %v)", err, delErr)
			}
		}
		s.deleteSecrets(ctx, secrets)
		s.returnUnits(ctx, in.ProjectID, units)
		return nil, fmt.Errorf("kv: create kvstore: %w", err)
	}
	if err := s.adoptSecrets(ctx, kv, secrets); err != nil {
		// Without the owner the Secrets would outlive the KVStore, so undo the create.
		if delErr := s.client.Delete(ctx, kv); delErr != nil && !apierrors.IsNotFound(delErr) {
			err = fmt.Errorf("%w (and removing the kvstore failed: %v)", err, delErr)
		}
		s.deleteSecrets(ctx, secrets)
		s.returnUnits(ctx, in.ProjectID, units)
		return nil, err
	}
	if err := reservation.Attach(ctx, kv); err != nil {
		if delErr := s.client.Delete(ctx, kv); delErr != nil && !apierrors.IsNotFound(delErr) {
			err = fmt.Errorf("%w (and removing the kvstore failed: %v)", err, delErr)
		}
		s.returnUnits(ctx, in.ProjectID, units)
		return nil, fmt.Errorf("kv: reserve name: %w", err)
	}
	return kv, nil
}

// createSecrets writes the connection and server Secrets of kv. They are labelled with the
// KVStore's ids and carry no owner yet (the KVStore does not exist); adoptSecrets adds it.
func (s *Service) createSecrets(ctx context.Context, kv *paasv1beta1.KVStore) ([]*corev1.Secret, error) {
	password, err := kvsecret.NewPassword()
	if err != nil {
		return nil, fmt.Errorf("kv: %w", err)
	}
	material, err := kvsecret.Generate(kvsecret.Store{ID: kv.Name, Name: kv.Spec.Name, Namespace: kv.Namespace}, password, s.now())
	if err != nil {
		return nil, fmt.Errorf("kv: generate secrets: %w", err)
	}
	labels := map[string]string{
		paasv1beta1.LabelProjectID:     kv.Labels[paasv1beta1.LabelProjectID],
		paasv1beta1.LabelEnvironmentID: kv.Labels[paasv1beta1.LabelEnvironmentID],
		paasv1beta1.LabelKVID:          kv.Name,
	}
	secrets := []*corev1.Secret{
		newSecret(kv.Namespace, kvsecret.ConnSecretName(kv.Name), labels, material.Conn),
		newSecret(kv.Namespace, kvsecret.ServerSecretName(kv.Name), labels, material.Server),
	}
	for i, secret := range secrets {
		if err := s.client.Create(ctx, secret); err != nil {
			s.deleteSecrets(ctx, secrets[:i])
			return nil, fmt.Errorf("kv: create secret %s: %w", secret.Name, err)
		}
	}
	return secrets, nil
}

func newSecret(namespace, name string, labels map[string]string, data map[string][]byte) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Labels: copyLabels(labels)},
		Type:       corev1.SecretTypeOpaque,
		Data:       data,
	}
}

func copyLabels(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// adoptSecrets makes the KVStore the owner of its Secrets, so deleting the KVStore (once its
// finalizer has seen the Pod go) garbage-collects them.
func (s *Service) adoptSecrets(ctx context.Context, kv *paasv1beta1.KVStore, secrets []*corev1.Secret) error {
	owner := metav1.OwnerReference{APIVersion: paasv1beta1.GroupVersion.String(), Kind: "KVStore", Name: kv.Name, UID: kv.UID}
	for _, secret := range secrets {
		secret.OwnerReferences = []metav1.OwnerReference{owner}
		if err := s.client.Update(ctx, secret); err != nil {
			return fmt.Errorf("kv: adopt secret %s: %w", secret.Name, err)
		}
	}
	return nil
}

// deleteSecrets removes Secrets that never got an owner; best effort, as the create is failing already.
func (s *Service) deleteSecrets(ctx context.Context, secrets []*corev1.Secret) {
	for _, secret := range secrets {
		_ = s.client.Delete(context.WithoutCancel(ctx), secret)
	}
}

// kvExists tells namereserve whether the KVStore a reservation was made for has been created.
func (s *Service) kvExists(namespace string) namereserve.HolderExists {
	return func(ctx context.Context, name string) (bool, error) {
		var kv paasv1beta1.KVStore
		err := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &kv)
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return err == nil, err
	}
}

// resolveCreate validates a create request and turns it into the KVStore spec to store.
func resolveCreate(in CreateInput) (paasv1beta1.KVStoreSpec, error) {
	if err := validateScope(in.ProjectID, in.EnvironmentID); err != nil {
		return paasv1beta1.KVStoreSpec{}, err
	}
	if err := resname.Validate(in.Name); err != nil {
		return paasv1beta1.KVStoreSpec{}, invalidArgument("name: %v", err)
	}
	displayName := in.DisplayName
	if displayName == "" {
		displayName = in.Name
	}
	displayName, err := normalizeDisplayName(displayName)
	if err != nil {
		return paasv1beta1.KVStoreSpec{}, err
	}
	if err := validatePlan(in.Plan); err != nil {
		return paasv1beta1.KVStoreSpec{}, err
	}
	eviction := in.EvictionPolicy
	if eviction == "" {
		eviction = paasv1beta1.KVEvictionAllKeysLRU
	}
	if err := validateEviction(eviction); err != nil {
		return paasv1beta1.KVStoreSpec{}, err
	}
	return paasv1beta1.KVStoreSpec{
		Name:           in.Name,
		DisplayName:    displayName,
		Plan:           in.Plan,
		EvictionPolicy: eviction,
		Persistence:    paasv1beta1.KVPersistenceNone,
	}, nil
}

func newKVStore(name, namespace string, in CreateInput, spec paasv1beta1.KVStoreSpec) *paasv1beta1.KVStore {
	return &paasv1beta1.KVStore{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels: managedlabel.Merge(map[string]string{
				paasv1beta1.LabelProjectID:     in.ProjectID,
				paasv1beta1.LabelEnvironmentID: in.EnvironmentID,
				paasv1beta1.LabelKVID:          name,
				paasv1beta1.LabelName:          in.Name,
			}, in.Labels),
		},
		Spec: spec,
	}
}

// GetKVStore returns one KVStore. An environment that belongs to another project is reported
// exactly like a missing KVStore.
func (s *Service) GetKVStore(ctx context.Context, projectID, environmentID, kvID string) (*paasv1beta1.KVStore, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if err := validateKVID(kvID); err != nil {
		return nil, err
	}
	if err := s.requireOwnedEnvironment(ctx, projectID, environmentID); err != nil {
		return nil, err
	}
	var kv paasv1beta1.KVStore
	err := s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: kvID}, &kv)
	if apierrors.IsNotFound(err) {
		return nil, ErrKVStoreNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("kv: get kvstore %s: %w", kvID, err)
	}
	return &kv, nil
}

// ListKVStores pages through the environment's KVStores in id order; a non-empty name keeps only
// the KVStore with that name. An environment with no Environment CRD yet has no KVStores.
func (s *Service) ListKVStores(ctx context.Context, projectID, environmentID, name string, pageSize int, pageToken string) ([]paasv1beta1.KVStore, string, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, "", err
	}
	exists, err := s.envs.ListScope(ctx, projectID, environmentID)
	if err != nil {
		return nil, "", err
	}
	if !exists {
		return nil, "", nil
	}
	after, err := pagetoken.DecodeName(pageToken)
	if err != nil {
		return nil, "", invalidArgument("page_token is malformed")
	}
	opts := []client.ListOption{client.InNamespace(paasv1beta1.NamespaceName(environmentID))}
	if name != "" {
		opts = append(opts, client.MatchingLabels{paasv1beta1.LabelName: name})
	}
	var list paasv1beta1.KVStoreList
	if err := s.client.List(ctx, &list, opts...); err != nil {
		return nil, "", fmt.Errorf("kv: list kvstores: %w", err)
	}
	items := list.Items
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	start := sort.Search(len(items), func(i int) bool { return items[i].Name > after })
	items = items[start:]
	limit := apipage.Clamp(pageSize, defaultPageSize, maxPageSize)
	if len(items) <= limit {
		return items, "", nil
	}
	return items[:limit], pagetoken.EncodeName(items[limit-1].Name), nil
}

// UpdateKVStore changes the fields of in.Resource named in in.UpdateMask. name is immutable
// (fieldmask.ErrImmutable unless set to the current value) and a stale etag is refused with
// etag.ErrMismatch.
func (s *Service) UpdateKVStore(ctx context.Context, in UpdateInput) (*paasv1beta1.KVStore, error) {
	resource := in.Resource
	if resource == nil {
		resource = &kvv1.KVStore{}
	}
	paths, err := fieldmask.Resolve(resource, in.UpdateMask)
	if err != nil {
		return nil, invalidArgument("%v", err)
	}
	var updated *paasv1beta1.KVStore
	err = retry.OnError(retry.DefaultRetry, func(err error) bool { return errors.Is(err, ErrConflict) }, func() error {
		var err error
		updated, err = s.updateOnce(ctx, in, resource, paths)
		return err
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// updateOnce reads the KVStore and writes the change back. The Orchestrator writes the same
// object (finalizers, status), so a conflict is routine and UpdateKVStore reads and writes again.
func (s *Service) updateOnce(ctx context.Context, in UpdateInput, resource *kvv1.KVStore, paths []string) (*paasv1beta1.KVStore, error) {
	kv, err := s.GetKVStore(ctx, in.ProjectID, in.EnvironmentID, in.KVID)
	if err != nil {
		return nil, err
	}
	if kv.DeletionTimestamp != nil {
		return nil, ErrKVStoreDeleting
	}
	current := kvToProto(kv)
	if err := fieldmask.CheckImmutable(current, resource, paths); err != nil {
		return nil, err
	}
	change, err := changeFromMask(paths, resource)
	if err != nil {
		return nil, err
	}
	if err := etag.Check(current.GetEtag(), resource.GetEtag()); err != nil {
		return nil, err
	}
	next, err := applyChange(kv.Spec, change)
	if err != nil {
		return nil, err
	}
	if err := s.admitGrowth(ctx, kv, next); err != nil {
		return nil, err
	}
	if change.LabelsSet {
		kv.Labels = managedlabel.Merge(kv.Labels, change.Labels)
	}
	return s.writeUpdate(ctx, kv, next)
}

// writeUpdate stores next, reserving the extra QuotaUnits a bigger plan needs before the write
// and returning the freed ones after it, so a refused write never leaves capacity held.
func (s *Service) writeUpdate(ctx context.Context, kv *paasv1beta1.KVStore, next paasv1beta1.KVStoreSpec) (*paasv1beta1.KVStore, error) {
	projectID := kv.Labels[paasv1beta1.LabelProjectID]
	delta := QuotaUnits(next) - QuotaUnits(kv.Spec)
	if s.quota != nil && delta > 0 {
		if err := s.quota.ReserveKVStores(ctx, projectID, delta); err != nil {
			return nil, err
		}
	}
	kv.Spec = next
	out, err := s.write(ctx, kv)
	switch {
	case err != nil && delta > 0:
		s.returnUnits(ctx, projectID, delta)
	case err == nil && delta < 0:
		s.returnUnits(ctx, projectID, -delta)
	}
	return out, err
}

// applyChange returns the spec current would have after change, or the reason it is not allowed.
func applyChange(current paasv1beta1.KVStoreSpec, change specChange) (paasv1beta1.KVStoreSpec, error) {
	next := current
	if change.DisplayName != nil {
		name, err := normalizeDisplayName(*change.DisplayName)
		if err != nil {
			return next, err
		}
		next.DisplayName = name
	}
	if change.Plan != nil {
		if err := validatePlan(*change.Plan); err != nil {
			return next, err
		}
		next.Plan = *change.Plan
	}
	if change.EvictionPolicy != nil {
		if err := validateEviction(*change.EvictionPolicy); err != nil {
			return next, err
		}
		next.EvictionPolicy = *change.EvictionPolicy
	}
	return next, nil
}

// admitGrowth checks room under the Project's limits when the plan gets bigger. A change that
// grows nothing is never refused here.
func (s *Service) admitGrowth(ctx context.Context, kv *paasv1beta1.KVStore, next paasv1beta1.KVStoreSpec) error {
	if planMaxmemoryMiB[next.Plan] <= planMaxmemoryMiB[kv.Spec.Plan] {
		return nil
	}
	existing, err := s.projectKVStores(ctx, kv.Labels[paasv1beta1.LabelProjectID])
	if err != nil {
		return err
	}
	return s.limits.checkGrowth(usageOf(existing, kv.Name), kv.Spec, next)
}

// DeleteKVStore deletes the KVStore CRD only. The Orchestrator's finalizer removes the Deployment
// and waits for the Pod to go; the Secrets are owned by the KVStore and go with it.
// A KVStore already being deleted is not an error.
func (s *Service) DeleteKVStore(ctx context.Context, projectID, environmentID, kvID string) error {
	kv, err := s.GetKVStore(ctx, projectID, environmentID, kvID)
	if err != nil {
		return err
	}
	if kv.DeletionTimestamp != nil {
		return nil
	}
	err = s.client.Delete(ctx, kv)
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("kv: delete kvstore %s: %w", kvID, err)
	}
	// Only the delete that actually removed it returns the units; a concurrent delete that lost
	// the race (NotFound) must not return them a second time.
	if err == nil {
		s.returnUnits(ctx, projectID, QuotaUnits(kv.Spec))
	}
	return nil
}

// StopKVStore removes the Pod (spec.suspended). The contents are lost. Idempotent.
func (s *Service) StopKVStore(ctx context.Context, projectID, environmentID, kvID string) (*paasv1beta1.KVStore, error) {
	return s.setSuspended(ctx, projectID, environmentID, kvID, true)
}

// StartKVStore runs a stopped KVStore again, empty. Idempotent.
func (s *Service) StartKVStore(ctx context.Context, projectID, environmentID, kvID string) (*paasv1beta1.KVStore, error) {
	return s.setSuspended(ctx, projectID, environmentID, kvID, false)
}

func (s *Service) setSuspended(ctx context.Context, projectID, environmentID, kvID string, suspended bool) (*paasv1beta1.KVStore, error) {
	kv, err := s.GetKVStore(ctx, projectID, environmentID, kvID)
	if err != nil {
		return nil, err
	}
	if kv.DeletionTimestamp != nil {
		return nil, ErrKVStoreDeleting
	}
	if kv.Spec.Suspended == suspended {
		return kv, nil
	}
	kv.Spec.Suspended = suspended
	return s.write(ctx, kv)
}

// write stores kv, mapping an optimistic-concurrency failure to ErrConflict.
func (s *Service) write(ctx context.Context, kv *paasv1beta1.KVStore) (*paasv1beta1.KVStore, error) {
	if err := s.client.Update(ctx, kv); err != nil {
		if apierrors.IsConflict(err) {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("kv: update kvstore %s: %w", kv.Name, err)
	}
	return kv, nil
}

// projectKVStores lists every KVStore of the Project on the cluster the request is routed to,
// across its Environments. KVStores being deleted are included: they still hold their memory
// until the Orchestrator's finalizer is done.
func (s *Service) projectKVStores(ctx context.Context, projectID string) ([]paasv1beta1.KVStore, error) {
	var list paasv1beta1.KVStoreList
	if err := s.client.List(ctx, &list, client.MatchingLabels{paasv1beta1.LabelProjectID: projectID}); err != nil {
		return nil, fmt.Errorf("kv: list project kvstores: %w", err)
	}
	return list.Items, nil
}

// requireFreeName rejects a name another KVStore in the Namespace already uses, before a
// reservation is taken. The reservation is what makes the name unique.
func (s *Service) requireFreeName(ctx context.Context, namespace, name string) error {
	var list paasv1beta1.KVStoreList
	if err := s.client.List(ctx, &list, client.InNamespace(namespace), client.MatchingLabels{paasv1beta1.LabelName: name}); err != nil {
		return fmt.Errorf("kv: list kvstores: %w", err)
	}
	if len(list.Items) > 0 {
		return ErrDuplicateName
	}
	return nil
}

// requireOwnedEnvironment checks the Environment CRD exists and belongs to the project, mapping
// both failures to NotFound so ids do not leak.
func (s *Service) requireOwnedEnvironment(ctx context.Context, projectID, environmentID string) error {
	_, err := s.envs.Existing(ctx, projectID, environmentID)
	if errors.Is(err, envensure.ErrCRDMissing) || errors.Is(err, envensure.ErrProjectMismatch) {
		return ErrKVStoreNotFound
	}
	return err
}

// finishTimeout bounds the writes that complete or undo a change already begun.
const finishTimeout = 10 * time.Second

// finishing is for writes that must happen even if the caller has gone.
func finishing(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
}
