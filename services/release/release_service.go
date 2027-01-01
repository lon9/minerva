// Package release implements ReleaseService: creating and reading Release CRDs
// and switching an Application's activeReleaseRef. There is no database; the
// CRD in the environment's Namespace is the source of truth
// (docs/design/application-execution-design.md 7章, ADR-0082). Rolling a Release out
// is the Orchestrator's ApplicationReconciler's job.
package release

import (
	"context"
	"errors"
	"fmt"
	"sort"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/pagetoken"
	"github.com/lon9/minerva/pkg/requestid"
	"github.com/lon9/minerva/pkg/workloadid"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200

	reasonBuildNotFound = "BuildNotFound"
)

// Service implements the Release operations.
type Service struct {
	client client.Client
}

// NewService wires a Service over a Kubernetes client.
func NewService(c client.Client) *Service {
	return &Service{client: c}
}

// CreateInput is the input of CreateRelease.
type CreateInput struct {
	ProjectID     string
	EnvironmentID string
	ApplicationID string
	BuildID       string
	// Name optionally fixes the Release's id (a valid workloadid.Release). It is
	// not reachable from the API: auto-release derives it from the Build so a
	// retry cannot create a second Release. An existing Release of that name for
	// the same Build is returned as is.
	Name string
	// RequestID makes the create safe to retry: the Release's id is derived
	// from it (pkg/requestid).
	RequestID string
	// ConfigRef optionally names a ConfigRevision in the same Namespace.
	ConfigRef string
	Container paasv1beta1.ContainerSpec
	// RolloutStrategy defaults to RollingUpdate when its Type is empty.
	RolloutStrategy paasv1beta1.RolloutStrategy
}

// CreateRelease creates an immutable Release CRD owned by its Application. The
// Build must have succeeded and, if it was made for an Application, for this
// one. *NamespaceNotReadyError (retryable) is returned until the Orchestrator
// has created the Namespace.
func (s *Service) CreateRelease(ctx context.Context, in CreateInput) (*paasv1beta1.Release, error) {
	if err := validateCreate(&in); err != nil {
		return nil, err
	}
	if len(in.RequestID) > requestid.MaxLength {
		return nil, invalidArgument("request_id must be at most %d characters", requestid.MaxLength)
	}
	if in.Name == "" && in.RequestID != "" {
		in.Name = string(workloadid.Release) + "-" + requestid.Suffix(in.ProjectID, in.EnvironmentID, in.ApplicationID, in.BuildID, in.RequestID)
	}
	env, err := s.ownedEnvironment(ctx, in.ProjectID, in.EnvironmentID)
	if err != nil {
		return nil, err
	}
	if err := namespaceReady(env); err != nil {
		return nil, err
	}
	app, err := s.application(ctx, in.EnvironmentID, in.ApplicationID)
	if err != nil {
		return nil, err
	}
	if err := validateKind(app.Spec.Kind, &in); err != nil {
		return nil, err
	}
	if err := validateVolumeRollout(app, in.RolloutStrategy); err != nil {
		return nil, err
	}
	if err := s.checkBuild(ctx, in.EnvironmentID, in.BuildID, in.ApplicationID); err != nil {
		return nil, err
	}
	r := &paasv1beta1.Release{
		Name:      workloadid.New(workloadid.Release),
		Namespace: paasv1beta1.NamespaceName(in.EnvironmentID),
		Labels: map[string]string{
			paasv1beta1.LabelProjectID:     in.ProjectID,
			paasv1beta1.LabelEnvironmentID: in.EnvironmentID,
			paasv1beta1.LabelApplicationID: in.ApplicationID,
		},
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: paasv1beta1.GroupVersion.String(), Kind: "Application", Name: app.Name, UID: app.UID,
		}},
		Spec: paasv1beta1.ReleaseSpec{
			ApplicationRef:  in.ApplicationID,
			BuildRef:        in.BuildID,
			ConfigRef:       in.ConfigRef,
			Container:       in.Container,
			RolloutStrategy: in.RolloutStrategy,
		},
	}
	if in.Name != "" {
		r.Name = in.Name
	}
	if err := s.client.Create(ctx, r); err != nil {
		if in.Name != "" && apierrors.IsAlreadyExists(err) {
			return s.existingForBuild(ctx, r)
		}
		return nil, fmt.Errorf("release: create release: %w", err)
	}
	if err := s.confirmBuildStillExists(ctx, r); err != nil {
		return nil, err
	}
	return r, nil
}

// existingForBuild returns the Release that already holds r's fixed name, which
// must be for the same Build and Application.
func (s *Service) existingForBuild(ctx context.Context, r *paasv1beta1.Release) (*paasv1beta1.Release, error) {
	var got paasv1beta1.Release
	if err := s.client.Get(ctx, types.NamespacedName{Namespace: r.Namespace, Name: r.Name}, &got); err != nil {
		return nil, fmt.Errorf("release: get existing release %s: %w", r.Name, err)
	}
	if got.Spec.BuildRef != r.Spec.BuildRef || got.Spec.ApplicationRef != r.Spec.ApplicationRef {
		return nil, fmt.Errorf("release: release %s already exists for another build", r.Name)
	}
	return &got, nil
}

// confirmBuildStillExists closes the race with build-controller's TTL GC: it
// may have checked for references just before r was written and then deleted
// the Build. Re-reading after the Create means either the GC sees r, or this
// sees the deletion. A Release whose Build is gone can never be rolled out, so
// it is marked Failed rather than left Pending for the Orchestrator.
func (s *Service) confirmBuildStillExists(ctx context.Context, r *paasv1beta1.Release) error {
	var b paasv1beta1.Build
	err := s.client.Get(ctx, types.NamespacedName{Namespace: r.Namespace, Name: r.Spec.BuildRef}, &b)
	if err == nil {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("release: re-check build %s after creating release %s: %w", r.Spec.BuildRef, r.Name, err)
	}
	r.Status.Phase = paasv1beta1.ReleasePhaseFailed
	apimeta.SetStatusCondition(&r.Status.Conditions, metav1.Condition{
		Type:    paasv1beta1.ConditionReleaseReady,
		Status:  metav1.ConditionFalse,
		Reason:  reasonBuildNotFound,
		Message: "the build was deleted while the release was being created",
	})
	if err := s.client.Status().Update(ctx, r); err != nil {
		return fmt.Errorf("release: mark release %s failed after its build %s was deleted: %w", r.Name, r.Spec.BuildRef, err)
	}
	return ErrBuildNotFound
}

// checkBuild requires a succeeded Build that is either standalone or made for applicationID.
func (s *Service) checkBuild(ctx context.Context, environmentID, buildID, applicationID string) error {
	var b paasv1beta1.Build
	err := s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: buildID}, &b)
	if apierrors.IsNotFound(err) {
		return ErrBuildNotFound
	}
	if err != nil {
		return fmt.Errorf("release: get build %s: %w", buildID, err)
	}
	if b.Spec.ApplicationRef != "" && b.Spec.ApplicationRef != applicationID {
		return invalidArgument("build_id belongs to another application")
	}
	if b.Status.Phase != paasv1beta1.BuildPhaseSucceeded || b.Status.ImageRef == "" {
		return ErrBuildNotSucceeded
	}
	return nil
}

// GetRelease returns one Release. An environment that belongs to another project is
// reported exactly like a missing release.
func (s *Service) GetRelease(ctx context.Context, projectID, environmentID, releaseID string) (*paasv1beta1.Release, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if err := validateReleaseID(releaseID); err != nil {
		return nil, err
	}
	return s.ownedRelease(ctx, projectID, environmentID, releaseID)
}

// ListReleases pages through one Application's Releases in name order. An
// environment with no Environment CRD yet simply has no Releases.
func (s *Service) ListReleases(ctx context.Context, projectID, environmentID, applicationID string, pageSize int, pageToken string) ([]paasv1beta1.Release, string, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, "", err
	}
	if err := validateApplicationID(applicationID); err != nil {
		return nil, "", err
	}
	after, err := decodePageToken(pageToken)
	if err != nil {
		return nil, "", err
	}
	if _, err := s.ownedEnvironment(ctx, projectID, environmentID); errors.Is(err, errEnvironmentCRDMissing) {
		return nil, "", nil
	} else if err != nil {
		return nil, "", err
	}
	var list paasv1beta1.ReleaseList
	if err := s.client.List(ctx, &list,
		client.InNamespace(paasv1beta1.NamespaceName(environmentID)),
		client.MatchingLabels{paasv1beta1.LabelApplicationID: applicationID}); err != nil {
		return nil, "", fmt.Errorf("release: list releases: %w", err)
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

// PromoteRelease makes a never-activated Release the Application's active one.
// Promoting the Release that is already active succeeds without change.
func (s *Service) PromoteRelease(ctx context.Context, projectID, environmentID, releaseID string) (*paasv1beta1.Release, error) {
	return s.activate(ctx, projectID, environmentID, releaseID, func(r *paasv1beta1.Release, app *paasv1beta1.Application) (bool, error) {
		if app.Spec.ActiveReleaseRef == r.Name {
			return false, nil
		}
		if r.Status.Phase != "" && r.Status.Phase != paasv1beta1.ReleasePhasePending {
			return false, fmt.Errorf("%w: release is %s; use RollbackRelease to return to a previous release", ErrReleaseNotPromotable, r.Status.Phase)
		}
		return true, nil
	})
}

// RollbackRelease makes a previously active Release the Application's active
// one again. That is a Superseded Release, or the one still Active because the
// Release that replaced it has not succeeded. The Orchestrator recognises
// either and skips canary analysis. Rolling back to the Release already in
// activeReleaseRef succeeds without change.
func (s *Service) RollbackRelease(ctx context.Context, projectID, environmentID, releaseID string) (*paasv1beta1.Release, error) {
	return s.activate(ctx, projectID, environmentID, releaseID, func(r *paasv1beta1.Release, app *paasv1beta1.Application) (bool, error) {
		switch r.Status.Phase {
		case paasv1beta1.ReleasePhaseActive:
			if app.Spec.ActiveReleaseRef == r.Name {
				return false, nil
			}
		case paasv1beta1.ReleasePhaseSuperseded:
		default:
			return false, fmt.Errorf("%w: release was never active (phase %q)", ErrReleaseNotRollbackable, r.Status.Phase)
		}
		if err := s.checkNoRolloutInProgress(ctx, app); err != nil {
			return false, err
		}
		return true, nil
	})
}

// checkNoRolloutInProgress refuses while any Release of app is rolling out.
func (s *Service) checkNoRolloutInProgress(ctx context.Context, app *paasv1beta1.Application) error {
	var list paasv1beta1.ReleaseList
	if err := s.client.List(ctx, &list, client.InNamespace(app.Namespace),
		client.MatchingLabels{paasv1beta1.LabelApplicationID: app.Name}); err != nil {
		return fmt.Errorf("release: list releases of application %s: %w", app.Name, err)
	}
	for i := range list.Items {
		if list.Items[i].Status.Phase == paasv1beta1.ReleasePhaseRollingOut {
			return fmt.Errorf("%w: release %s is still rolling out; wait for it to finish, or create a new Release from the previous Build and promote it", ErrRolloutInProgress, list.Items[i].Name)
		}
	}
	return nil
}

// activate loads the Release and its Application, lets check decide whether the
// switch is allowed and needed, and writes activeReleaseRef with a merge patch
// so concurrent changes to the rest of the Application spec are not overwritten.
func (s *Service) activate(ctx context.Context, projectID, environmentID, releaseID string, check func(*paasv1beta1.Release, *paasv1beta1.Application) (bool, error)) (*paasv1beta1.Release, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if err := validateReleaseID(releaseID); err != nil {
		return nil, err
	}
	r, err := s.ownedRelease(ctx, projectID, environmentID, releaseID)
	if err != nil {
		return nil, err
	}
	app, err := s.application(ctx, environmentID, r.Spec.ApplicationRef)
	if err != nil {
		return nil, err
	}
	needsWrite, err := check(r, app)
	if err != nil {
		return nil, err
	}
	if !needsWrite {
		return r, nil
	}
	patch := client.MergeFrom(app.DeepCopy())
	app.Spec.ActiveReleaseRef = r.Name
	if err := s.client.Patch(ctx, app, patch); err != nil {
		return nil, fmt.Errorf("release: set activeReleaseRef on application %s: %w", app.Name, err)
	}
	return r, nil
}

// errEnvironmentCRDMissing is internal: callers map it to ErrEnvironmentNotFound
// or to an empty result.
var errEnvironmentCRDMissing = errors.New("release: environment CRD does not exist")

// ownedEnvironment reads the Environment CRD and confirms it belongs to
// projectID. A missing CRD and a foreign one are both ErrEnvironmentNotFound
// (the missing case is distinguishable with errors.Is(errEnvironmentCRDMissing)).
func (s *Service) ownedEnvironment(ctx context.Context, projectID, environmentID string) (*paasv1beta1.Environment, error) {
	var env paasv1beta1.Environment
	err := s.client.Get(ctx, types.NamespacedName{Name: paasv1beta1.NamespaceName(environmentID)}, &env)
	if apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("%w: %w", ErrEnvironmentNotFound, errEnvironmentCRDMissing)
	}
	if err != nil {
		return nil, fmt.Errorf("release: get environment %s: %w", environmentID, err)
	}
	if env.Spec.ProjectID != projectID {
		return nil, ErrEnvironmentNotFound
	}
	return &env, nil
}

// ownedRelease reads a Release of an environment owned by projectID; a missing
// or foreign environment is reported as a missing release.
func (s *Service) ownedRelease(ctx context.Context, projectID, environmentID, releaseID string) (*paasv1beta1.Release, error) {
	if _, err := s.ownedEnvironment(ctx, projectID, environmentID); errors.Is(err, ErrEnvironmentNotFound) {
		return nil, ErrReleaseNotFound
	} else if err != nil {
		return nil, err
	}
	var r paasv1beta1.Release
	err := s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: releaseID}, &r)
	if apierrors.IsNotFound(err) {
		return nil, ErrReleaseNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("release: get release %s: %w", releaseID, err)
	}
	return &r, nil
}

func (s *Service) application(ctx context.Context, environmentID, applicationID string) (*paasv1beta1.Application, error) {
	var app paasv1beta1.Application
	err := s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: applicationID}, &app)
	if apierrors.IsNotFound(err) {
		return nil, ErrApplicationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("release: get application %s: %w", applicationID, err)
	}
	return &app, nil
}

func namespaceReady(env *paasv1beta1.Environment) error {
	if notReady := envensure.NamespaceNotReady(env); notReady != nil {
		return &NamespaceNotReadyError{Reason: notReady.Reason, Message: notReady.Message}
	}
	return nil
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
