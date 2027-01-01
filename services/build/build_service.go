// Package build implements BuildService: creating and reading Build CRDs. There
// is no database; the CRD in the environment's Namespace is the source of
// truth (docs/design/application-execution-design.md 7章, ADR-0082). Running the
// build is the separate build-controller process's job.
package build

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"sort"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/clusterarch"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/pagetoken"
	"github.com/lon9/minerva/pkg/requestid"
	"github.com/lon9/minerva/pkg/workloadid"
)

const (
	// defaultMaxQueuedPerEnv is ADR-0083's queued-plus-running Build cap.
	defaultMaxQueuedPerEnv = 20

	defaultPageSize = 50
	maxPageSize     = 200
)

// Service implements the Build operations.
type Service struct {
	client     client.Client
	maxTimeout time.Duration
	// maxQueued caps queued plus running Builds per Environment (ADR-0083).
	maxQueued int
	// allowedRegistries is the ADR-0088 allow-list for existing_image sources;
	// empty means no external or own image may be used.
	allowedRegistries map[string]struct{}
	// ownRegistryHost is the platform registry; empty disables project scoping.
	ownRegistryHost string
	// logs reads archived Build logs; nil disables GetBuildLogs.
	logs LogReader
	// logReadTimeout bounds one log read so an unreachable bucket fails fast.
	logReadTimeout time.Duration
	// follower streams live Pod logs; nil disables FollowBuildLogs (ADR-0138).
	follower       PodLogFollower
	followInterval time.Duration
	followPodWait  time.Duration
	// environments, when set, tells the cluster architecture of an Environment.
	environments envensure.Directory
}

// defaultLogReadTimeout is how long GetBuildLogs waits for the log bucket (IMP-32): a bucket
// that drops connections otherwise holds the request for the full client timeout.
const defaultLogReadTimeout = 8 * time.Second

// ServiceOption customises a Service.
type ServiceOption func(*Service)

// WithLogReader enables GetBuildLogs, reading from the system log bucket.
func WithLogReader(r LogReader) ServiceOption {
	return func(s *Service) { s.logs = r }
}

// WithLogReadTimeout bounds one log read (defaultLogReadTimeout when not positive).
func WithLogReadTimeout(d time.Duration) ServiceOption {
	return func(s *Service) {
		if d > 0 {
			s.logReadTimeout = d
		}
	}
}

// WithMaxTimeout sets the longest Build.spec.timeoutSeconds TriggerBuild accepts
// (ADR-0083's 60 minutes when unset or not positive).
func WithMaxTimeout(d time.Duration) ServiceOption {
	return func(s *Service) {
		if d > 0 {
			s.maxTimeout = d
		}
	}
}

// WithMaxQueuedPerEnvironment sets how many unfinished Builds an Environment may
// hold before TriggerBuild returns ErrBuildQueueFull (ADR-0083's 20 when unset
// or not positive).
func WithMaxQueuedPerEnvironment(n int) ServiceOption {
	return func(s *Service) {
		if n > 0 {
			s.maxQueued = n
		}
	}
}

// WithAllowedImageRegistries sets the registries an existing_image source may
// name (ADR-0088). Entries are normalized as by NormalizeRegistryHost; a
// malformed one is dropped, since cmd/build-admin validates them at startup.
func WithAllowedImageRegistries(hosts []string) ServiceOption {
	return func(s *Service) {
		allowed := make(map[string]struct{}, len(hosts))
		for _, h := range hosts {
			if host, err := NormalizeRegistryHost(h); err == nil {
				allowed[host] = struct{}{}
			}
		}
		s.allowedRegistries = allowed
	}
}

// WithOwnRegistryHost names the platform registry, whose existing_image
// references must live under the caller's own project (ADR-0088).
func WithOwnRegistryHost(host string) ServiceOption {
	return func(s *Service) {
		if h, err := NormalizeRegistryHost(host); err == nil {
			s.ownRegistryHost = h
		}
	}
}

// WithEnvironmentArch makes TriggerBuild refuse a Buildpacks Build whose
// Environment runs on a cluster Buildpacks does not support (ADR-0144), so the
// caller learns it at once. Without it only build-controller refuses.
func WithEnvironmentArch(dir envensure.Directory) ServiceOption {
	return func(s *Service) { s.environments = dir }
}

// NewService wires a Service over a Kubernetes client.
func NewService(c client.Client, opts ...ServiceOption) *Service {
	s := &Service{client: c, maxTimeout: defaultMaxTimeout, maxQueued: defaultMaxQueuedPerEnv, logReadTimeout: defaultLogReadTimeout,
		followInterval: defaultFollowPollInterval, followPodWait: defaultFollowPodWait}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// TriggerInput is the input of TriggerBuild.
type TriggerInput struct {
	ProjectID     string
	EnvironmentID string
	// ApplicationID optionally links the Build to an Application (ADR-0073).
	ApplicationID string
	// DestinationRepository defaults to ApplicationID when empty.
	DestinationRepository string
	Source                paasv1beta1.BuildSource
	Builder               paasv1beta1.Builder
	// BuildpacksProfile selects a non-default Buildpacks builder.
	BuildpacksProfile paasv1beta1.BuildpacksProfile
	// BuildEnv is passed to the buildpacks builder as platform env files.
	BuildEnv       []paasv1beta1.BuildEnvVar
	TimeoutSeconds int32
	// Annotations are set on the Build as given, next to paas.dev/trigger.
	Annotations map[string]string
	// Trigger records what started the Build (paas.dev/trigger); empty for a
	// manual trigger. Only paasv1beta1.BuildTriggerWebhook has a meaning: such
	// a Build is released automatically when it succeeds (ADR-0084).
	Trigger string
	// RequestID makes the call safe to retry: the Build's id is derived from it, and a
	// repeat returns the Build the first call created. Empty means no retry protection.
	RequestID string
	// RequestScope separates the request ids of the callers of this method, so the same
	// RequestID used for two different operations does not return the other's Build. Empty
	// means a plain TriggerBuild.
	RequestScope string
}

// defaultRequestScope is the RequestScope of a plain TriggerBuild.
const defaultRequestScope = "trigger-build"

// TriggerBuild creates a Build CRD. The Environment CRD must already exist
// (an Application in the environment brings it into being) and belong to the
// project; *NamespaceNotReadyError (retryable) is returned until the
// Orchestrator has created the Namespace.
func (s *Service) TriggerBuild(ctx context.Context, in TriggerInput) (*paasv1beta1.Build, error) {
	if in.Source.Type == paasv1beta1.BuildSourceGit && in.Source.Git != nil {
		git := *in.Source.Git
		resolved, err := ResolveGitURL(ctx, s.client, in.EnvironmentID, git.CredentialRef, git.URL)
		if err != nil {
			return nil, err
		}
		git.URL = resolved
		in.Source.Git = &git
	}
	if err := s.validateTrigger(&in); err != nil {
		return nil, err
	}
	env, err := s.ownedEnvironment(ctx, in.ProjectID, in.EnvironmentID)
	if err != nil {
		return nil, err
	}
	if err := namespaceReady(env); err != nil {
		return nil, err
	}
	// Before the checks below, so that a retry is not refused for what the first call used up.
	name := buildName(in)
	if in.RequestID != "" {
		existing, err := s.buildNamed(ctx, in.EnvironmentID, name)
		if err != nil || existing != nil {
			return existing, err
		}
	}
	if err := s.checkBuilderArch(ctx, in); err != nil {
		return nil, err
	}
	if err := s.checkGitCredential(ctx, in.EnvironmentID, in.Source); err != nil {
		return nil, err
	}
	if err := s.checkQueueCapacity(ctx, in.EnvironmentID); err != nil {
		return nil, err
	}
	labels := map[string]string{
		paasv1beta1.LabelProjectID:     in.ProjectID,
		paasv1beta1.LabelEnvironmentID: in.EnvironmentID,
		paasv1beta1.LabelBuildActive:   "true",
	}
	var owners []metav1.OwnerReference
	if in.ApplicationID != "" {
		app, err := s.application(ctx, in.EnvironmentID, in.ApplicationID)
		if err != nil {
			return nil, err
		}
		labels[paasv1beta1.LabelApplicationID] = in.ApplicationID
		owners = []metav1.OwnerReference{{
			APIVersion: paasv1beta1.GroupVersion.String(), Kind: "Application", Name: app.Name, UID: app.UID,
		}}
	}
	b := &paasv1beta1.Build{
		Name:            name,
		Namespace:       paasv1beta1.NamespaceName(in.EnvironmentID),
		Labels:          labels,
		OwnerReferences: owners,
		Spec: paasv1beta1.BuildSpec{
			ApplicationRef:    in.ApplicationID,
			Destination:       paasv1beta1.BuildDestination{Repository: in.DestinationRepository},
			Source:            in.Source,
			Builder:           in.Builder,
			BuildpacksProfile: in.BuildpacksProfile,
			BuildEnv:          in.BuildEnv,
			TimeoutSeconds:    in.TimeoutSeconds,
		},
	}
	b.Annotations = maps.Clone(in.Annotations)
	if in.Trigger != "" {
		if b.Annotations == nil {
			b.Annotations = map[string]string{}
		}
		b.Annotations[paasv1beta1.AnnotationBuildTrigger] = in.Trigger
	}
	if err := s.client.Create(ctx, b); err != nil {
		// A concurrent call with the same RequestID created it first.
		if in.RequestID != "" && apierrors.IsAlreadyExists(err) {
			existing, getErr := s.buildNamed(ctx, in.EnvironmentID, name)
			if getErr != nil || existing != nil {
				return existing, getErr
			}
		}
		return nil, fmt.Errorf("build: create build: %w", err)
	}
	return b, nil
}

// buildName returns a fresh Build id, or the one derived from the input's RequestID. The
// Namespace already separates environments, so the id need not.
func buildName(in TriggerInput) string {
	if in.RequestID == "" {
		return workloadid.New(workloadid.Build)
	}
	scope := in.RequestScope
	if scope == "" {
		scope = defaultRequestScope
	}
	return string(workloadid.Build) + "-" + requestid.Suffix(scope, in.ApplicationID, in.DestinationRepository, in.RequestID)
}

// buildNamed returns the environment's Build of that name, or nil when there is none.
func (s *Service) buildNamed(ctx context.Context, environmentID, name string) (*paasv1beta1.Build, error) {
	var b paasv1beta1.Build
	err := s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: name}, &b)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("build: look up earlier trigger request: %w", err)
	}
	return &b, nil
}

// checkBuilderArch asks for the cluster's architecture only for the one builder
// that depends on it.
func (s *Service) checkBuilderArch(ctx context.Context, in TriggerInput) error {
	if s.environments == nil || in.Builder != paasv1beta1.BuilderBuildpacks {
		return nil
	}
	info, err := s.environments.GetEnvironment(ctx, in.ProjectID, in.EnvironmentID)
	if err != nil {
		return fmt.Errorf("build: read the environment's cluster architecture: %w", err)
	}
	if !clusterarch.SupportsBuildpacks(info.ClusterArch) {
		return invalidArgument("buildpacks (also used to deploy a Function from source) is not available on this environment's %s cluster; use the buildkit builder or a prebuilt image", info.ClusterArch)
	}
	return nil
}

func (s *Service) validateTrigger(in *TriggerInput) error {
	if err := validateScope(in.ProjectID, in.EnvironmentID); err != nil {
		return err
	}
	if in.ApplicationID != "" {
		if err := validateApplicationID(in.ApplicationID); err != nil {
			return err
		}
		if in.DestinationRepository == "" {
			in.DestinationRepository = in.ApplicationID
		}
	}
	if len(in.RequestID) > requestid.MaxLength {
		return invalidArgument("request_id must be at most %d characters", requestid.MaxLength)
	}
	if err := validateRepository(in.DestinationRepository); err != nil {
		return err
	}
	if err := validateSource(in.Source); err != nil {
		return err
	}
	if in.Source.Type == paasv1beta1.BuildSourceImage {
		if err := validateImageRegistry(in.Source.ExistingImage, s.allowedRegistries); err != nil {
			return err
		}
		if err := validateOwnRegistryScope(in.Source.ExistingImage, s.ownRegistryHost, in.ProjectID); err != nil {
			return err
		}
	}
	if err := validateBuilder(in.Source, in.Builder); err != nil {
		return err
	}
	return validateTimeout(in.TimeoutSeconds, s.maxTimeout)
}

// GetBuild returns one Build. An environment that belongs to another project is
// reported exactly like a missing build.
func (s *Service) GetBuild(ctx context.Context, projectID, environmentID, buildID string) (*paasv1beta1.Build, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if err := validateBuildID(buildID); err != nil {
		return nil, err
	}
	if _, err := s.ownedEnvironment(ctx, projectID, environmentID); errors.Is(err, ErrEnvironmentNotFound) {
		return nil, ErrBuildNotFound
	} else if err != nil {
		return nil, err
	}
	var b paasv1beta1.Build
	err := s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: buildID}, &b)
	if apierrors.IsNotFound(err) {
		return nil, ErrBuildNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("build: get build %s: %w", buildID, err)
	}
	return &b, nil
}

// CancelBuild asks build-controller to stop an unfinished Build. The Build's spec
// is immutable, so the request is the AnnotationBuildCancelRequested annotation;
// the controller deletes the Pod and records the Cancelled phase. Asking again,
// or for a Build already Cancelled, succeeds without a change. A Build that
// finished by itself cannot be cancelled (ErrBuildFinished).
func (s *Service) CancelBuild(ctx context.Context, projectID, environmentID, buildID string) (*paasv1beta1.Build, error) {
	b, err := s.GetBuild(ctx, projectID, environmentID, buildID)
	if err != nil {
		return nil, err
	}
	switch b.Status.Phase {
	case paasv1beta1.BuildPhaseCancelled:
		return b, nil
	case paasv1beta1.BuildPhaseSucceeded, paasv1beta1.BuildPhaseFailed:
		return nil, fmt.Errorf("%w: build %s is %s", ErrBuildFinished, buildID, b.Status.Phase)
	}
	if b.Annotations[paasv1beta1.AnnotationBuildCancelRequested] == "true" {
		return b, nil
	}
	updated := b.DeepCopy()
	if updated.Annotations == nil {
		updated.Annotations = map[string]string{}
	}
	updated.Annotations[paasv1beta1.AnnotationBuildCancelRequested] = "true"
	// A merge patch needs only the patch verb and cannot overwrite what the controller
	// changed in the meantime (labels, finalizers).
	if err := s.client.Patch(ctx, updated, client.MergeFrom(b)); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, ErrBuildNotFound
		}
		return nil, fmt.Errorf("build: cancel build %s: %w", buildID, err)
	}
	return updated, nil
}

// GetBuildLogs returns the archived log of one Build. Ownership is checked the
// same way as GetBuild, before the bucket is touched. A Build without logsRef has
// nothing archived yet, which is reported as ErrLogNotFound rather than probing
// the bucket.
func (s *Service) GetBuildLogs(ctx context.Context, projectID, environmentID, buildID string) ([]byte, error) {
	if s.logs == nil {
		return nil, ErrLogsDisabled
	}
	b, err := s.GetBuild(ctx, projectID, environmentID, buildID)
	if err != nil {
		return nil, err
	}
	if b.Status.LogsRef == "" {
		return nil, ErrLogNotFound
	}
	readCtx, cancel := context.WithTimeout(ctx, s.logReadTimeout)
	defer cancel()
	data, err := s.logs.Get(readCtx, logObjectKey(b))
	if errors.Is(err, ErrLogNotFound) {
		return nil, err
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("build: read log of %s: %w", buildID, ctx.Err())
		}
		return nil, fmt.Errorf("%w: read log of %s: %v", ErrLogStoreUnavailable, buildID, err)
	}
	return data, nil
}

// ListBuilds pages through the environment's Builds in name order, optionally
// only those made for applicationID. An environment with no Environment CRD yet
// simply has no Builds.
func (s *Service) ListBuilds(ctx context.Context, projectID, environmentID, applicationID string, pageSize int, pageToken string) ([]paasv1beta1.Build, string, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, "", err
	}
	if applicationID != "" {
		if err := validateApplicationID(applicationID); err != nil {
			return nil, "", err
		}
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
	opts := []client.ListOption{client.InNamespace(paasv1beta1.NamespaceName(environmentID))}
	if applicationID != "" {
		opts = append(opts, client.MatchingLabels{paasv1beta1.LabelApplicationID: applicationID})
	}
	var list paasv1beta1.BuildList
	if err := s.client.List(ctx, &list, opts...); err != nil {
		return nil, "", fmt.Errorf("build: list builds: %w", err)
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

// errEnvironmentCRDMissing is internal: callers map it to ErrEnvironmentNotFound
// or to an empty result.
var errEnvironmentCRDMissing = errors.New("build: environment CRD does not exist")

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
		return nil, fmt.Errorf("build: get environment %s: %w", environmentID, err)
	}
	if env.Spec.ProjectID != projectID {
		return nil, ErrEnvironmentNotFound
	}
	return &env, nil
}

func (s *Service) application(ctx context.Context, environmentID, applicationID string) (*paasv1beta1.Application, error) {
	var app paasv1beta1.Application
	err := s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: applicationID}, &app)
	if apierrors.IsNotFound(err) {
		return nil, ErrApplicationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("build: get application %s: %w", applicationID, err)
	}
	return &app, nil
}

// checkGitCredential refuses a credential_ref that names no GitCredential in the
// environment, or one registered for another host than the URL's. The reconciler
// enforces both again when it clones; checking here turns a failure that would
// only show up in the Build's status minutes later into an immediate error.
func (s *Service) checkGitCredential(ctx context.Context, environmentID string, src paasv1beta1.BuildSource) error {
	if src.Git == nil || src.Git.CredentialRef == "" {
		return nil
	}
	var gc paasv1beta1.GitCredential
	err := s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: src.Git.CredentialRef}, &gc)
	if apierrors.IsNotFound(err) {
		return ErrGitCredentialNotFound
	}
	if err != nil {
		return fmt.Errorf("build: get git credential %s: %w", src.Git.CredentialRef, err)
	}
	if u, perr := url.Parse(src.Git.URL); perr != nil || !strings.EqualFold(u.Hostname(), gc.Spec.Host) {
		return invalidArgument("source.git.credential_ref is only for host %q", gc.Spec.Host)
	}
	return nil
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

// checkQueueCapacity counts the Environment's unfinished Builds (a Build that
// has no phase yet is queued) and refuses a new one at the cap. The count is a
// read-then-create, so concurrent triggers may overshoot by a few; the cap
// bounds load rather than guaranteeing an exact limit.
func (s *Service) checkQueueCapacity(ctx context.Context, environmentID string) error {
	var builds paasv1beta1.BuildList
	if err := s.client.List(ctx, &builds, client.InNamespace(paasv1beta1.NamespaceName(environmentID))); err != nil {
		return fmt.Errorf("build: count queued builds: %w", err)
	}
	unfinished := 0
	for i := range builds.Items {
		if !isTerminal(builds.Items[i].Status.Phase) {
			unfinished++
		}
	}
	if unfinished >= s.maxQueued {
		return fmt.Errorf("%w: %d unfinished builds (limit %d)", ErrBuildQueueFull, unfinished, s.maxQueued)
	}
	return nil
}
