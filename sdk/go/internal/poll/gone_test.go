package poll_test

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
)

func TestGone(t *testing.T) {
	deleting := &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, Reason: "Deleting"}
	for name, tc := range map[string]struct {
		last    *commonv1.ResourceStatus
		lastErr error
		wantErr bool
	}{
		"not found":         {lastErr: grpcstatus.Error(codes.NotFound, "gone")},
		"deleted":           {last: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_DELETED}},
		"blocked":           {last: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, Reason: "DeletionBlocked"}, wantErr: true},
		"permission denied": {lastErr: grpcstatus.Error(codes.PermissionDenied, "no"), wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			calls := 0
			get := func(context.Context) (*commonv1.ResourceStatus, error) {
				calls++
				if calls == 1 {
					return deleting, nil
				}
				return tc.last, tc.lastErr
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			// Act
			err := poll.Gone(ctx, time.Millisecond, get)

			// Assert
			if (err != nil) != tc.wantErr || calls != 2 {
				t.Errorf("err=%v calls=%d, want error=%v after 2 reads", err, calls, tc.wantErr)
			}
		})
	}
}
