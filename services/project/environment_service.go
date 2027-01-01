package project

import (
	"context"
	"errors"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/etag"
)

// environmentRepo is the subset of *projectrepo.EnvironmentRepository
// EnvironmentService needs.
type environmentRepo interface {
	Create(ctx context.Context, projectID, name string, labels map[string]string) (projectrepo.Environment, error)
	CreateOwned(ctx context.Context, projectID, taskID, name string, labels map[string]string) (projectrepo.Environment, error)
	ListByProject(ctx context.Context, projectID, name string) ([]projectrepo.Environment, error)
	Get(ctx context.Context, id string) (projectrepo.Environment, error)
	Update(ctx context.Context, id, name string, labels map[string]string, ifUpdatedAt time.Time) (projectrepo.Environment, error)
	Delete(ctx context.Context, id string) error
}

// EnvironmentService implements ProjectService's Environment-resource RPCs.
// Unlike Project, Environment has no permission scope of its own (design
// doc 1章) and no cross-service call to make, so it is a thin passthrough
// to the repository.
type EnvironmentService struct {
	environments environmentRepo
	deletionHook environmentDeletionHook
}

// environmentDeletionHook is told about an Environment before its row is
// removed (ADR-0068).
type environmentDeletionHook interface {
	OnEnvironmentDeleted(ctx context.Context, projectID, environmentID, clusterID string) error
}

// EnvironmentServiceOption configures optional EnvironmentService collaborators.
type EnvironmentServiceOption func(*EnvironmentService)

// WithEnvironmentDeletionHook makes DeleteEnvironment notify hook first.
func WithEnvironmentDeletionHook(hook environmentDeletionHook) EnvironmentServiceOption {
	return func(s *EnvironmentService) { s.deletionHook = hook }
}

func NewEnvironmentService(environments environmentRepo, opts ...EnvironmentServiceOption) *EnvironmentService {
	s := &EnvironmentService{environments: environments}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *EnvironmentService) CreateEnvironment(ctx context.Context, projectID, name string, labels map[string]string) (projectrepo.Environment, error) {
	return s.environments.Create(ctx, projectID, name, labels)
}

// CreateOwnedEnvironment creates an Environment that the Task taskID deletes
// when it expires or is closed (ADR-0157).
func (s *EnvironmentService) CreateOwnedEnvironment(ctx context.Context, projectID, taskID, name string, labels map[string]string) (projectrepo.Environment, error) {
	return s.environments.CreateOwned(ctx, projectID, taskID, name, labels)
}

// ListEnvironments lists the Project's Environments; a non-empty name narrows
// it to the one with exactly that name.
func (s *EnvironmentService) ListEnvironments(ctx context.Context, projectID, name string) ([]projectrepo.Environment, error) {
	return s.environments.ListByProject(ctx, projectID, name)
}

// GetEnvironment resolves an environment by id. The Connect handler compares
// its project_id with the one a request names.
func (s *EnvironmentService) GetEnvironment(ctx context.Context, id string) (projectrepo.Environment, error) {
	return s.environments.Get(ctx, id)
}

// UpdateEnvironment sets an Environment's name and labels, but only if it has
// not changed since ifUpdatedAt (the value the caller read); otherwise it
// returns etag.ErrMismatch. Only the name and labels are mutable; the id, and
// so the env-<id> Namespace, stay as they are.
func (s *EnvironmentService) UpdateEnvironment(ctx context.Context, id, name string, labels map[string]string, ifUpdatedAt time.Time) (projectrepo.Environment, error) {
	e, err := s.environments.Update(ctx, id, name, labels, ifUpdatedAt)
	if errors.Is(err, projectrepo.ErrStale) {
		return projectrepo.Environment{}, etag.ErrMismatch
	}
	return e, err
}

// DeleteEnvironment notifies the deletion hook before removing the row, so a
// failed notification leaves the Environment in place and the call can simply
// be retried (the hook is idempotent). Removing the row first would leave a
// Namespace nobody can ask to be cleaned up.
func (s *EnvironmentService) DeleteEnvironment(ctx context.Context, id string) error {
	if s.deletionHook != nil {
		env, err := s.environments.Get(ctx, id)
		if err != nil {
			return err
		}
		if err := s.deletionHook.OnEnvironmentDeleted(ctx, env.ProjectID, id, env.ClusterID); err != nil {
			return err
		}
	}
	return s.environments.Delete(ctx, id)
}
