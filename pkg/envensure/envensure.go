// Package envensure is the Environment-CRD bootstrap shared by the services
// that write into an Environment's Namespace (Application, Config). The
// Environment CRD is what asks the Orchestrator to create `env-<id>`
// (ADR-0059); whichever service is used first for an Environment creates it,
// so every such service needs the same idempotent ensure logic.
package envensure

import (
	"context"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

var (
	// ErrEnvironmentNotFound means the environment does not exist in the project.
	ErrEnvironmentNotFound = errors.New("envensure: environment not found")
	// ErrProjectMismatch means an Environment CRD claims a different project than
	// Project Service does. That is corrupted state, never a caller mistake.
	ErrProjectMismatch = errors.New("envensure: environment CRD belongs to a different project")
	// ErrCRDMissing means no Environment CRD exists yet for the id; only Ensure
	// ever brings one into being.
	ErrCRDMissing = errors.New("envensure: environment CRD does not exist")
)

// NamespaceNotReadyError means the Orchestrator has not yet created the
// Environment's Namespace, so nothing can be written into it. The caller
// should retry (UNAVAILABLE); Reason/Message come from the Environment CRD's
// NamespaceReady condition so a stuck Orchestrator is visible to the caller
// (docs/design/application-execution-design.md 4章, ADR-0059 Risks).
type NamespaceNotReadyError struct {
	Reason  string
	Message string
}

func (e *NamespaceNotReadyError) Error() string {
	return fmt.Sprintf("environment namespace is not ready: %s: %s", e.Reason, e.Message)
}

// Info is what Project Service knows about an environment.
type Info struct {
	ID        string
	ProjectID string
	Name      string
	// ClusterID is the workload cluster the environment's Project runs on
	// (ADR-0097).
	ClusterID string
	// ClusterArch is that cluster's CPU architecture (pkg/clusterarch,
	// ADR-0144).
	ClusterArch string
}

// Directory resolves an environment through Project Service's tenant
// GetEnvironment RPC (ADR-0059 Decision 2). Implementations return
// ErrEnvironmentNotFound when the environment does not exist in the project.
type Directory interface {
	GetEnvironment(ctx context.Context, projectID, environmentID string) (Info, error)
}

// Ensurer reads and bootstraps Environment CRDs.
type Ensurer struct {
	client client.Client
	dir    Directory
}

// New wires an Ensurer over a Kubernetes client and Project Service's directory.
func New(c client.Client, dir Directory) *Ensurer {
	return &Ensurer{client: c, dir: dir}
}

// Existing reads the Environment CRD and confirms it belongs to projectID. It
// never creates anything: ErrCRDMissing or ErrProjectMismatch otherwise.
func (e *Ensurer) Existing(ctx context.Context, projectID, environmentID string) (*paasv1beta1.Environment, error) {
	var env paasv1beta1.Environment
	err := e.client.Get(ctx, types.NamespacedName{Name: paasv1beta1.NamespaceName(environmentID)}, &env)
	if apierrors.IsNotFound(err) {
		return nil, ErrCRDMissing
	}
	if err != nil {
		return nil, fmt.Errorf("get environment %s: %w", environmentID, err)
	}
	if env.Spec.ProjectID != projectID {
		return nil, ErrProjectMismatch
	}
	return &env, nil
}

// SetSuspended sets Environment.spec.suspended, which stops (or resumes) every Application,
// Function and Job in the Environment (DES-20). It is idempotent. An Environment with no CRD
// yet has no workload, so there is nothing to stop and it returns nil without creating one.
// A CRD that belongs to another Project is ErrProjectMismatch.
func (e *Ensurer) SetSuspended(ctx context.Context, projectID, environmentID string, suspended bool) error {
	env, err := e.Existing(ctx, projectID, environmentID)
	if errors.Is(err, ErrCRDMissing) {
		return nil
	}
	if err != nil {
		return err
	}
	if env.Spec.Suspended == suspended {
		return nil
	}
	env.Spec.Suspended = suspended
	if err := e.client.Update(ctx, env); err != nil {
		return fmt.Errorf("set suspended=%t on environment %s: %w", suspended, environmentID, err)
	}
	return nil
}

// ListScope resolves the scope of a List call. It reports true when the
// Environment CRD exists and belongs to projectID. It reports false with no
// error when the environment exists in the project but nothing was ever created
// in it (no CRD yet), so the caller returns an empty page. An environment that
// Project Service does not know, or whose CRD belongs to another project, is
// ErrEnvironmentNotFound: a wrong or deleted ID must not look like "nothing
// here" (IMP-40). Any other lookup failure is returned as is.
func (e *Ensurer) ListScope(ctx context.Context, projectID, environmentID string) (bool, error) {
	_, err := e.Existing(ctx, projectID, environmentID)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, ErrProjectMismatch):
		return false, ErrEnvironmentNotFound
	case errors.Is(err, ErrCRDMissing):
		if _, err := e.dir.GetEnvironment(ctx, projectID, environmentID); err != nil {
			return false, err
		}
		return false, nil
	default:
		return false, err
	}
}

// Ensure confirms with Project Service that the environment exists in the
// project, idempotently creates its Environment CRD, and reports
// *NamespaceNotReadyError until the Orchestrator has bootstrapped the Namespace.
func (e *Ensurer) Ensure(ctx context.Context, projectID, environmentID string) error {
	info, err := e.dir.GetEnvironment(ctx, projectID, environmentID)
	if err != nil {
		return err
	}
	env, err := e.Existing(ctx, projectID, environmentID)
	if errors.Is(err, ErrCRDMissing) {
		env, err = e.create(ctx, info)
	}
	if err != nil {
		return err
	}
	return namespaceReady(env)
}

func (e *Ensurer) create(ctx context.Context, info Info) (*paasv1beta1.Environment, error) {
	env := &paasv1beta1.Environment{
		Name:   paasv1beta1.NamespaceName(info.ID),
		Labels: map[string]string{paasv1beta1.LabelProjectID: info.ProjectID},
		Spec:   paasv1beta1.EnvironmentSpec{ProjectID: info.ProjectID, EnvironmentID: info.ID},
	}
	err := e.client.Create(ctx, env)
	if apierrors.IsAlreadyExists(err) {
		// A concurrent writer (another service) won the race; adopt its object.
		return e.Existing(ctx, info.ProjectID, info.ID)
	}
	if err != nil {
		return nil, fmt.Errorf("create environment %s: %w", info.ID, err)
	}
	return env, nil
}

func namespaceReady(env *paasv1beta1.Environment) error {
	if notReady := NamespaceNotReady(env); notReady != nil {
		return notReady
	}
	return nil
}

// NamespaceNotReady reports why env's Namespace is not usable yet, or nil once
// the Orchestrator has marked it ready. Services with their own
// NamespaceNotReadyError type (build, release) wrap the result so the shared
// condition check lives in one place.
func NamespaceNotReady(env *paasv1beta1.Environment) *NamespaceNotReadyError {
	cond := apimeta.FindStatusCondition(env.Status.Conditions, paasv1beta1.ConditionNamespaceReady)
	switch {
	case cond == nil:
		return &NamespaceNotReadyError{Reason: "Pending", Message: "waiting for the Orchestrator to create the Namespace"}
	case cond.Status != metav1.ConditionTrue:
		return &NamespaceNotReadyError{Reason: cond.Reason, Message: cond.Message}
	}
	return nil
}
