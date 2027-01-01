package poll

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	resourcestatus "github.com/lon9/minerva/sdk/go/status"
)

// Gone waits for a deletion: it reads until get answers NOT_FOUND or a DELETED
// status, and fails when the deletion is blocked on a person. Any other read
// failure, PERMISSION_DENIED included, is returned as it is.
func Gone(ctx context.Context, interval time.Duration, get func(context.Context) (*commonv1.ResourceStatus, error)) error {
	last, err := Until(ctx, interval,
		func(ctx context.Context) (*commonv1.ResourceStatus, error) {
			s, err := get(ctx)
			if grpcstatus.Code(err) == codes.NotFound {
				return &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_DELETED}, nil
			}
			return s, err
		},
		func(s *commonv1.ResourceStatus) bool {
			return s.GetPhase() == commonv1.ResourcePhase_RESOURCE_PHASE_DELETED || resourcestatus.Blocked(s)
		})
	if err != nil {
		return err
	}
	if resourcestatus.Blocked(last) {
		return fmt.Errorf("the deletion is blocked (%s)", resourcestatus.Summary(last))
	}
	return nil
}
