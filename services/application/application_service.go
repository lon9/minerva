// Package application implements ApplicationService: CRUD over Application
// CRDs. There is no database; the CRD in the environment's Namespace is the
// source of truth (docs/design/application-execution-design.md 7章, ADR-0082).
package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/hostalloc"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/namereserve"
	"github.com/lon9/minerva/pkg/pagetoken"
	"github.com/lon9/minerva/pkg/requestid"
	"github.com/lon9/minerva/pkg/workloadid"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
)

// Service implements the Application operations.
type Service struct {
	client client.Client
	envs   *envensure.Ensurer
	// directory is Project Service's view of an Environment, for settings that
	// depend on its cluster.
	directory envensure.Directory
	newID     func() string
	// secrets is nil unless webhooks are configured (WithWebhookSecrets).
	secrets WebhookSecrets
	// quota is nil unless Project Service quota is wired in (WithQuota).
	quota QuotaReserver
}

// Option customises a Service.
type Option func(*Service)

// WithIDGenerator replaces the Application id generator (tests use it to force
// a hostname collision).
func WithIDGenerator(newID func() string) Option {
	return func(s *Service) { s.newID = newID }
}

// NewService wires a Service over a Kubernetes client and Project Service's
// environment directory.
func NewService(c client.Client, envs envensure.Directory, opts ...Option) *Service {
	s := &Service{client: c, envs: envensure.New(c, envs), directory: envs, newID: func() string { return workloadid.New(workloadid.Application) }}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// ApplicationKind is paasv1beta1.ApplicationKind, re-exported for callers of CreateInput.
type ApplicationKind = paasv1beta1.ApplicationKind

// CreateInput is the input of CreateApplication.
type CreateInput struct {
	ProjectID     string
	EnvironmentID string
	DisplayName   string
	// Kind defaults to web when empty (ADR-0085).
	Kind ApplicationKind
	// Name is required for both kinds. It is unique in the Environment (shared
	// with Functions) and, for a web Application, the base of the default hostname.
	Name      string
	Scaling   *paasv1beta1.ScalingPolicy
	Resources *paasv1beta1.ResourceSpec
	// Volumes are mounted into the container (ADR-0176). Any Volume pins the Application to one
	// replica, so Scaling must be unset or 1..1.
	Volumes []paasv1beta1.VolumeMount
	// AccessAuth is how the public endpoint authenticates callers (ADR-0122).
	// Empty means IAM for a web Application; a worker must leave it empty.
	AccessAuth paasv1beta1.ApplicationAuth
	// Labels may hold only the reserved paas.dev/managed-by label (ADR-0130).
	Labels map[string]string
	// RequestID makes the create safe to retry (IMP-28): a second call with the same RequestID for
	// the same name returns the Application the first one created instead of ErrNameTaken. Empty
	// means no retry protection. At most requestid.MaxLength characters.
	RequestID string
}

// annotationCreateRequestID records the RequestID an Application was created with.
const annotationCreateRequestID = "paas.dev/create-request-id"

// UpdateInput is the input of UpdateApplication (ADR-0130): the fields named in
// UpdateMask are taken from Resource; every other field is kept.
type UpdateInput struct {
	ProjectID     string
	EnvironmentID string
	ApplicationID string
	// Resource carries the new values and, in Etag, the version the caller read.
	Resource   *applicationv1.Application
	UpdateMask *fieldmaskpb.FieldMask
}

// CreateApplication creates an Application in the environment's Namespace. It
// returns *NamespaceNotReadyError (retryable) until the Orchestrator has
// created that Namespace.
func (s *Service) CreateApplication(ctx context.Context, in CreateInput) (*paasv1beta1.Application, error) {
	if err := validateScope(in.ProjectID, in.EnvironmentID); err != nil {
		return nil, err
	}
	if in.DisplayName == "" {
		in.DisplayName = in.Name
	}
	if err := validateDisplayName(in.DisplayName); err != nil {
		return nil, err
	}
	kind, err := validateKindAndName(in.Kind, in.Name)
	if err != nil {
		return nil, err
	}
	access, err := accessForKind(kind, in.AccessAuth)
	if err != nil {
		return nil, err
	}
	if err := validateScaling(in.Scaling); err != nil {
		return nil, err
	}
	if err := validateResources(in.Resources); err != nil {
		return nil, err
	}
	if err := validateVolumeMounts(in.Volumes); err != nil {
		return nil, err
	}
	if len(in.RequestID) > requestid.MaxLength {
		return nil, invalidArgument("request_id must be at most %d characters", requestid.MaxLength)
	}
	if err := validateLabels(in.Labels); err != nil {
		return nil, err
	}
	if err := s.envs.Ensure(ctx, in.ProjectID, in.EnvironmentID); err != nil {
		return nil, err
	}
	namespace := paasv1beta1.NamespaceName(in.EnvironmentID)
	if existing, err := s.createdByRequest(ctx, namespace, in); err != nil || existing != nil {
		return existing, err
	}
	mounts, err := withAccessModes(ctx, s.client, namespace, in.Volumes)
	if err != nil {
		return nil, err
	}
	in.Volumes = mounts
	// Refused before looking at the holders: a wrong scaling is wrong whoever holds the Volume.
	if err := requireSingleReplica(in.Scaling, in.Volumes); err != nil {
		return nil, err
	}
	if err := checkMountedVolumes(ctx, s.client, namespace, "", in.Volumes); err != nil {
		return nil, err
	}
	if err := s.requireFreeName(ctx, namespace, in.Name); err != nil {
		return nil, err
	}
	appName := s.newID()
	reservation, err := namereserve.Reserve(ctx, s.client, namespace, hostalloc.NameScope, in.Name, appName, hostalloc.WorkloadExists(s.client, namespace))
	if errors.Is(err, namereserve.ErrTaken) {
		return nil, ErrNameTaken
	}
	if err != nil {
		return nil, fmt.Errorf("application: reserve name: %w", err)
	}
	app, err := s.createReserved(ctx, in, kind, access, namespace, appName, reservation)
	if err != nil {
		if relErr := reservation.Release(ctx); relErr != nil {
			err = fmt.Errorf("%w (and releasing the name failed: %v)", err, relErr)
		}
		return nil, err
	}
	return app, nil
}

// createdByRequest returns the Application an earlier call with the same RequestID already created
// for the name, or nil when there is none (or the call carries no RequestID).
func (s *Service) createdByRequest(ctx context.Context, namespace string, in CreateInput) (*paasv1beta1.Application, error) {
	if in.RequestID == "" {
		return nil, nil
	}
	var apps paasv1beta1.ApplicationList
	if err := s.client.List(ctx, &apps, client.InNamespace(namespace), client.MatchingLabels{paasv1beta1.LabelName: in.Name}); err != nil {
		return nil, fmt.Errorf("application: look up earlier create request: %w", err)
	}
	for i := range apps.Items {
		if apps.Items[i].Annotations[annotationCreateRequestID] == in.RequestID {
			return &apps.Items[i], nil
		}
	}
	return nil, nil
}

// createReserved assigns the hostname, reserves the quota and creates the Application, for a
// caller that already holds the name. It returns the quota it took if it fails, and leaves
// releasing the name to the caller.
func (s *Service) createReserved(ctx context.Context, in CreateInput, kind paasv1beta1.ApplicationKind, access *paasv1beta1.ApplicationAccess, namespace, appName string, reservation *namereserve.Reservation) (*paasv1beta1.Application, error) {
	app := &paasv1beta1.Application{
		Name:      appName,
		Namespace: namespace,
		Labels: managedlabel.Merge(map[string]string{
			paasv1beta1.LabelProjectID:     in.ProjectID,
			paasv1beta1.LabelEnvironmentID: in.EnvironmentID,
			paasv1beta1.LabelName:          in.Name,
		}, in.Labels),
		Spec: paasv1beta1.ApplicationSpec{DisplayName: in.DisplayName, Kind: kind, Name: in.Name, Access: access, Scaling: in.Scaling, Resources: in.Resources, Volumes: in.Volumes},
	}
	if in.RequestID != "" {
		app.Annotations = map[string]string{annotationCreateRequestID: in.RequestID}
	}
	if kind == paasv1beta1.ApplicationKindWeb {
		if err := s.assignHostname(ctx, app); err != nil {
			return nil, err
		}
	}
	if s.quota != nil {
		if err := s.quota.ReserveApplications(ctx, in.ProjectID, 1); err != nil {
			return nil, err
		}
	}
	if err := s.client.Create(ctx, app); err != nil {
		s.returnApplicationUnits(ctx, in.ProjectID, 1)
		return nil, fmt.Errorf("application: create application: %w", err)
	}
	if err := reservation.Attach(ctx, app); err != nil {
		// Without the owner the name would stay reserved after the Application is deleted, so undo the create.
		if delErr := s.client.Delete(ctx, app); delErr != nil && !apierrors.IsNotFound(delErr) {
			err = fmt.Errorf("%w (and removing the application failed: %v)", err, delErr)
		}
		s.returnApplicationUnits(ctx, in.ProjectID, 1)
		return nil, fmt.Errorf("application: reserve name: %w", err)
	}
	return app, nil
}

// requireFreeName rejects a name already used by an Application or a Function of the environment,
// before a reservation is taken. The check is not atomic with the create; the reservation is what
// makes the name unique.
func (s *Service) requireFreeName(ctx context.Context, namespace, name string) error {
	used, err := hostalloc.NameInUse(ctx, s.client, namespace, name)
	if err != nil {
		return err
	}
	if used {
		return ErrNameTaken
	}
	return nil
}

// assignHostname labels a web Application with a globally free default hostname label.
func (s *Service) assignHostname(ctx context.Context, app *paasv1beta1.Application) error {
	label, err := hostalloc.PickLabel(ctx, s.client, app.Spec.Name, app.Name)
	if err != nil {
		return err
	}
	app.Labels[paasv1beta1.LabelHostname] = label
	return nil
}

// GetApplication returns one Application. An environment that belongs to
// another project is reported exactly like a missing application.
func (s *Service) GetApplication(ctx context.Context, projectID, environmentID, applicationID string) (*paasv1beta1.Application, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if err := validateApplicationID(applicationID); err != nil {
		return nil, err
	}
	if err := s.requireOwnedEnvironment(ctx, projectID, environmentID); err != nil {
		return nil, err
	}
	var app paasv1beta1.Application
	err := s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: applicationID}, &app)
	if apierrors.IsNotFound(err) {
		return nil, ErrApplicationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("application: get application %s: %w", applicationID, err)
	}
	return &app, nil
}

// ListApplications pages through the environment's Applications in id order,
// only the one called name when it is set.
// An environment with no Environment CRD yet simply has no Applications.
func (s *Service) ListApplications(ctx context.Context, projectID, environmentID, name string, pageSize int, pageToken string) ([]paasv1beta1.Application, string, error) {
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
	var list paasv1beta1.ApplicationList
	opts := []client.ListOption{client.InNamespace(paasv1beta1.NamespaceName(environmentID))}
	if name != "" {
		opts = append(opts, client.MatchingLabels{paasv1beta1.LabelName: name})
	}
	if err := s.client.List(ctx, &list, opts...); err != nil {
		return nil, "", fmt.Errorf("application: list applications: %w", err)
	}
	items := list.Items
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	start := sort.Search(len(items), func(i int) bool { return items[i].Name > after })
	items = items[start:]
	limit := apipage.Clamp(pageSize, defaultPageSize, maxPageSize)
	if len(items) <= limit {
		return items, "", nil
	}
	return items[:limit], encodePageToken(items[limit-1].Name), nil
}

// UpdateApplication changes the fields named in the update mask: display_name,
// scaling, resources, auto_build and access_auth. name and kind are immutable
// (fieldmask.ErrImmutable unless set to the current value), and a stale etag is
// refused with etag.ErrMismatch. It never touches activeReleaseRef.
func (s *Service) UpdateApplication(ctx context.Context, in UpdateInput) (*paasv1beta1.Application, error) {
	resource := in.Resource
	if resource == nil {
		resource = &applicationv1.Application{}
	}
	paths, err := fieldmask.Resolve(resource, in.UpdateMask)
	if err != nil {
		return nil, invalidArgument("%v", err)
	}
	var updated *paasv1beta1.Application
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		app, err := s.updateOnce(ctx, in, resource, paths)
		updated = app
		return err
	})
	switch {
	case apierrors.IsConflict(err):
		return nil, ErrConflict
	case err != nil:
		return nil, err
	}
	return updated, nil
}

// updateOnce reads the Application and writes the masked fields back. A conflicting write
// comes back as the raw API error so UpdateApplication can read and write again.
func (s *Service) updateOnce(ctx context.Context, in UpdateInput, resource *applicationv1.Application, paths []string) (*paasv1beta1.Application, error) {
	app, err := s.GetApplication(ctx, in.ProjectID, in.EnvironmentID, in.ApplicationID)
	if err != nil {
		return nil, err
	}
	current := applicationToProto(app)
	if err := fieldmask.CheckImmutable(current, resource, paths); err != nil {
		return nil, err
	}
	if err := requireUpdatable(paths); err != nil {
		return nil, err
	}
	if err := etag.Check(current.GetEtag(), resource.GetEtag()); err != nil {
		return nil, err
	}
	merged := proto.Clone(current).(*applicationv1.Application)
	if err := fieldmask.Apply(merged, resource, paths); err != nil {
		return nil, invalidArgument("%v", err)
	}
	if err := s.applyUpdate(ctx, app, in.EnvironmentID, merged, paths); err != nil {
		return nil, err
	}
	if err := s.client.Update(ctx, app); err != nil {
		if apierrors.IsConflict(err) {
			return nil, err
		}
		return nil, fmt.Errorf("application: update application %s: %w", in.ApplicationID, err)
	}
	return app, nil
}

// applyUpdate validates and copies the masked settings of merged onto app.
func (s *Service) applyUpdate(ctx context.Context, app *paasv1beta1.Application, environmentID string, merged *applicationv1.Application, paths []string) error {
	if touches(paths, "display_name") {
		if err := validateDisplayName(merged.GetDisplayName()); err != nil {
			return err
		}
		app.Spec.DisplayName = merged.GetDisplayName()
	}
	if touches(paths, "scaling") {
		scaling := scalingFromProto(merged.GetScaling())
		if err := validateScaling(scaling); err != nil {
			return err
		}
		app.Spec.Scaling = scaling
	}
	if touches(paths, "volumes") {
		mounts := volumeMountsFromProto(merged.GetVolumes())
		if err := validateVolumeMounts(mounts); err != nil {
			return err
		}
		if err := checkMountedVolumes(ctx, s.client, app.Namespace, app.Name, mounts); err != nil {
			return err
		}
		app.Spec.Volumes = mounts
	}
	if len(app.Spec.Volumes) > 0 && (touches(paths, "volumes") || touches(paths, "scaling")) {
		mounts, err := withAccessModes(ctx, s.client, app.Namespace, app.Spec.Volumes)
		if err != nil {
			return err
		}
		app.Spec.Volumes = mounts
		if err := requireSingleReplica(app.Spec.Scaling, app.Spec.Volumes); err != nil {
			return err
		}
	}
	if touches(paths, "resources") {
		resources, err := resourcesFromProto(merged.GetResources())
		if err != nil {
			return err
		}
		if err := validateResources(resources); err != nil {
			return err
		}
		app.Spec.Resources = resources
	}
	if touches(paths, "auto_build") {
		autoBuild, err := s.withResolvedAutoBuildURL(ctx, environmentID, autoBuildFromProto(merged.GetAutoBuild()))
		if err != nil {
			return err
		}
		autoBuild, err = s.autoBuildForCluster(ctx, app.Labels[paasv1beta1.LabelProjectID], environmentID, autoBuild)
		if err != nil {
			return err
		}
		if err := validateAutoBuild(autoBuild); err != nil {
			return err
		}
		app.Spec.AutoBuild = autoBuild
	}
	if touches(paths, "labels") {
		if err := validateLabels(merged.GetLabels()); err != nil {
			return err
		}
		app.Labels = managedlabel.Merge(app.Labels, merged.GetLabels())
	}
	if touches(paths, "access_auth") {
		access, err := accessForKind(app.Spec.Kind, accessAuthFromProto(merged.GetAccessAuth()))
		if err != nil {
			return err
		}
		app.Spec.Access = access
	}
	return nil
}

// SetApplicationSuspended stops or restarts an Application by writing
// spec.suspended (ADR-0086); the Orchestrator does the actual scaling. It is
// idempotent and leaves activeReleaseRef and every other field alone.
func (s *Service) SetApplicationSuspended(ctx context.Context, projectID, environmentID, applicationID string, suspended bool) (*paasv1beta1.Application, error) {
	app, err := s.GetApplication(ctx, projectID, environmentID, applicationID)
	if err != nil {
		return nil, err
	}
	if app.Spec.Suspended == suspended {
		return app, nil
	}
	app.Spec.Suspended = suspended
	if err := s.client.Update(ctx, app); err != nil {
		if apierrors.IsConflict(err) {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("application: set suspended=%t on application %s: %w", suspended, applicationID, err)
	}
	return app, nil
}

// SetAutoActivate turns Environment.spec.autoActivate on or off (ADR-0084):
// whether webhook-originated Releases are switched to activeReleaseRef
// automatically. It is idempotent and returns the stored value. The flag does
// not need the Namespace, so an Environment whose Namespace is still being
// prepared accepts it too.
func (s *Service) SetAutoActivate(ctx context.Context, projectID, environmentID string, enabled bool) (bool, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return false, err
	}
	var notReady *envensure.NamespaceNotReadyError
	if err := s.envs.Ensure(ctx, projectID, environmentID); err != nil && !errors.As(err, &notReady) {
		return false, err
	}
	env, err := s.envs.Existing(ctx, projectID, environmentID)
	if errors.Is(err, envensure.ErrProjectMismatch) {
		return false, envensure.ErrEnvironmentNotFound
	}
	if err != nil {
		return false, err
	}
	if env.Spec.AutoActivate == enabled {
		return enabled, nil
	}
	env.Spec.AutoActivate = enabled
	if err := s.client.Update(ctx, env); err != nil {
		if apierrors.IsConflict(err) {
			return false, ErrConflict
		}
		return false, fmt.Errorf("application: set autoActivate=%t on environment %s: %w", enabled, environmentID, err)
	}
	return enabled, nil
}

// GetAutoActivate reports Environment.spec.autoActivate. It only reads: an
// Environment that has no CRD yet (nothing was ever created in it) is off, the
// default, and the CRD is not created for it. An Environment that Project
// Service does not know, or that belongs to another Project, is NotFound.
func (s *Service) GetAutoActivate(ctx context.Context, projectID, environmentID string) (bool, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return false, err
	}
	exists, err := s.envs.ListScope(ctx, projectID, environmentID)
	if err != nil || !exists {
		return false, err
	}
	env, err := s.envs.Existing(ctx, projectID, environmentID)
	if errors.Is(err, envensure.ErrCRDMissing) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return env.Spec.AutoActivate, nil
}

// DeleteApplication deletes the Application CRD only. Everything the
// Orchestrator generated owns an ownerReference to it and is garbage collected
// by Kubernetes.
func (s *Service) DeleteApplication(ctx context.Context, projectID, environmentID, applicationID string) error {
	app, err := s.GetApplication(ctx, projectID, environmentID, applicationID)
	if err != nil {
		return err
	}
	err = s.client.Delete(ctx, app)
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("application: delete application %s: %w", applicationID, err)
	}
	// Only the delete that actually removed it returns the unit; a concurrent
	// delete that lost the race (NotFound) must not return it a second time.
	if err == nil {
		s.returnApplicationUnits(ctx, projectID, 1)
	}
	// The secret lives outside the Application's Namespace, so garbage collection
	// cannot reach it. A failure here leaves an orphan but the Application is
	// already gone, so report it without failing the delete.
	if s.secrets != nil {
		if err := s.secrets.Delete(ctx, app.Name); err != nil {
			slog.WarnContext(ctx, "application: delete webhook secret", "application_id", app.Name, "error", err)
		}
	}
	return nil
}

// requireOwnedEnvironment checks the Environment CRD exists and belongs to the
// project, mapping both failures to ErrApplicationNotFound.
func (s *Service) requireOwnedEnvironment(ctx context.Context, projectID, environmentID string) error {
	_, err := s.envs.Existing(ctx, projectID, environmentID)
	if errors.Is(err, envensure.ErrCRDMissing) || errors.Is(err, envensure.ErrProjectMismatch) {
		return ErrApplicationNotFound
	}
	return err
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
