// Package backupcreds supplies the S3 credentials the Barman Cloud plugin reads from a Secret in
// every Environment Namespace that holds a Database (ADR-0118 Decision 7). The credentials are
// the Storage Service's short-lived STS set for the sys-database-backups bucket (ADR-0092), so
// the Secret is rewritten before each set expires; no long-lived key is stored.
package backupcreds

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"time"

	"google.golang.org/grpc"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// BucketPurpose is the purpose of the backups bucket: the Storage Service names the bucket
// sys-<caller service>-<purpose>, so the "database" service's "backups" is sys-database-backups.
const BucketPurpose = "backups"

// Secret keys the ObjectStore's s3Credentials point at (services/orchestrator buildObjectStore).
const (
	KeyAccessKeyID     = "ACCESS_KEY_ID"
	KeySecretAccessKey = "ACCESS_SECRET_KEY"
	KeySessionToken    = "ACCESS_SESSION_TOKEN"
)

const (
	// refreshMargin is how long before expiry a new set is fetched. The Secret is rewritten then,
	// leaving the plugin that long to pick it up before the old key stops working.
	refreshMargin = 20 * time.Minute
	// retryInterval is the retry delay when Storage fails but the held set is still valid.
	retryInterval = time.Minute
	// storageTimeout bounds one Storage call; the lock is held across it so that concurrent
	// reconciles share the fetch.
	storageTimeout = 10 * time.Second
)

// ObjectStoreGVK is the Barman Cloud plugin's ObjectStore, which the Orchestrator creates once per
// Namespace that holds a Database.
var ObjectStoreGVK = schema.GroupVersionKind{Group: "barmancloud.cnpg.io", Version: "v1", Kind: "ObjectStore"}

// StorageClient is the part of StoragePlatformAdminService the Reconciler calls.
type StorageClient interface {
	EnsureSystemBucket(ctx context.Context, in *storagev1.EnsureSystemBucketRequest, opts ...grpc.CallOption) (*storagev1.EnsureSystemBucketResponse, error)
	GetSystemBucketCredentials(ctx context.Context, in *storagev1.GetSystemBucketCredentialsRequest, opts ...grpc.CallOption) (*storagev1.GetStorageCredentialsResponse, error)
}

// Reconciler keeps one credential Secret next to each ObjectStore. The STS set is confined to the
// ObjectStore's Project prefix of the backups bucket (IMP-11), so a Secret read from one Project's
// Namespace reaches no other Project's backups. A Project's Namespaces share one set, fetched once
// and renewed before it expires, so Storage sees one call per Project per period.
type Reconciler struct {
	client.Client
	Storage StorageClient
	// ObjectStoreName is the name of the ObjectStore to serve (PLATFORM_DATABASE_BACKUP_OBJECT_STORE);
	// ObjectStores with any other name are not ours.
	ObjectStoreName string
	// SecretName is the Secret the ObjectStore reads (PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET).
	SecretName string
	// Now is time.Now unless a test replaces it.
	Now func() time.Time
	// RetryInterval spaces the attempts of EnsureBucket; retryInterval when zero.
	RetryInterval time.Duration

	mu            sync.Mutex
	bucketEnsured bool
	held          map[string]credentials // by Project id
}

type credentials struct {
	accessKeyID     string
	secretAccessKey string
	sessionToken    string
	expiration      time.Time
}

func (c credentials) data() map[string][]byte {
	return map[string][]byte{
		KeyAccessKeyID:     []byte(c.accessKeyID),
		KeySecretAccessKey: []byte(c.secretAccessKey),
		KeySessionToken:    []byte(c.sessionToken),
	}
}

func (r *Reconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// SetupWithManager watches the ObjectStores of the configured name. It does not watch Secrets:
// that would cache every Secret of the cluster. A deleted Secret comes back at the next renewal.
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	if err := mgr.Add(manager.RunnableFunc(r.EnsureBucket)); err != nil {
		return fmt.Errorf("add bucket runnable: %w", err)
	}
	store := &unstructured.Unstructured{}
	store.SetGroupVersionKind(ObjectStoreGVK)
	byName := predicate.NewPredicateFuncs(func(o client.Object) bool { return o.GetName() == r.ObjectStoreName })
	return ctrl.NewControllerManagedBy(mgr).
		Named("database-backup-credentials").
		For(store, builder.WithPredicates(byName)).
		Complete(r)
}

// EnsureBucket creates the backups bucket without waiting for the first ObjectStore, retrying
// until Storage answers or ctx ends. backup-replicator copies the bucket in every installation and
// takes a missing one for lost backups, so it has to exist before the first tenant Database.
func (r *Reconciler) EnsureBucket(ctx context.Context) error {
	interval := r.RetryInterval
	if interval == 0 {
		interval = retryInterval
	}
	for {
		err := r.ensureBucketWithTimeout(ctx)
		if err == nil {
			return nil
		}
		ctrl.LoggerFrom(ctx).Error(err, "creating the backups bucket; retrying")
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

func (r *Reconciler) ensureBucketWithTimeout(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, storageTimeout)
	defer cancel()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ensureBucketLocked(ctx)
}

// ensureBucketLocked creates the bucket once per process. r.mu must be held.
func (r *Reconciler) ensureBucketLocked(ctx context.Context) error {
	if r.bucketEnsured {
		return nil
	}
	if _, err := r.Storage.EnsureSystemBucket(ctx, &storagev1.EnsureSystemBucketRequest{Purpose: BucketPurpose}); err != nil {
		return fmt.Errorf("ensure %q system bucket: %w", BucketPurpose, err)
	}
	r.bucketEnsured = true
	return nil
}

// Reconcile writes the Secret for the ObjectStore in req's Namespace and asks to be called again
// before the credentials in it expire.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if req.Name != r.ObjectStoreName {
		return ctrl.Result{}, nil
	}
	store := &unstructured.Unstructured{}
	store.SetGroupVersionKind(ObjectStoreGVK)
	if err := r.Get(ctx, req.NamespacedName, store); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !store.GetDeletionTimestamp().IsZero() {
		return ctrl.Result{}, nil
	}

	projectID := store.GetLabels()[paasv1beta1.LabelProjectID]
	if projectID == "" {
		// Without the Project there is no prefix to confine the set to; a whole-bucket set is
		// exactly what this reconciler must not hand out.
		return ctrl.Result{}, fmt.Errorf("ObjectStore %s has no %s label", req.NamespacedName, paasv1beta1.LabelProjectID)
	}
	creds, renewErr, err := r.credentials(ctx, projectID)
	if err != nil {
		return ctrl.Result{}, err
	}
	if err := r.writeSecret(ctx, store, creds); err != nil {
		return ctrl.Result{}, err
	}
	if renewErr != nil {
		// The held set still works but could not be renewed; try again soon, not at its expiry.
		ctrl.LoggerFrom(ctx).Error(renewErr, "renewing backup credentials; serving the held set", "expires", creds.expiration)
		return ctrl.Result{RequeueAfter: retryInterval}, nil
	}
	return ctrl.Result{RequeueAfter: creds.expiration.Sub(r.now()) - refreshMargin}, nil
}

// credentials returns a set valid beyond refreshMargin, fetching one when needed. If the fetch
// fails but the held set has not expired it returns that set with the fetch error as renewErr;
// with nothing valid held it fails with err.
func (r *Reconciler) credentials(ctx context.Context, projectID string) (creds credentials, renewErr, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	held := r.held[projectID]
	if held.expiration.Sub(r.now()) > refreshMargin {
		return held, nil, nil
	}
	fresh, fetchErr := r.fetch(ctx, projectID)
	if fetchErr == nil {
		if r.held == nil {
			r.held = map[string]credentials{}
		}
		r.held[projectID] = fresh
		return fresh, nil, nil
	}
	if held.expiration.After(r.now()) {
		return held, fetchErr, nil
	}
	return credentials{}, nil, fetchErr
}

func (r *Reconciler) fetch(ctx context.Context, projectID string) (credentials, error) {
	ctx, cancel := context.WithTimeout(ctx, storageTimeout)
	defer cancel()

	if err := r.ensureBucketLocked(ctx); err != nil {
		return credentials{}, err
	}
	resp, err := r.Storage.GetSystemBucketCredentials(ctx, &storagev1.GetSystemBucketCredentialsRequest{
		Purpose: BucketPurpose,
		// The Project's own prefix: the path buildObjectStore archives under.
		Prefix: projectID,
		// Read for restores, write for archiving, delete for the retention policy's pruning.
		Accesses: []storagev1.DataAccess{
			storagev1.DataAccess_DATA_ACCESS_READ,
			storagev1.DataAccess_DATA_ACCESS_WRITE,
			storagev1.DataAccess_DATA_ACCESS_DELETE,
		},
	})
	if err != nil {
		return credentials{}, fmt.Errorf("get %q system bucket credentials: %w", BucketPurpose, err)
	}
	if resp.GetAccessKeyId() == "" || resp.GetSecretAccessKey() == "" || resp.GetSessionToken() == "" || resp.GetExpireTime() == nil {
		return credentials{}, errors.New("storage returned incomplete credentials")
	}
	creds := credentials{
		accessKeyID:     resp.GetAccessKeyId(),
		secretAccessKey: resp.GetSecretAccessKey(),
		sessionToken:    resp.GetSessionToken(),
		expiration:      resp.GetExpireTime().AsTime(),
	}
	if !creds.expiration.After(r.now()) {
		return credentials{}, fmt.Errorf("storage returned credentials already expired at %s", creds.expiration.Format(time.RFC3339))
	}
	return creds, nil
}

// writeSecret creates or repairs the Secret. It is owned by the ObjectStore, so deleting the
// ObjectStore (with the Namespace's last Database) collects it.
func (r *Reconciler) writeSecret(ctx context.Context, store *unstructured.Unstructured, creds credentials) error {
	owner := metav1.OwnerReference{
		APIVersion: ObjectStoreGVK.GroupVersion().String(),
		Kind:       ObjectStoreGVK.Kind,
		Name:       store.GetName(),
		UID:        store.GetUID(),
	}
	key := client.ObjectKey{Namespace: store.GetNamespace(), Name: r.SecretName}
	existing := &corev1.Secret{}
	err := r.Get(ctx, key, existing)
	switch {
	case apierrors.IsNotFound(err):
		secret := &corev1.Secret{
			Namespace: key.Namespace, Name: key.Name, OwnerReferences: []metav1.OwnerReference{owner},
			Type: corev1.SecretTypeOpaque,
			Data: creds.data(),
		}
		if err := r.Create(ctx, secret); err != nil {
			return fmt.Errorf("create Secret %s: %w", key, err)
		}
		return nil
	case err != nil:
		return fmt.Errorf("get Secret %s: %w", key, err)
	}
	if reflect.DeepEqual(existing.Data, creds.data()) {
		return nil
	}
	existing.Data = creds.data()
	existing.OwnerReferences = []metav1.OwnerReference{owner}
	if err := r.Update(ctx, existing); err != nil {
		return fmt.Errorf("update Secret %s: %w", key, err)
	}
	return nil
}
