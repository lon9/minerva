package function

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"google.golang.org/protobuf/proto"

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
	"github.com/lon9/minerva/pkg/workloadid"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
)

// Service implements the Function operations. There is no database: the
// Function and FunctionVersion CRDs in the environment's Namespace are the
// source of truth (docs/design/function-design.md 7章, ADR-0082).
type Service struct {
	client client.Client
	envs   *envensure.Ensurer
	newID  func() string
	// quota is nil unless Project Service quota is wired in (WithQuota).
	quota QuotaReserver
	// builds is nil unless a Build trigger is wired in (WithBuildTrigger).
	builds BuildTrigger
}

// Option customises a Service.
type Option func(*Service)

// WithIDGenerator replaces the Function id generator (tests use it to force a
// hostname collision).
func WithIDGenerator(newID func() string) Option {
	return func(s *Service) { s.newID = newID }
}

// NewService wires a Service over a Kubernetes client and Project Service's
// environment directory.
func NewService(c client.Client, envs envensure.Directory, opts ...Option) *Service {
	s := &Service{client: c, envs: envensure.New(c, envs), newID: func() string { return workloadid.New(workloadid.Function) }}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// CreateFunction creates a Function in the environment's Namespace. It returns
// *envensure.NamespaceNotReadyError (retryable) until the Orchestrator has
// created that Namespace. Nothing runs until a FunctionVersion is activated.
func (s *Service) CreateFunction(ctx context.Context, in CreateInput) (*paasv1beta1.Function, error) {
	if err := validateScope(in.ProjectID, in.EnvironmentID); err != nil {
		return nil, err
	}
	if err := validateName(in.Name); err != nil {
		return nil, err
	}
	if in.Settings.DisplayName == "" {
		in.Settings.DisplayName = in.Name
	}
	settings, err := resolveSettings(in.Settings)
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
	if err := s.requireFreeName(ctx, namespace, in.Name); err != nil {
		return nil, err
	}
	fnName := s.newID()
	reservation, err := namereserve.Reserve(ctx, s.client, namespace, hostalloc.NameScope, in.Name, fnName, hostalloc.WorkloadExists(s.client, namespace))
	if errors.Is(err, namereserve.ErrTaken) {
		return nil, ErrNameTaken
	}
	if err != nil {
		return nil, fmt.Errorf("function: reserve name: %w", err)
	}
	fn, err := s.createReserved(ctx, in, settings, namespace, fnName, reservation)
	if err != nil {
		if relErr := reservation.Release(ctx); relErr != nil {
			err = fmt.Errorf("%w (and releasing the name failed: %v)", err, relErr)
		}
		return nil, err
	}
	return fn, nil
}

// createReserved assigns the hostname, reserves the quota and creates the Function, for a caller
// that already holds the name. It returns the quota it took if it fails, and leaves releasing
// the name to the caller.
func (s *Service) createReserved(ctx context.Context, in CreateInput, settings Settings, namespace, fnName string, reservation *namereserve.Reservation) (*paasv1beta1.Function, error) {
	fn := newFunction(fnName, namespace, in, settings)
	if err := s.assignHostname(ctx, fn); err != nil {
		return nil, err
	}
	if s.quota != nil {
		if err := s.quota.ReserveFunctions(ctx, in.ProjectID, 1); err != nil {
			return nil, err
		}
	}
	if err := s.client.Create(ctx, fn); err != nil {
		s.returnFunctionUnits(ctx, in.ProjectID, 1)
		return nil, fmt.Errorf("function: create function: %w", err)
	}
	if err := reservation.Attach(ctx, fn); err != nil {
		// Without the owner the name would stay reserved after the Function is deleted, so undo the create.
		if delErr := s.client.Delete(ctx, fn); delErr != nil && !apierrors.IsNotFound(delErr) {
			err = fmt.Errorf("%w (and removing the function failed: %v)", err, delErr)
		}
		s.returnFunctionUnits(ctx, in.ProjectID, 1)
		return nil, fmt.Errorf("function: reserve name: %w", err)
	}
	return fn, nil
}

func newFunction(name, namespace string, in CreateInput, settings Settings) *paasv1beta1.Function {
	fn := &paasv1beta1.Function{
		Name:      name,
		Namespace: namespace,
		Labels: managedlabel.Merge(map[string]string{
			paasv1beta1.LabelProjectID:     in.ProjectID,
			paasv1beta1.LabelEnvironmentID: in.EnvironmentID,
			paasv1beta1.LabelFunctionID:    name,
			paasv1beta1.LabelName:          in.Name,
		}, in.Labels),
		Spec: paasv1beta1.FunctionSpec{Name: in.Name},
	}
	applySettings(&fn.Spec, settings)
	return fn
}

// applySettings writes the resolved settings into spec, leaving the name and
// activeVersionRef alone.
func applySettings(spec *paasv1beta1.FunctionSpec, s Settings) {
	spec.DisplayName = s.DisplayName
	spec.Concurrency = s.Concurrency
	spec.TimeoutSeconds = s.TimeoutSeconds
	spec.Scaling = s.Scaling
	spec.Resources = s.Resources
	spec.Invocation = paasv1beta1.FunctionInvocation{Auth: s.InvocationAuth}
	spec.Schedules = s.Schedules
	spec.Triggers = s.Triggers
}

// requireFreeName rejects a name already used in the environment by a Function or an Application,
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

// assignHostname labels the Function with a free hostname label.
func (s *Service) assignHostname(ctx context.Context, fn *paasv1beta1.Function) error {
	label, err := hostalloc.PickLabel(ctx, s.client, fn.Spec.Name, fn.Name)
	if err != nil {
		return err
	}
	fn.Labels[paasv1beta1.LabelHostname] = label
	return nil
}

// GetFunction returns one Function. An environment that belongs to another
// project is reported exactly like a missing function.
func (s *Service) GetFunction(ctx context.Context, projectID, environmentID, functionID string) (*paasv1beta1.Function, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if err := validateFunctionID(functionID); err != nil {
		return nil, err
	}
	if err := s.requireOwnedEnvironment(ctx, projectID, environmentID, ErrFunctionNotFound); err != nil {
		return nil, err
	}
	var fn paasv1beta1.Function
	err := s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: functionID}, &fn)
	if apierrors.IsNotFound(err) {
		return nil, ErrFunctionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("function: get function %s: %w", functionID, err)
	}
	return &fn, nil
}

// ListFunctions pages through the environment's Functions in id order, only the
// one called name when it is set. An
// environment with no Environment CRD yet simply has no Functions.
func (s *Service) ListFunctions(ctx context.Context, projectID, environmentID, name string, pageSize int, pageToken string) ([]paasv1beta1.Function, string, error) {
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
	var list paasv1beta1.FunctionList
	opts := []client.ListOption{client.InNamespace(paasv1beta1.NamespaceName(environmentID))}
	if name != "" {
		opts = append(opts, client.MatchingLabels{paasv1beta1.LabelName: name})
	}
	if err := s.client.List(ctx, &list, opts...); err != nil {
		return nil, "", fmt.Errorf("function: list functions: %w", err)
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

// UpdateFunction changes the settings named in the update mask (paths under
// settings). The name is immutable (fieldmask.ErrImmutable unless set to the
// current value) and a stale etag is refused with etag.ErrMismatch. activeVersionRef
// is never touched.
func (s *Service) UpdateFunction(ctx context.Context, in UpdateInput) (*paasv1beta1.Function, error) {
	resource := in.Resource
	if resource == nil {
		resource = &functionv1.Function{}
	}
	paths, err := fieldmask.Resolve(resource, in.UpdateMask)
	if err != nil {
		return nil, invalidArgument("%v", err)
	}
	var updated *paasv1beta1.Function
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

// updateOnce reads the Function and writes the masked fields back. The Orchestrator writes the
// same object (status, finalizers), so a conflict is routine and UpdateFunction reads and writes
// again; a stale etag still ends the retries because the re-read etag no longer matches.
func (s *Service) updateOnce(ctx context.Context, in UpdateInput, resource *functionv1.Function, paths []string) (*paasv1beta1.Function, error) {
	fn, err := s.GetFunction(ctx, in.ProjectID, in.EnvironmentID, in.FunctionID)
	if err != nil {
		return nil, err
	}
	current := functionToProto(fn)
	if err := fieldmask.CheckImmutable(current, resource, paths); err != nil {
		return nil, err
	}
	if err := requireUpdatable(paths); err != nil {
		return nil, err
	}
	if err := etag.Check(current.GetEtag(), resource.GetEtag()); err != nil {
		return nil, err
	}
	merged := proto.Clone(current).(*functionv1.Function)
	if err := fieldmask.Apply(merged, resource, paths); err != nil {
		return nil, invalidArgument("%v", err)
	}
	if touches(paths, "settings") {
		settings, err := settingsFromProto(merged.GetSettings())
		if err != nil {
			return nil, err
		}
		settings, err = resolveSettings(settings)
		if err != nil {
			return nil, err
		}
		applySettings(&fn.Spec, settings)
	}
	if touches(paths, "labels") {
		if err := validateLabels(merged.GetLabels()); err != nil {
			return nil, err
		}
		fn.Labels = managedlabel.Merge(fn.Labels, merged.GetLabels())
	}
	if err := s.client.Update(ctx, fn); err != nil {
		if apierrors.IsConflict(err) {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("function: update function %s: %w", in.FunctionID, err)
	}
	return fn, nil
}

// DeleteFunction deletes the Function CRD only. Everything the Orchestrator
// generated, and the FunctionVersions, own an ownerReference to it and are
// garbage collected by Kubernetes.
func (s *Service) DeleteFunction(ctx context.Context, projectID, environmentID, functionID string) error {
	fn, err := s.GetFunction(ctx, projectID, environmentID, functionID)
	if err != nil {
		return err
	}
	err = s.client.Delete(ctx, fn)
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("function: delete function %s: %w", functionID, err)
	}
	// Only the delete that actually removed it returns the unit; a concurrent
	// delete that lost the race (NotFound) must not return it a second time.
	if err == nil {
		s.returnFunctionUnits(ctx, projectID, 1)
	}
	return nil
}

// requireOwnedEnvironment checks the Environment CRD exists and belongs to the
// project, mapping both failures to notFound so ids do not leak.
func (s *Service) requireOwnedEnvironment(ctx context.Context, projectID, environmentID string, notFound error) error {
	_, err := s.envs.Existing(ctx, projectID, environmentID)
	if errors.Is(err, envensure.ErrCRDMissing) || errors.Is(err, envensure.ErrProjectMismatch) {
		return notFound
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
