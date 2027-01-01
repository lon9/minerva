package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
)

// EnvironmentDeleter removes an Environment CRD in response to Project
// Service's OnEnvironmentDeleted hook (ADR-0068). It deletes only the CRD: the
// Orchestrator's finalizer on it then deletes the Namespace, so this service
// needs no Namespace permission. Workloads inside go with the Namespace.
type EnvironmentDeleter struct {
	client client.Client
	// quota is nil unless Project Service quota is wired in.
	quota QuotaReserver
	// functionQuota is nil unless Function quota is wired in.
	functionQuota FunctionQuotaReserver
	// volumeQuota is nil unless Volume quota is wired in.
	volumeQuota VolumeQuotaReserver
	// secrets is nil unless webhooks are configured.
	secrets WebhookSecrets
}

// FunctionQuotaReserver returns Function units of a Project. Function Service
// has no deletion hook of its own, so this deleter, which already owns the
// Environment's teardown, returns the units of the Functions that go with it.
type FunctionQuotaReserver interface {
	ReserveFunctions(ctx context.Context, projectID string, delta int) error
}

// EnvironmentDeleterOption customises an EnvironmentDeleter.
type EnvironmentDeleterOption func(*EnvironmentDeleter)

// WithEnvironmentQuota makes the deleter return the units of the Applications
// that go down with the Environment's Namespace (ADR-0097), which nothing else
// would return.
func WithEnvironmentQuota(q QuotaReserver) EnvironmentDeleterOption {
	return func(d *EnvironmentDeleter) { d.quota = q }
}

// WithEnvironmentFunctionQuota makes the deleter return the units of the
// Functions that go down with the Environment's Namespace (ADR-0097), which
// nothing else would return.
func WithEnvironmentFunctionQuota(q FunctionQuotaReserver) EnvironmentDeleterOption {
	return func(d *EnvironmentDeleter) { d.functionQuota = q }
}

// WithEnvironmentVolumeQuota makes the deleter return the units of the Volumes that go down with
// the Environment's Namespace (ADR-0176), which nothing else would return.
func WithEnvironmentVolumeQuota(q VolumeQuotaReserver) EnvironmentDeleterOption {
	return func(d *EnvironmentDeleter) { d.volumeQuota = q }
}

// WithEnvironmentWebhookSecrets makes the deleter remove the webhook secrets of
// the Applications that go down with the Environment. They live outside the
// Namespace, so deleting it does not reach them.
func WithEnvironmentWebhookSecrets(secrets WebhookSecrets) EnvironmentDeleterOption {
	return func(d *EnvironmentDeleter) { d.secrets = secrets }
}

func NewEnvironmentDeleter(c client.Client, opts ...EnvironmentDeleterOption) *EnvironmentDeleter {
	d := &EnvironmentDeleter{client: c}
	for _, opt := range opts {
		opt(d)
	}
	return d
}

// DeleteEnvironment is idempotent: an absent CRD (never bootstrapped, or already
// deleted) is success. A CRD owned by another project is refused, so a forged or
// mistaken environment_id can never delete someone else's Namespace.
//
// It refuses an Environment that holds a protected Database or Volume.
func (d *EnvironmentDeleter) DeleteEnvironment(ctx context.Context, projectID, environmentID string) error {
	return d.deleteEnvironment(ctx, projectID, environmentID, d.refuseProtectedDatabases, d.refuseProtectedVolumes)
}

// DeleteEnvironmentOfDeletedProject is DeleteEnvironment for the Project deletion cascade, which
// does not stop at a Volume's deletion protection. The protection guards a tenant's own deletes,
// and a Project past its grace period takes everything with it; during the grace period the
// tenant cannot turn it off. Databases are still checked: Database Service, an earlier stage of
// the cascade, has removed them by now.
func (d *EnvironmentDeleter) DeleteEnvironmentOfDeletedProject(ctx context.Context, projectID, environmentID string) error {
	return d.deleteEnvironment(ctx, projectID, environmentID, d.refuseProtectedDatabases)
}

func (d *EnvironmentDeleter) deleteEnvironment(ctx context.Context, projectID, environmentID string, refusals ...func(context.Context, string) error) error {
	if projectID == "" || environmentID == "" {
		return invalidArgument("project_id and environment_id must not be empty")
	}
	env, err := d.locate(ctx, environmentID)
	if err != nil {
		return err
	}
	if env == nil {
		return nil
	}
	if env.Spec.ProjectID != projectID {
		return fmt.Errorf("%w: environment %s", ErrEnvironmentProjectMismatch, environmentID)
	}
	// Database Service refuses to delete a protected Database, but the Namespace
	// deletion below does not go through it. Check before anything is removed. A
	// CRD already being deleted was refused or accepted by an earlier attempt.
	if env.DeletionTimestamp.IsZero() {
		for _, refuse := range refusals {
			if err := refuse(ctx, environmentID); err != nil {
				return err
			}
		}
	}
	// A CRD already being deleted was handled by an earlier attempt, which
	// returned the units; counting again could return them twice. The cost of
	// that rule is that a return that failed once is not retried.
	var apps []paasv1beta1.Application
	if d.quota != nil || d.secrets != nil {
		if apps, err = d.listApplications(ctx, environmentID); err != nil {
			return err
		}
	}
	// Secrets go before the CRD: a failure is retried by Project Service, and
	// the Applications are still listable until the Namespace is gone. Deleting
	// a missing secret is not an error, so a retry is safe.
	if err := d.deleteWebhookSecrets(ctx, apps); err != nil {
		return err
	}
	units := 0
	if d.quota != nil && env.DeletionTimestamp.IsZero() {
		units = len(apps)
	}
	functionUnits := 0
	if d.functionQuota != nil && env.DeletionTimestamp.IsZero() {
		if functionUnits, err = d.countFunctions(ctx, environmentID); err != nil {
			return err
		}
	}
	volumeUnits := 0
	if d.volumeQuota != nil && env.DeletionTimestamp.IsZero() {
		if volumeUnits, err = d.countVolumes(ctx, environmentID); err != nil {
			return err
		}
	}
	if err := d.client.Delete(ctx, env); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("application: delete environment %s: %w", environmentID, err)
	}
	if volumeUnits > 0 {
		d.returnVolumeUnits(ctx, projectID, volumeUnits)
	}
	if units > 0 {
		d.returnUnits(ctx, projectID, units)
	}
	if functionUnits > 0 {
		d.returnFunctionUnits(ctx, projectID, functionUnits)
	}
	return nil
}

// locate reads the Environment CRD from the cluster of ctx, which the caller chooses, and
// returns a nil Environment when it does not exist. An unreadable cluster is an error:
// reporting a deletion that did not happen would leak the CRD and its Namespace.
func (d *EnvironmentDeleter) locate(ctx context.Context, environmentID string) (*paasv1beta1.Environment, error) {
	// A Get that cannot resolve the Environment's cluster answers NotFound, which means
	// "nothing to delete". Refuse instead, so Project Service keeps the row and retries.
	if _, err := kubeclient.ClusterFromContext(ctx); errors.Is(err, kubeclient.ErrScopeNotFound) {
		return nil, fmt.Errorf("application: resolve cluster of environment %s: %w", environmentID, err)
	}
	var env paasv1beta1.Environment
	err := d.client.Get(ctx, client.ObjectKey{Name: paasv1beta1.NamespaceName(environmentID)}, &env)
	switch {
	case err == nil:
		return &env, nil
	case client.IgnoreNotFound(err) == nil:
		return nil, nil
	default:
		return nil, fmt.Errorf("application: get environment %s: %w", environmentID, err)
	}
}

// refuseProtectedDatabases fails closed: a Database list that cannot be read is
// an error, never "unprotected".
func (d *EnvironmentDeleter) refuseProtectedDatabases(ctx context.Context, environmentID string) error {
	var dbs paasv1beta1.DatabaseList
	if err := d.client.List(ctx, &dbs, client.InNamespace(paasv1beta1.NamespaceName(environmentID))); err != nil {
		return fmt.Errorf("application: list databases of environment %s: %w", environmentID, err)
	}
	var protected []string
	for _, db := range dbs.Items {
		if db.Spec.DeletionProtection {
			protected = append(protected, db.Name)
		}
	}
	if len(protected) > 0 {
		return fmt.Errorf("%w: %s; remove the protection first", ErrEnvironmentHasProtectedDatabase, strings.Join(protected, ", "))
	}
	return nil
}

// refuseProtectedVolumes fails closed like refuseProtectedDatabases: deleting the Namespace would
// destroy the data of a Volume whose deletion protection is on, and does not go through
// DeleteVolume's check (ADR-0176).
func (d *EnvironmentDeleter) refuseProtectedVolumes(ctx context.Context, environmentID string) error {
	var vols paasv1beta1.VolumeList
	if err := d.client.List(ctx, &vols, client.InNamespace(paasv1beta1.NamespaceName(environmentID))); err != nil {
		return fmt.Errorf("application: list volumes of environment %s: %w", environmentID, err)
	}
	var protected []string
	for i := range vols.Items {
		if v := &vols.Items[i]; v.DeletionTimestamp.IsZero() && v.Spec.DeletionProtection {
			protected = append(protected, v.Name)
		}
	}
	if len(protected) > 0 {
		return fmt.Errorf("%w: %s; remove the protection first", ErrEnvironmentHasProtectedVolume, strings.Join(protected, ", "))
	}
	return nil
}

func (d *EnvironmentDeleter) countVolumes(ctx context.Context, environmentID string) (int, error) {
	var vols paasv1beta1.VolumeList
	if err := d.client.List(ctx, &vols, client.InNamespace(paasv1beta1.NamespaceName(environmentID))); err != nil {
		return 0, fmt.Errorf("application: list volumes of environment %s: %w", environmentID, err)
	}
	// A Volume that is being deleted has had its unit returned already.
	count := 0
	for i := range vols.Items {
		if vols.Items[i].DeletionTimestamp.IsZero() {
			count++
		}
	}
	return count, nil
}

// returnVolumeUnits is best effort for the same reason as returnUnits.
func (d *EnvironmentDeleter) returnVolumeUnits(ctx context.Context, projectID string, units int) {
	if err := d.volumeQuota.ReserveVolumes(context.WithoutCancel(ctx), projectID, -units); err != nil {
		slog.WarnContext(ctx, "application: return volume quota of a deleted environment", "project_id", projectID, "units", units, "error", err)
	}
}

func (d *EnvironmentDeleter) countFunctions(ctx context.Context, environmentID string) (int, error) {
	var fns paasv1beta1.FunctionList
	if err := d.client.List(ctx, &fns, client.InNamespace(paasv1beta1.NamespaceName(environmentID))); err != nil {
		return 0, fmt.Errorf("application: list functions of environment %s: %w", environmentID, err)
	}
	return len(fns.Items), nil
}

// returnFunctionUnits is best effort for the same reason as returnUnits.
func (d *EnvironmentDeleter) returnFunctionUnits(ctx context.Context, projectID string, units int) {
	if err := d.functionQuota.ReserveFunctions(context.WithoutCancel(ctx), projectID, -units); err != nil {
		slog.WarnContext(ctx, "application: return function quota of a deleted environment", "project_id", projectID, "units", units, "error", err)
	}
}

func (d *EnvironmentDeleter) listApplications(ctx context.Context, environmentID string) ([]paasv1beta1.Application, error) {
	var apps paasv1beta1.ApplicationList
	if err := d.client.List(ctx, &apps, client.InNamespace(paasv1beta1.NamespaceName(environmentID))); err != nil {
		return nil, fmt.Errorf("application: list applications of environment %s: %w", environmentID, err)
	}
	return apps.Items, nil
}

func (d *EnvironmentDeleter) deleteWebhookSecrets(ctx context.Context, apps []paasv1beta1.Application) error {
	if d.secrets == nil {
		return nil
	}
	for _, app := range apps {
		if err := d.secrets.Delete(ctx, app.Name); err != nil {
			return fmt.Errorf("application: delete webhook secret of application %s: %w", app.Name, err)
		}
	}
	return nil
}

// returnUnits is best effort: the Environment is already being deleted, so a
// bookkeeping failure is logged rather than failing (and retrying) the delete.
func (d *EnvironmentDeleter) returnUnits(ctx context.Context, projectID string, units int) {
	if err := d.quota.ReserveApplications(context.WithoutCancel(ctx), projectID, -units); err != nil {
		slog.WarnContext(ctx, "application: return application quota of a deleted environment", "project_id", projectID, "units", units, "error", err)
	}
}
