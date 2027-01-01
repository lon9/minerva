package cmdutil

import (
	"fmt"
	"slices"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/sdk/go/status"
)

// CheckReady reports where --wait ended: nil when the resource is available or
// stays in progress for one of parked, the reasons that wait for the user's own
// next step.
func CheckReady(kind, name string, s *commonv1.ResourceStatus, parked ...string) error {
	if status.Available(s) || slices.Contains(parked, s.GetReason()) && s.GetPhase() == commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS {
		return nil
	}
	return fmt.Errorf("%s %s did not become ready (%s)", kind, name, status.Summary(s))
}
