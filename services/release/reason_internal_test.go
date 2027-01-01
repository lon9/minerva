package release

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/connecterr"
)

func TestConnectError_StateRefusalsCarryStateConflictReason(t *testing.T) {
	for name, err := range stateConflictErrors() {
		t.Run(name, func(t *testing.T) {
			got := (&Server{}).connectError(context.Background(), fmt.Errorf("wrapped: %w", err))
			require.Equal(t, connecterr.ReasonStateConflict, connecterr.ReasonOf(got))
		})
	}
}

func stateConflictErrors() map[string]error {
	return map[string]error{
		"build not succeeded": ErrBuildNotSucceeded, "not promotable": ErrReleaseNotPromotable,
		"not rollbackable": ErrReleaseNotRollbackable, "rollout in progress": ErrRolloutInProgress,
	}
}
