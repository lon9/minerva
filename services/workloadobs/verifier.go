package workloadobs

import (
	"context"
	"errors"

	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
)

// ErrWorkloadNotFound means the Application or Function does not exist in the
// Environment. The Connect layer returns NOT_FOUND.
var ErrWorkloadNotFound = errors.New("workloadobs: workload not found")

// WorkloadVerifier confirms a workload exists in an Environment of a Project.
// It answers ErrWorkloadNotFound for a missing one and any other error (an
// outage) as is, so an outage is never mistaken for "not found".
type WorkloadVerifier interface {
	VerifyWorkload(ctx context.Context, projectID, environmentID string, kind workloadobsv1.WorkloadKind, workloadID string) error
}
