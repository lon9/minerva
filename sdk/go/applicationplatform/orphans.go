package applicationplatform

import (
	"context"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// ListOrphanedResources runs Application Service's orphan check and returns
// the CRDs whose Project or Environment no longer exists (or is deleted) in
// Project Service, with complete per-kind totals (ADR-0082 Decision 4). The
// check runs fresh on every call across every workload cluster, so it can take
// a while. The list is capped server-side; Truncated says when it was, and the
// totals stay complete. A failed check is an error, never an empty list. It
// only reports: nothing is deleted.
func (c *Client) ListOrphanedResources(ctx context.Context) (*applicationv1.ListOrphanedResourcesResponse, error) {
	return c.admin.ListOrphanedResources(ctx, &applicationv1.ListOrphanedResourcesRequest{})
}
