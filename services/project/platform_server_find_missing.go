package project

import (
	"context"
	"log/slog"
	"uuid"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// MaxFindMissingIDs is the most project_ids (and, separately, environment_ids)
// one FindMissingResources call accepts (ADR-0082). Callers split larger sets.
const MaxFindMissingIDs = 500

// projectMissingFinder and environmentMissingFinder are the two repositories
// behind FindMissingResources.
type projectMissingFinder interface {
	FindMissingProjectIDs(ctx context.Context, ids []string) ([]string, error)
}

type environmentMissingFinder interface {
	FindMissingEnvironmentIDs(ctx context.Context, ids []string) ([]string, error)
}

type combinedExistenceChecker struct {
	projectMissingFinder
	environmentMissingFinder
}

// NewResourceExistenceChecker combines the Project and Environment
// repositories into the checker WithResourceExistenceChecker takes.
func NewResourceExistenceChecker(p projectMissingFinder, e environmentMissingFinder) resourceExistenceChecker {
	return combinedExistenceChecker{p, e}
}

// FindMissingResources returns which of the given Project and Environment IDs
// no longer exist (ADR-0082's orphan report). Unlike GetProjectState it does
// distinguish "unknown" from "present", which is why the guard is the trusted
// system service and why it returns nothing but the IDs the caller sent.
func (s *PlatformServer) FindMissingResources(ctx context.Context, req *projectv1.FindMissingResourcesRequest) (*projectv1.FindMissingResourcesResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireOperatorOrTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.existence == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "resource existence checks are not enabled")
	}
	projectIDs, err := normalizeIDs("project_ids", req.GetProjectIds())
	if err != nil {
		return nil, err
	}
	environmentIDs, err := normalizeIDs("environment_ids", req.GetEnvironmentIds())
	if err != nil {
		return nil, err
	}
	if len(projectIDs)+len(environmentIDs) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "project_ids or environment_ids is required")
	}
	resp := &projectv1.FindMissingResourcesResponse{}
	if len(projectIDs) > 0 {
		if resp.MissingProjectIds, err = s.existence.FindMissingProjectIDs(ctx, projectIDs); err != nil {
			return nil, findMissingInternalError(err)
		}
	}
	if len(environmentIDs) > 0 {
		if resp.MissingEnvironmentIds, err = s.existence.FindMissingEnvironmentIDs(ctx, environmentIDs); err != nil {
			return nil, findMissingInternalError(err)
		}
	}
	return resp, nil
}

// normalizeIDs validates that ids is within the size limit and that every id
// is a canonical UUID, and returns them with duplicates removed (input order).
func normalizeIDs(field string, ids []string) ([]string, error) {
	if len(ids) > MaxFindMissingIDs {
		return nil, connect.Errorf(connect.CodeInvalidArgument, "%s has %d entries, at most %d are allowed", field, len(ids), MaxFindMissingIDs)
	}
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		parsed, err := uuid.Parse(id)
		if err != nil || parsed.String() != id {
			return nil, connect.Errorf(connect.CodeInvalidArgument, "%s contains an invalid ID", field)
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

func findMissingInternalError(err error) error {
	slog.Error("project: find missing resources", "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}
