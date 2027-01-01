package workspace

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/namereserve"
	"github.com/lon9/minerva/pkg/pagetoken"
	"github.com/lon9/minerva/pkg/resname"
	"github.com/lon9/minerva/pkg/taskowner"
	"github.com/lon9/minerva/pkg/workloadid"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
	// nameScope is the namereserve scope of workspace names.
	nameScope = "workspace"

	maxDisplayNameRunes = 128
	maxImageLength      = 512

	// MinTTL, DefaultTTL and MaxTTL bound a workspace's lifetime (workspace-design.md ch.8).
	MinTTL     = time.Minute
	DefaultTTL = time.Hour
	MaxTTL     = 24 * time.Hour

	// DefaultMaxWorkspaces is how many workspaces a Project may have at once.
	DefaultMaxWorkspaces = 10
)

// Service implements the workspace operations. The Workspace CRDs are the source of truth.
type Service struct {
	client        client.Client
	envs          *envensure.Ensurer
	exec          Executor
	images        Images
	maxWorkspaces int
	newID         func() string
	now           func() time.Time
	tasks         taskowner.Checker
}

// Option customises a Service.
type Option func(*Service)

// WithImages sets the images a workspace may run. Without it none is allowed.
func WithImages(i Images) Option { return func(s *Service) { s.images = i } }

// WithMaxWorkspaces replaces DefaultMaxWorkspaces.
func WithMaxWorkspaces(n int) Option { return func(s *Service) { s.maxWorkspaces = n } }

// WithIDGenerator replaces the workspace id generator.
func WithIDGenerator(newID func() string) Option { return func(s *Service) { s.newID = newID } }

// WithTaskChecker lets a workspace show a Task's directory of a Volume. Without it a task_id is
// refused.
func WithTaskChecker(c taskowner.Checker) Option { return func(s *Service) { s.tasks = c } }

// WithClock replaces the wall clock.
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// NewService wires a Service over a Kubernetes client, Project Service's environment directory and
// the exec path into the workload clusters.
func NewService(c client.Client, envs envensure.Directory, exec Executor, opts ...Option) *Service {
	s := &Service{
		client:        c,
		envs:          envensure.New(c, envs),
		exec:          exec,
		maxWorkspaces: DefaultMaxWorkspaces,
		newID:         func() string { return workloadid.New(workloadid.Workspace) },
		now:           time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// CreateInput is a CreateWorkspace request. The zero Plan, Network and TTL take the defaults.
type CreateInput struct {
	ProjectID     string
	EnvironmentID string
	Name          string
	DisplayName   string
	Image         string
	Plan          paasv1beta1.WorkspacePlan
	Network       paasv1beta1.WorkspaceNetwork
	TTL           time.Duration
	// Volumes are the ReadWriteMany Volumes to show (ADR-0176). The caller has checked the
	// permission for them.
	Volumes []VolumeMountInput
	// TaskID only names the Volume directory (tasks/<TaskID>); it does not make a Task own the
	// workspace.
	TaskID string
	// ApplicationAccess are the Applications of the Environment whose ports the workspace may
	// reach (ADR-0174). The caller has checked the permission for them.
	ApplicationAccess []ApplicationAccessInput
}

// CreateWorkspace writes the Workspace CRD; the Orchestrator makes its Pod. The caller has checked
// the permission for in.Network. It returns *envensure.NamespaceNotReadyError (retryable) until the
// Environment's Namespace exists.
func (s *Service) CreateWorkspace(ctx context.Context, in CreateInput) (*paasv1beta1.Workspace, error) {
	spec, err := s.resolveCreate(in)
	if err != nil {
		return nil, err
	}
	// The Task does not own the workspace, which goes at its own expiry, but it does own the
	// directory task_id names, so it must be open before and after the create.
	return taskowner.Create(ctx, s.tasks, in.ProjectID, in.TaskID,
		func() (*paasv1beta1.Workspace, error) { return s.create(ctx, in, spec) },
		func(ctx context.Context, ws *paasv1beta1.Workspace) error {
			return client.IgnoreNotFound(s.client.Delete(ctx, ws))
		})
}

// create makes the workspace of a validated request.
func (s *Service) create(ctx context.Context, in CreateInput, spec paasv1beta1.WorkspaceSpec) (*paasv1beta1.Workspace, error) {
	if err := s.envs.Ensure(ctx, in.ProjectID, in.EnvironmentID); err != nil {
		return nil, err
	}
	namespace := paasv1beta1.NamespaceName(in.EnvironmentID)
	if err := s.checkVolumes(ctx, namespace, in.ProjectID, in.Volumes); err != nil {
		return nil, err
	}
	access, err := s.resolveApplicationAccess(ctx, namespace, in.ProjectID, in.ApplicationAccess)
	if err != nil {
		return nil, err
	}
	spec.ApplicationAccess = access
	var named paasv1beta1.WorkspaceList
	if err := s.client.List(ctx, &named, client.InNamespace(namespace), client.MatchingLabels{paasv1beta1.LabelName: spec.Name}); err != nil {
		return nil, fmt.Errorf("workspace: list workspaces: %w", err)
	}
	if len(named.Items) > 0 {
		return nil, ErrDuplicateName
	}
	id := s.newID()
	reservation, err := namereserve.Reserve(ctx, s.client, namespace, nameScope, spec.Name, id, s.exists(namespace))
	if errors.Is(err, namereserve.ErrTaken) {
		return nil, ErrDuplicateName
	}
	if err != nil {
		return nil, fmt.Errorf("workspace: reserve name: %w", err)
	}
	ws, err := s.createReserved(ctx, in, spec, namespace, id, reservation)
	if err != nil {
		if relErr := reservation.Release(ctx); relErr != nil {
			err = fmt.Errorf("%w (and releasing the name failed: %v)", err, relErr)
		}
		return nil, err
	}
	return ws, nil
}

func (s *Service) createReserved(ctx context.Context, in CreateInput, spec paasv1beta1.WorkspaceSpec, namespace, id string, reservation *namereserve.Reservation) (*paasv1beta1.Workspace, error) {
	if err := s.checkLimit(ctx, in.ProjectID); err != nil {
		return nil, err
	}
	spec.Volumes = volumeMounts(in, id)
	ws := &paasv1beta1.Workspace{
		ObjectMeta: metav1.ObjectMeta{
			Name: id, Namespace: namespace,
			Labels: map[string]string{
				paasv1beta1.LabelProjectID:     in.ProjectID,
				paasv1beta1.LabelEnvironmentID: in.EnvironmentID,
				paasv1beta1.LabelName:          spec.Name,
			},
		},
		Spec: spec,
	}
	if err := s.client.Create(ctx, ws); err != nil {
		return nil, fmt.Errorf("workspace: create workspace: %w", err)
	}
	if err := reservation.Attach(ctx, ws); err != nil {
		if delErr := s.client.Delete(ctx, ws); delErr != nil && !apierrors.IsNotFound(delErr) {
			err = fmt.Errorf("%w (and removing the workspace failed: %v)", err, delErr)
		}
		return nil, fmt.Errorf("workspace: reserve name: %w", err)
	}
	return ws, nil
}

// checkLimit counts the Project's workspaces. A Project runs on one workload cluster (ADR-0097),
// the one ctx is routed to. Nothing is reserved: an expired workspace is deleted by the
// Orchestrator, which could not hand a reservation back.
func (s *Service) checkLimit(ctx context.Context, projectID string) error {
	var list paasv1beta1.WorkspaceList
	if err := s.client.List(ctx, &list, client.MatchingLabels{paasv1beta1.LabelProjectID: projectID}); err != nil {
		return fmt.Errorf("workspace: list project workspaces: %w", err)
	}
	live := slices.DeleteFunc(list.Items, func(w paasv1beta1.Workspace) bool {
		return !w.DeletionTimestamp.IsZero() || !w.Spec.ExpireTime.After(s.now())
	})
	if len(live) >= s.maxWorkspaces {
		return fmt.Errorf("%w: a project may have at most %d workspaces; delete one you no longer need", ErrLimitExceeded, s.maxWorkspaces)
	}
	return nil
}

func (s *Service) exists(namespace string) namereserve.HolderExists {
	return func(ctx context.Context, name string) (bool, error) {
		var ws paasv1beta1.Workspace
		err := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &ws)
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return err == nil, err
	}
}

func (s *Service) resolveCreate(in CreateInput) (paasv1beta1.WorkspaceSpec, error) {
	var none paasv1beta1.WorkspaceSpec
	if err := validateScope(in.ProjectID, in.EnvironmentID); err != nil {
		return none, err
	}
	if err := resname.Validate(in.Name); err != nil {
		return none, invalidArgument("name: %v", err)
	}
	if err := validateVolumeRequest(in); err != nil {
		return none, err
	}
	if err := validateAccessRequest(in.ApplicationAccess); err != nil {
		return none, err
	}
	displayName := in.DisplayName
	if displayName == "" {
		displayName = in.Name
	}
	if !utf8.ValidString(displayName) || utf8.RuneCountInString(displayName) > maxDisplayNameRunes || strings.ContainsFunc(displayName, unicode.IsControl) {
		return none, invalidArgument("display_name must be at most %d characters without control characters", maxDisplayNameRunes)
	}
	if in.Image == "" || len(in.Image) > maxImageLength {
		return none, invalidArgument("image must be 1 to %d characters", maxImageLength)
	}
	if err := s.images.check(in.ProjectID, in.Image); err != nil {
		return none, err
	}
	plan := in.Plan
	if plan == "" {
		plan = paasv1beta1.WorkspacePlanSmall
	}
	network := in.Network
	if network == "" {
		network = paasv1beta1.WorkspaceNetworkNone
	}
	ttl := in.TTL
	if ttl == 0 {
		ttl = DefaultTTL
	}
	if ttl < MinTTL || ttl > MaxTTL {
		return none, invalidArgument("ttl_seconds must be between %d and %d", int(MinTTL.Seconds()), int(MaxTTL.Seconds()))
	}
	return paasv1beta1.WorkspaceSpec{
		Name: in.Name, DisplayName: displayName, Image: in.Image, Plan: plan, Network: network,
		ExpireTime: metav1.NewTime(s.now().Add(ttl).Truncate(time.Second)),
	}, nil
}

// GetWorkspace returns one workspace of the environment.
func (s *Service) GetWorkspace(ctx context.Context, projectID, environmentID, id string) (*paasv1beta1.Workspace, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if !workloadid.Valid(workloadid.Workspace, id) {
		return nil, invalidArgument("workspace_id is malformed")
	}
	_, err := s.envs.Existing(ctx, projectID, environmentID)
	if errors.Is(err, envensure.ErrCRDMissing) || errors.Is(err, envensure.ErrProjectMismatch) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var ws paasv1beta1.Workspace
	err = s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: id}, &ws)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("workspace: get workspace %s: %w", id, err)
	}
	return &ws, nil
}

// ListWorkspaces pages through the environment's workspaces in id order; a non-empty name keeps
// only the workspace with that name.
func (s *Service) ListWorkspaces(ctx context.Context, projectID, environmentID, name string, pageSize int, pageToken string) ([]paasv1beta1.Workspace, string, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, "", err
	}
	exists, err := s.envs.ListScope(ctx, projectID, environmentID)
	if err != nil || !exists {
		return nil, "", err
	}
	after, err := pagetoken.DecodeName(pageToken)
	if err != nil {
		return nil, "", invalidArgument("page_token is malformed")
	}
	opts := []client.ListOption{client.InNamespace(paasv1beta1.NamespaceName(environmentID))}
	if name != "" {
		opts = append(opts, client.MatchingLabels{paasv1beta1.LabelName: name})
	}
	var list paasv1beta1.WorkspaceList
	if err := s.client.List(ctx, &list, opts...); err != nil {
		return nil, "", fmt.Errorf("workspace: list workspaces: %w", err)
	}
	items := list.Items
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	items = items[sort.Search(len(items), func(i int) bool { return items[i].Name > after }):]
	limit := apipage.Clamp(pageSize, defaultPageSize, maxPageSize)
	if len(items) <= limit {
		return items, "", nil
	}
	return items[:limit], pagetoken.EncodeName(items[limit-1].Name), nil
}

// DeleteWorkspace deletes the Workspace; its Pod goes with it. Idempotent while it is going.
func (s *Service) DeleteWorkspace(ctx context.Context, projectID, environmentID, id string) error {
	ws, err := s.GetWorkspace(ctx, projectID, environmentID, id)
	if err != nil {
		return err
	}
	if !ws.DeletionTimestamp.IsZero() {
		return nil
	}
	if err := s.client.Delete(ctx, ws); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("workspace: delete workspace %s: %w", id, err)
	}
	return nil
}

func validateScope(projectID, environmentID string) error {
	if projectID == "" {
		return invalidArgument("project_id must not be empty")
	}
	if !idfmt.IsEnvironmentID(environmentID) {
		return invalidArgument("environment_id is malformed")
	}
	return nil
}
