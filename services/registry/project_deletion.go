package registry

import (
	"context"
	"errors"
	"fmt"
)

// ProjectPurger deletes every repository of a project (ADR-0075 Decision 3,
// design 7章). It uses the same ZotClient path as DeleteRepository, so the
// delete token is signed by registry-admin itself; the caller (Project
// Service's cascade) is a trusted system service that was already authorized by
// OnProjectDeleted's guard.
type ProjectPurger struct{ zot zotOps }

// NewProjectPurger wires a ProjectPurger to zot (*ZotClient).
func NewProjectPurger(zot zotOps) *ProjectPurger { return &ProjectPurger{zot: zot} }

// PurgeProject deletes every tag of every repository under projectID and
// returns how many repositories still hold tags afterwards. It is idempotent:
// repositories zot keeps listed with no tags (empty shells) count as gone, and
// the blobs they referenced are reclaimed by zot's own garbage collector, which
// this call does not wait for. No grace period applies: images can be rebuilt
// from source and the Project-side grace period already elapsed (ADR-0074).
func (p *ProjectPurger) PurgeProject(ctx context.Context, projectID string) (int, error) {
	if !projectIDPattern.MatchString(projectID) {
		return 0, fmt.Errorf("%w: project id must be a lowercase uuid", ErrInvalidName)
	}
	repos, err := p.zot.ListRepositories(ctx, projectID)
	if err != nil {
		return 0, fmt.Errorf("registry: purge project: list repositories: %w", err)
	}
	for _, repo := range repos {
		if _, err := p.zot.DeleteRepository(ctx, projectID, repo); err != nil && !errors.Is(err, ErrRepositoryNotFound) {
			return 0, fmt.Errorf("registry: purge project: delete %s: %w", repo, err)
		}
	}
	return p.countRepositoriesWithTags(ctx, projectID)
}

func (p *ProjectPurger) countRepositoriesWithTags(ctx context.Context, projectID string) (int, error) {
	repos, err := p.zot.ListRepositories(ctx, projectID)
	if err != nil {
		return 0, fmt.Errorf("registry: purge project: recount: %w", err)
	}
	remaining := 0
	for _, repo := range repos {
		tags, err := p.zot.ListTags(ctx, projectID, repo)
		switch {
		case errors.Is(err, ErrRepositoryNotFound):
		case err != nil:
			return 0, fmt.Errorf("registry: purge project: recount %s: %w", repo, err)
		case len(tags) > 0:
			remaining++
		}
	}
	return remaining, nil
}
