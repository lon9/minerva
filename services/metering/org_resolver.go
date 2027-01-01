package metering

import (
	"context"
	"fmt"
	"maps"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// maxProjectsPerLookup is the most project_ids one GetProjectOrganizations call
// accepts (services/project.MaxFindMissingIDs).
const maxProjectsPerLookup = 500

// ProjectOrganizationResolver resolves Projects to Organizations through the
// Project Service's platform API.
type ProjectOrganizationResolver struct {
	rpc projectv1.ProjectPlatformAdminServiceClient
}

// NewProjectOrganizationResolver wires a ProjectOrganizationResolver.
func NewProjectOrganizationResolver(rpc projectv1.ProjectPlatformAdminServiceClient) *ProjectOrganizationResolver {
	return &ProjectOrganizationResolver{rpc: rpc}
}

var _ OrganizationResolver = (*ProjectOrganizationResolver)(nil)

// Resolve looks projectIDs up in batches of the server's limit. It fails as a
// whole if any batch fails, so a caller never mistakes a partial answer for
// "these Projects have no Organization".
func (r *ProjectOrganizationResolver) Resolve(ctx context.Context, projectIDs []string) (map[string]string, error) {
	out := make(map[string]string, len(projectIDs))
	for start := 0; start < len(projectIDs); start += maxProjectsPerLookup {
		end := min(start+maxProjectsPerLookup, len(projectIDs))
		resp, err := r.rpc.GetProjectOrganizations(ctx, &projectv1.GetProjectOrganizationsRequest{
			ProjectIds: projectIDs[start:end],
		})
		if err != nil {
			return nil, fmt.Errorf("metering: get project organizations: %w", err)
		}
		maps.Copy(out, resp.OrganizationIds)
	}
	return out, nil
}
