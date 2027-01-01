package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/db/repo"
)

// projectDeletionPageSize is how many ServiceAccounts one List call fetches
// while emptying a project; it only bounds memory, not the total deleted.
const projectDeletionPageSize = 100

// projectServiceAccounts is the subset of *ServiceAccountService the
// deletion needs. Going through the service (not the repository) removes each
// account's Hydra client too.
type projectServiceAccounts interface {
	List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.ServiceAccount, string, error)
	Delete(ctx context.Context, id string) error
}

// projectAuthorizationData is the subset of *repo.ProjectDataRepository the
// deletion needs.
type projectAuthorizationData interface {
	DeleteAuthorizationData(ctx context.Context, projectID string) error
}

// ProjectDeletionService is IAM's part of the Project deletion cascade
// (ADR-0074 addendum (a)): it removes everything IAM holds for a project and
// drops the project's cached permission decisions.
type ProjectDeletionService struct {
	accounts projectServiceAccounts
	data     projectAuthorizationData
	cache    effectivePermissionsInvalidator
}

func NewProjectDeletionService(accounts projectServiceAccounts, data projectAuthorizationData, cache effectivePermissionsInvalidator) *ProjectDeletionService {
	return &ProjectDeletionService{accounts: accounts, data: data, cache: cache}
}

// DeleteProjectData is idempotent and safe to repeat after a partial failure:
// each step removes what is left, and the cache is invalidated only after the
// authorization data is gone, so a retry always ends with the invalidation.
//
// ServiceAccounts go first (Hydra clients are external state, and a failure
// there must leave the RoleBindings in place so the retry still has the
// project's data to work from). The L2 cache is invalidated last; a stale
// entry would keep granting access, so its failure is returned for retry. The
// Node Agent's L1 needs no explicit invalidation: the project's DELETING state
// already masks every decision to deny (ADR-0090) and L1 entries expire on
// their own within seconds.
func (s *ProjectDeletionService) DeleteProjectData(ctx context.Context, projectID string) error {
	if projectID == "" {
		return errors.New("admin: delete project data: project_id must not be empty")
	}
	if err := s.deleteServiceAccounts(ctx, projectID); err != nil {
		return err
	}
	if err := s.data.DeleteAuthorizationData(ctx, projectID); err != nil {
		return fmt.Errorf("admin: delete project %s data: %w", projectID, err)
	}
	if err := s.cache.InvalidateProject(ctx, projectID); err != nil {
		return fmt.Errorf("admin: project %s data deleted but invalidating its cache failed: %w", projectID, err)
	}
	return nil
}

// deleteServiceAccounts lists from the start each round instead of following
// page tokens, because every round deletes what it listed. A concurrent
// deleter winning the race (repo.ErrNotFound) is not a failure.
func (s *ProjectDeletionService) deleteServiceAccounts(ctx context.Context, projectID string) error {
	for {
		accounts, _, err := s.accounts.List(ctx, projectID, projectDeletionPageSize, "")
		if err != nil {
			return fmt.Errorf("admin: delete project %s data: list service accounts: %w", projectID, err)
		}
		if len(accounts) == 0 {
			return nil
		}
		for _, account := range accounts {
			if err := s.accounts.Delete(ctx, account.ID); err != nil && !errors.Is(err, repo.ErrNotFound) {
				return fmt.Errorf("admin: delete project %s data: %w", projectID, err)
			}
		}
	}
}
