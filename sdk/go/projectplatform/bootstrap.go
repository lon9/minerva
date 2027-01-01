package projectplatform

import (
	"context"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// EnableCoreServicesForInternalProject re-runs CreateProject's
// CoreServiceEnabler grants (e.g. notification-worker's
// "iam.security.reviewer" self-grant) against the fixed-ID internal Project
// (ADR-0025 Decision 1, ADR-0057), which never goes through CreateProject
// itself. Takes no parameters by design (ADR-0022 Decision 4's shape): the
// target Project is fixed server-side, never caller-supplied. Idempotent -
// safe to call more than once, e.g. after a new CoreServiceEnabler is wired
// up.
func (c *Client) EnableCoreServicesForInternalProject(ctx context.Context) (*projectv1.EnableCoreServicesForInternalProjectResponse, error) {
	return c.admin.EnableCoreServicesForInternalProject(ctx, &projectv1.EnableCoreServicesForInternalProjectRequest{})
}
