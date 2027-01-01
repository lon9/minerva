package database

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/namereserve"
	"github.com/lon9/minerva/pkg/pagetoken"
	"github.com/lon9/minerva/pkg/resname"
	"github.com/lon9/minerva/pkg/workloadid"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
)

// Service implements the Database operations. There is no database of its own: the Database
// CRDs in the environments' Namespaces are the source of truth (docs/design/database-service-design.md
// 2章, ADR-0082).
type Service struct {
	client client.Client
	envs   *envensure.Ensurer
	newID  func() string
	// quota is nil unless Project Service quota is wired in (WithQuota).
	quota  QuotaReserver
	limits Limits
	// usage is nil unless a metrics backend is wired in (WithUsageSource).
	usage UsageSource
	// storageClass is the class volume expansion is checked against; empty means the
	// cluster's default class, which is what the Orchestrator provisions from.
	storageClass string
	// backups is nil unless backup cleanup is wired in (WithBackupCleaner).
	backups databaseBackupCleaner
	// projectCluster is nil on a single-cluster deployment (WithProjectCluster).
	projectCluster ProjectClusterLookup
	// now is the clock; tests replace it.
	now func() time.Time
}

// ProjectClusterLookup returns the workload cluster a Project runs on, or "" if
// it has no Environment yet and therefore runs nowhere.
type ProjectClusterLookup func(ctx context.Context, projectID string) (string, error)

// WithProjectCluster lets the Project-wide reads, whose requests name no
// Environment, find their cluster.
func WithProjectCluster(lookup ProjectClusterLookup) Option {
	return func(s *Service) { s.projectCluster = lookup }
}

// databaseBackupCleaner is the part of *BackupCleaner DeleteDatabase needs.
type databaseBackupCleaner interface {
	ExpireDatabase(ctx context.Context, projectID, databaseID string) error
}

// WithBackupCleaner makes DeleteDatabase schedule the deleted Database's backups for removal.
func WithBackupCleaner(c databaseBackupCleaner) Option {
	return func(s *Service) { s.backups = c }
}

// Option customises a Service.
type Option func(*Service)

// WithIDGenerator replaces the Database id generator (tests use it to get predictable ids).
func WithIDGenerator(newID func() string) Option {
	return func(s *Service) { s.newID = newID }
}

// WithLimits replaces DefaultLimits.
func WithLimits(l Limits) Option {
	return func(s *Service) { s.limits = l }
}

// WithStorageClass names the StorageClass that volume expansion is checked against, for a
// cluster whose Databases are not provisioned from the default class.
func WithStorageClass(name string) Option {
	return func(s *Service) { s.storageClass = name }
}

// WithClock replaces the wall clock, which names manual backups and bounds a restore's target.
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// NewService wires a Service over a Kubernetes client and Project Service's environment
// directory.
func NewService(c client.Client, envs envensure.Directory, opts ...Option) *Service {
	s := &Service{
		client: c,
		envs:   envensure.New(c, envs),
		newID:  func() string { return workloadid.New(workloadid.Database) },
		limits: DefaultLimits,
		now:    time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// CreateDatabase creates a Database in the environment's Namespace. It returns
// *envensure.NamespaceNotReadyError (retryable) until the Orchestrator has created that
// Namespace. The Database is deletion-protected unless the caller says otherwise.
func (s *Service) CreateDatabase(ctx context.Context, in CreateInput) (*paasv1beta1.Database, error) {
	if err := validateLabels(in.Labels); err != nil {
		return nil, err
	}
	if in.RestoreFrom != nil {
		var err error
		if in, err = s.prepareRestore(ctx, in); err != nil {
			return nil, err
		}
	}
	spec, err := resolveCreate(in)
	if err != nil {
		return nil, err
	}
	if in.RestoreFrom != nil {
		spec.RestoreFrom = restoreSpec(in.RestoreFrom)
	}
	if err := s.envs.Ensure(ctx, in.ProjectID, in.EnvironmentID); err != nil {
		return nil, err
	}
	namespace := paasv1beta1.NamespaceName(in.EnvironmentID)
	if err := s.requireFreeName(ctx, namespace, spec.Name); err != nil {
		return nil, err
	}
	dbName := s.newID()
	reservation, err := namereserve.Reserve(ctx, s.client, namespace, databaseNameScope, spec.Name, dbName, s.databaseExists(namespace))
	if errors.Is(err, namereserve.ErrTaken) {
		return nil, ErrDuplicateName
	}
	if err != nil {
		return nil, fmt.Errorf("database: reserve name: %w", err)
	}
	db, err := s.createReserved(ctx, in, spec, namespace, dbName, reservation)
	if err != nil {
		if relErr := reservation.Release(ctx); relErr != nil {
			err = fmt.Errorf("%w (and releasing the name failed: %v)", err, relErr)
		}
		return nil, err
	}
	return db, nil
}

// databaseNameScope is the namereserve scope of Database names: Databases are unique among
// themselves only.
const databaseNameScope = "database"

// createReserved checks the limits, reserves the quota and creates the Database, for a caller
// that already holds the name. It returns the quota it took if it fails, and leaves releasing
// the name to the caller.
func (s *Service) createReserved(ctx context.Context, in CreateInput, spec paasv1beta1.DatabaseSpec, namespace, dbName string, reservation *namereserve.Reservation) (*paasv1beta1.Database, error) {
	existing, err := s.projectDatabases(ctx, in.ProjectID)
	if err != nil {
		return nil, err
	}
	if err := s.limits.checkCreate(usageOf(existing, ""), spec); err != nil {
		return nil, err
	}
	units := QuotaUnits(spec)
	if s.quota != nil {
		if err := s.quota.ReserveDatabases(ctx, in.ProjectID, units); err != nil {
			return nil, err
		}
	}
	db := newDatabase(dbName, namespace, in, spec)
	if err := s.client.Create(ctx, db); err != nil {
		s.returnUnits(ctx, in.ProjectID, units)
		return nil, fmt.Errorf("database: create database: %w", err)
	}
	if err := reservation.Attach(ctx, db); err != nil {
		// Without the owner the name would stay reserved after the Database is deleted, so undo the create.
		if delErr := s.client.Delete(ctx, db); delErr != nil && !apierrors.IsNotFound(delErr) {
			err = fmt.Errorf("%w (and removing the database failed: %v)", err, delErr)
		}
		s.returnUnits(ctx, in.ProjectID, units)
		return nil, fmt.Errorf("database: reserve name: %w", err)
	}
	return db, nil
}

// databaseExists tells namereserve whether the Database a reservation was made for has been created.
func (s *Service) databaseExists(namespace string) namereserve.HolderExists {
	return func(ctx context.Context, name string) (bool, error) {
		var db paasv1beta1.Database
		err := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &db)
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return err == nil, err
	}
}

// resolveCreate validates a create request and turns it into the Database spec to store.
func resolveCreate(in CreateInput) (paasv1beta1.DatabaseSpec, error) {
	if err := validateScope(in.ProjectID, in.EnvironmentID); err != nil {
		return paasv1beta1.DatabaseSpec{}, err
	}
	if err := resname.Validate(in.Name); err != nil {
		return paasv1beta1.DatabaseSpec{}, invalidArgument("name: %v", err)
	}
	displayName := in.DisplayName
	if strings.TrimSpace(displayName) == "" {
		displayName = in.Name
	}
	displayName, err := normalizeDisplayName(displayName)
	if err != nil {
		return paasv1beta1.DatabaseSpec{}, err
	}
	version := in.Version
	if version == "" {
		version = DefaultVersion
	}
	if err := validateVersion(version); err != nil {
		return paasv1beta1.DatabaseSpec{}, err
	}
	if err := validatePlan(in.Plan); err != nil {
		return paasv1beta1.DatabaseSpec{}, err
	}
	if err := validateStorage(in.Plan, in.StorageGB); err != nil {
		return paasv1beta1.DatabaseSpec{}, err
	}
	extensions, err := resolveExtensions(in.Extensions)
	if err != nil {
		return paasv1beta1.DatabaseSpec{}, err
	}
	return paasv1beta1.DatabaseSpec{
		Name:               in.Name,
		DisplayName:        displayName,
		Engine:             paasv1beta1.DatabaseEnginePostgres,
		Version:            version,
		Plan:               in.Plan,
		StorageGB:          in.StorageGB,
		HighAvailability:   in.HighAvailability,
		DeletionProtection: in.DeletionProtection == nil || *in.DeletionProtection,
		Extensions:         extensions,
	}, nil
}

func newDatabase(name, namespace string, in CreateInput, spec paasv1beta1.DatabaseSpec) *paasv1beta1.Database {
	return &paasv1beta1.Database{
		Name:      name,
		Namespace: namespace,
		Labels: managedlabel.Merge(map[string]string{
			paasv1beta1.LabelProjectID:     in.ProjectID,
			paasv1beta1.LabelEnvironmentID: in.EnvironmentID,
			paasv1beta1.LabelDatabaseID:    name,
			paasv1beta1.LabelName:          in.Name,
		}, in.Labels),
		Spec: spec,
	}
}

// GetDatabase returns one Database. An environment that belongs to another project is reported
// exactly like a missing Database.
func (s *Service) GetDatabase(ctx context.Context, projectID, environmentID, databaseID string) (*paasv1beta1.Database, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if err := validateDatabaseID(databaseID); err != nil {
		return nil, err
	}
	if err := s.requireOwnedEnvironment(ctx, projectID, environmentID); err != nil {
		return nil, err
	}
	var db paasv1beta1.Database
	err := s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: databaseID}, &db)
	if apierrors.IsNotFound(err) {
		return nil, ErrDatabaseNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("database: get database %s: %w", databaseID, err)
	}
	return &db, nil
}

// ListDatabases pages through the environment's Databases in id order; a non-empty name keeps
// only the Database with that name. An environment with no Environment CRD yet simply has no
// Databases.
func (s *Service) ListDatabases(ctx context.Context, projectID, environmentID, name string, pageSize int, pageToken string) ([]paasv1beta1.Database, string, error) {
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
	after, err := decodePageToken(pageToken)
	if err != nil {
		return nil, "", err
	}
	opts := []client.ListOption{client.InNamespace(paasv1beta1.NamespaceName(environmentID))}
	if name != "" {
		opts = append(opts, client.MatchingLabels{paasv1beta1.LabelName: name})
	}
	var list paasv1beta1.DatabaseList
	if err := s.client.List(ctx, &list, opts...); err != nil {
		return nil, "", fmt.Errorf("database: list databases: %w", err)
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

// UpdateDatabase changes the fields of in.Resource named in in.UpdateMask. Every change is
// validated against the stored Database, so a request that would shrink the volume, go back a
// major version or leave the plan's storage cap is refused here with a clear reason instead of
// by the API server's CEL. name is immutable (fieldmask.ErrImmutable unless set to the current
// value) and a stale etag is refused with etag.ErrMismatch.
func (s *Service) UpdateDatabase(ctx context.Context, in UpdateInput) (*paasv1beta1.Database, error) {
	resource := in.Resource
	if resource == nil {
		resource = &databasev1.Database{}
	}
	paths, err := fieldmask.Resolve(resource, in.UpdateMask)
	if err != nil {
		return nil, invalidArgument("%v", err)
	}
	var updated *paasv1beta1.Database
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

// updateOnce reads the Database and writes the change back. The Orchestrator writes the same
// object (finalizers, status), so a conflict is routine and UpdateDatabase reads and writes
// again; writeUpdate gives back what it reserved when the write fails, so a retry starts clean.
func (s *Service) updateOnce(ctx context.Context, in UpdateInput, resource *databasev1.Database, paths []string) (*paasv1beta1.Database, error) {
	db, err := s.GetDatabase(ctx, in.ProjectID, in.EnvironmentID, in.DatabaseID)
	if err != nil {
		return nil, err
	}
	if db.DeletionTimestamp != nil {
		return nil, ErrDatabaseDeleting
	}
	current := databaseToProto(db)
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
	next, err := applyChange(db, change)
	if err != nil {
		return nil, err
	}
	if err := s.admitGrowth(ctx, db, next); err != nil {
		return nil, err
	}
	if change.LabelsSet {
		db.Labels = managedlabel.Merge(db.Labels, change.Labels)
	}
	return s.writeUpdate(ctx, db, next)
}

// writeUpdate stores next, reserving the extra QuotaUnits a bigger plan or HA needs before the
// write and returning the freed ones after it, so a refused write never leaves capacity held.
func (s *Service) writeUpdate(ctx context.Context, db *paasv1beta1.Database, next paasv1beta1.DatabaseSpec) (*paasv1beta1.Database, error) {
	projectID := db.Labels[paasv1beta1.LabelProjectID]
	delta := QuotaUnits(next) - QuotaUnits(db.Spec)
	if s.quota != nil && delta > 0 {
		if err := s.quota.ReserveDatabases(ctx, projectID, delta); err != nil {
			return nil, err
		}
	}
	db.Spec = next
	out, err := s.write(ctx, db)
	switch {
	case err != nil && delta > 0:
		s.returnUnits(ctx, projectID, delta)
	case err == nil && delta < 0:
		s.returnUnits(ctx, projectID, -delta)
	}
	return out, err
}

// applyChange returns the spec db would have after in, or the reason the change is not allowed.
func applyChange(db *paasv1beta1.Database, in specChange) (paasv1beta1.DatabaseSpec, error) {
	next := db.Spec
	if in.DisplayName != nil {
		name, err := normalizeDisplayName(*in.DisplayName)
		if err != nil {
			return next, err
		}
		next.DisplayName = name
	}
	if in.Version != nil {
		if err := checkVersionChange(db, *in.Version); err != nil {
			return next, err
		}
		next.Version = *in.Version
	}
	if in.Plan != nil {
		if err := validatePlan(*in.Plan); err != nil {
			return next, err
		}
		next.Plan = *in.Plan
	}
	if in.StorageGB != nil {
		if *in.StorageGB < db.Spec.StorageGB {
			return next, invalidArgument("storage_gb can only grow (now %d GB)", db.Spec.StorageGB)
		}
		next.StorageGB = *in.StorageGB
	}
	if in.HighAvailability != nil {
		next.HighAvailability = *in.HighAvailability
	}
	if in.DeletionProtection != nil {
		next.DeletionProtection = *in.DeletionProtection
	}
	if in.ExtensionsSet {
		for _, enabled := range db.Spec.Extensions {
			if !slices.Contains(in.Extensions, enabled) {
				return next, invalidArgument("extensions can only be added: %s is enabled, and dropping it would drop the columns that use it", enabled)
			}
		}
		next.Extensions = in.Extensions
	}
	if err := validateStorage(next.Plan, next.StorageGB); err != nil {
		return next, err
	}
	return next, nil
}

// checkVersionChange allows keeping the version, and moving forward only once the Database has
// a successful backup to fall back on: CNPG's in-place major upgrade cannot be undone
// (docs/design/database-service-design.md 7.3, spike D8).
func checkVersionChange(db *paasv1beta1.Database, version string) error {
	if err := validateVersion(version); err != nil {
		return err
	}
	switch current := versionNumber(db.Spec.Version); {
	case versionNumber(version) < current:
		return invalidArgument("version can only move forward (now %s)", db.Spec.Version)
	case versionNumber(version) > current && db.Status.LastSuccessfulBackup == nil:
		return ErrBackupRequired
	}
	return nil
}

// admitGrowth checks what a change that makes the Database bigger needs: a StorageClass that can
// grow the volume, and room under the Project's limits. A change that grows nothing is never
// refused here, so a Project over a lowered limit can still shrink what it has.
func (s *Service) admitGrowth(ctx context.Context, db *paasv1beta1.Database, next paasv1beta1.DatabaseSpec) error {
	growsStorage := next.StorageGB > db.Spec.StorageGB
	enablesHA := next.HighAvailability && !db.Spec.HighAvailability
	if !growsStorage && !enablesHA {
		return nil
	}
	if growsStorage {
		if err := s.requireVolumeExpansion(ctx); err != nil {
			return err
		}
	}
	existing, err := s.projectDatabases(ctx, db.Labels[paasv1beta1.LabelProjectID])
	if err != nil {
		return err
	}
	return s.limits.checkGrowth(usageOf(existing, db.Name), db.Spec, next)
}

// DeleteDatabase deletes the Database CRD only. The Orchestrator's finalizer removes the
// CloudNativePG Cluster and waits for the volumes to go (docs/design/database-service-design.md 3章).
// A deletion-protected Database is refused; a Database already being deleted is not an error.
func (s *Service) DeleteDatabase(ctx context.Context, projectID, environmentID, databaseID string) error {
	db, err := s.GetDatabase(ctx, projectID, environmentID, databaseID)
	if err != nil {
		return err
	}
	if db.DeletionTimestamp != nil {
		return nil
	}
	if db.Spec.DeletionProtection {
		return ErrDeletionProtected
	}
	err = s.client.Delete(ctx, db)
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("database: delete database %s: %w", databaseID, err)
	}
	// Only the delete that actually removed it returns the units; a concurrent delete that lost
	// the race (NotFound) must not return them a second time.
	if err == nil {
		s.returnUnits(ctx, projectID, QuotaUnits(db.Spec))
	}
	// After the delete, never before: expiring the backups of a Database that stays would
	// destroy a live one's. Best effort like the quota give-back; the Database is gone either way.
	if s.backups != nil {
		if err := s.backups.ExpireDatabase(context.WithoutCancel(ctx), projectID, databaseID); err != nil {
			slog.ErrorContext(ctx, "database: schedule backup removal of a deleted database (its backups stay until removed by hand)", "project_id", projectID, "database_id", databaseID, "error", err)
		}
	}
	return nil
}

// StopDatabase hibernates the Database (spec.suspended): its Pods go, its volumes stay.
// Idempotent. Deletion protection guards deletion only, so a protected Database can be stopped.
func (s *Service) StopDatabase(ctx context.Context, projectID, environmentID, databaseID string) (*paasv1beta1.Database, error) {
	return s.setSuspended(ctx, projectID, environmentID, databaseID, true, "")
}

// ForceStopDatabase stops a Database on an Operator's say-so and records why, so the Project is
// told the reason when the Database reaches Stopped.
func (s *Service) ForceStopDatabase(ctx context.Context, projectID, environmentID, databaseID, reason string) (*paasv1beta1.Database, error) {
	return s.setSuspended(ctx, projectID, environmentID, databaseID, true, reason)
}

// StartDatabase resumes a stopped Database. Idempotent.
func (s *Service) StartDatabase(ctx context.Context, projectID, environmentID, databaseID string) (*paasv1beta1.Database, error) {
	return s.setSuspended(ctx, projectID, environmentID, databaseID, false, "")
}

// setSuspended stops or starts the Database. forceStopReason is recorded only on a stop that
// changes something; any start clears a previous one.
func (s *Service) setSuspended(ctx context.Context, projectID, environmentID, databaseID string, suspended bool, forceStopReason string) (*paasv1beta1.Database, error) {
	db, err := s.GetDatabase(ctx, projectID, environmentID, databaseID)
	if err != nil {
		return nil, err
	}
	if db.DeletionTimestamp != nil {
		return nil, ErrDatabaseDeleting
	}
	if db.Spec.Suspended == suspended {
		return db, nil
	}
	db.Spec.Suspended = suspended
	if forceStopReason != "" {
		if db.Annotations == nil {
			db.Annotations = map[string]string{}
		}
		db.Annotations[paasv1beta1.AnnotationForceStopReason] = forceStopReason
	} else {
		delete(db.Annotations, paasv1beta1.AnnotationForceStopReason)
	}
	return s.write(ctx, db)
}

// write stores db, mapping an optimistic-concurrency failure to ErrConflict.
func (s *Service) write(ctx context.Context, db *paasv1beta1.Database) (*paasv1beta1.Database, error) {
	if err := s.client.Update(ctx, db); err != nil {
		if apierrors.IsConflict(err) {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("database: update database %s: %w", db.Name, err)
	}
	return db, nil
}

// requireFreeName rejects a name another Database in the Namespace already uses, before a
// reservation is taken. The check is not atomic with the create; the reservation is what makes the
// name unique.
func (s *Service) requireFreeName(ctx context.Context, namespace, name string) error {
	var list paasv1beta1.DatabaseList
	if err := s.client.List(ctx, &list, client.InNamespace(namespace), client.MatchingLabels{paasv1beta1.LabelName: name}); err != nil {
		return fmt.Errorf("database: list databases: %w", err)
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
		return ErrDatabaseNotFound
	}
	return err
}

func decodePageToken(token string) (string, error) {
	name, err := pagetoken.DecodeName(token)
	if err != nil {
		return "", invalidArgument("page_token is malformed")
	}
	return name, nil
}
