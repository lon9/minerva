package application

import (
	"fmt"
	"io"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/sdk/go/status"
)

// reportReady reports where --wait ended. STOPPED counts as ready: an
// Application without an active Release settles there.
func reportReady(w io.Writer, kind, id string, s *commonv1.ResourceStatus) error {
	if !status.Available(s) && s.GetPhase() != commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED {
		return fmt.Errorf("%s %s did not become ready (%s)", kind, id, status.Summary(s))
	}
	fmt.Fprintf(w, "The %s is ready (%s).\n", kind, status.Summary(s))
	return nil
}
