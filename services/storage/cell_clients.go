package storage

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// Keys of the Secret a StorageCell's credentialsSecretRef points at. They
// replace the environment variables the single-backend wiring used
// (STORAGE_CONTROLLER_S3_* and STORAGE_ADMIN_STS_*). A process reads only the
// keys it needs: storage-controller the S3 pair, storage-admin the STS trio.
const (
	CellSecretKeyS3AccessKey  = "s3-access-key"
	CellSecretKeyS3SecretKey  = "s3-secret-key"
	CellSecretKeySTSAccessKey = "sts-access-key"
	CellSecretKeySTSSecretKey = "sts-secret-key"
	CellSecretKeySTSRoleARN   = "sts-role-arn"
)

// DefaultCellSecretRecheck is how often a cached client's Secret is read again
// to notice a rotated key. A change to the StorageCell itself is noticed on
// the next Get.
const DefaultCellSecretRecheck = 30 * time.Second

// ErrCellNotFound means no StorageCell has the requested name. A Bucket in
// that cell is reported Ready=False instead of failing the process (D8).
var ErrCellNotFound = errors.New("storage: storage cell not found")

// CellClient is everything one cell offers a process. A builder fills only
// what its process uses; the other fields stay nil.
type CellClient struct {
	Backend BucketBackend
	// System creates and expires system buckets (storage-admin).
	System SystemBucketBackend
	// Usage measures physical buckets in this cell (storage-controller).
	Usage  BucketUsageSource
	Issuer CredentialIssuer
	// Objects reads and writes small objects with issued credentials (storage-admin).
	Objects ObjectStore
	// PublicS3Endpoint is the s3_endpoint tenants receive for Buckets here.
	PublicS3Endpoint string
}

// CellResolver resolves a cell name to its client. *CellClients is the
// production implementation; it returns ErrCellNotFound for an unknown cell.
type CellResolver interface {
	Get(ctx context.Context, name string) (CellClient, error)
}

// CellClientBuilder turns a cell's spec and the data of its credentials Secret
// into a CellClient. It lives with the caller because the SeaweedFS clients
// are in a package that imports this one.
type CellClientBuilder func(spec paasv1beta1.StorageCellSpec, secret map[string][]byte) (CellClient, error)

// CellClients resolves a cell name to its client, building it from the
// StorageCell and its Secret and rebuilding it when either changes. A cell
// that cannot be built is an error for that cell only.
type CellClients struct {
	cells   client.Reader
	secrets client.Reader
	build   CellClientBuilder
	recheck time.Duration
	now     func() time.Time

	mu    sync.Mutex
	cache map[string]cachedCellClient
}

type cachedCellClient struct {
	client      CellClient
	cellRV      string
	secretRV    string
	secretCheck time.Time
}

// CellClientsOption customizes NewCellClients.
type CellClientsOption func(*CellClients)

// WithCellClock replaces the clock (tests).
func WithCellClock(now func() time.Time) CellClientsOption {
	return func(c *CellClients) { c.now = now }
}

// WithCellSecretRecheck sets how often a cached client's Secret is re-read.
func WithCellSecretRecheck(d time.Duration) CellClientsOption {
	return func(c *CellClients) { c.recheck = d }
}

// NewCellClients reads StorageCells from cells (an informer-backed reader is
// fine) and their Secrets from secrets (use an uncached reader so the process
// needs no cluster-wide Secret watch).
func NewCellClients(cells, secrets client.Reader, build CellClientBuilder, opts ...CellClientsOption) *CellClients {
	c := &CellClients{
		cells: cells, secrets: secrets, build: build,
		recheck: DefaultCellSecretRecheck, now: time.Now,
		cache: make(map[string]cachedCellClient),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Get returns the client for the named cell, or ErrCellNotFound.
func (c *CellClients) Get(ctx context.Context, name string) (CellClient, error) {
	var cell paasv1beta1.StorageCell
	if err := c.cells.Get(ctx, client.ObjectKey{Name: name}, &cell); err != nil {
		if apierrors.IsNotFound(err) {
			c.evict(name)
			return CellClient{}, fmt.Errorf("%w: %q", ErrCellNotFound, name)
		}
		return CellClient{}, fmt.Errorf("storage: get storage cell %q: %w", name, err)
	}

	c.mu.Lock()
	cached, ok := c.cache[name]
	c.mu.Unlock()
	now := c.now()
	if ok && cached.cellRV == cell.ResourceVersion && now.Sub(cached.secretCheck) < c.recheck {
		return cached.client, nil
	}

	secret, err := c.readSecret(ctx, cell.Spec.CredentialsSecretRef)
	if err != nil {
		return CellClient{}, fmt.Errorf("storage: storage cell %q: %w", name, err)
	}
	if ok && cached.cellRV == cell.ResourceVersion && cached.secretRV == secret.ResourceVersion {
		cached.secretCheck = now
		c.store(name, cached)
		return cached.client, nil
	}
	built, err := c.build(cell.Spec, secret.Data)
	if err != nil {
		return CellClient{}, fmt.Errorf("storage: build client for storage cell %q: %w", name, err)
	}
	c.store(name, cachedCellClient{client: built, cellRV: cell.ResourceVersion, secretRV: secret.ResourceVersion, secretCheck: now})
	return built, nil
}

func (c *CellClients) readSecret(ctx context.Context, ref paasv1beta1.StorageCellSecretRef) (corev1.Secret, error) {
	var secret corev1.Secret
	if err := c.secrets.Get(ctx, client.ObjectKey{Namespace: ref.Namespace, Name: ref.Name}, &secret); err != nil {
		return corev1.Secret{}, fmt.Errorf("read credentials secret %s/%s: %w", ref.Namespace, ref.Name, err)
	}
	return secret, nil
}

func (c *CellClients) store(name string, v cachedCellClient) {
	c.mu.Lock()
	c.cache[name] = v
	c.mu.Unlock()
}

func (c *CellClients) evict(name string) {
	c.mu.Lock()
	delete(c.cache, name)
	c.mu.Unlock()
}
