package cmdutil

import (
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/sdk/go/status"
)

// StatusLabel is the STATUS cell of a resource table (ADR-0136): the phase
// as a short word, "Unknown" when the server sent none.
func StatusLabel(s *commonv1.ResourceStatus) string { return status.Label(s.GetPhase()) }

// StatusReason is the REASON cell: "Reason: message", or just the reason.
func StatusReason(s *commonv1.ResourceStatus) string {
	switch {
	case s.GetReason() != "" && s.GetMessage() != "":
		return s.GetReason() + ": " + s.GetMessage()
	case s.GetReason() != "":
		return s.GetReason()
	default:
		return s.GetMessage()
	}
}

// StatusColumns returns the STATUS and REASON columns for a resource whose
// columns are otherwise a fixed list.
func StatusColumns[T any](get func(T) *commonv1.ResourceStatus) []Column[T] {
	return []Column[T]{
		{Header: "STATUS", Value: func(r T) string { return StatusLabel(get(r)) }},
		{Header: "REASON", Value: func(r T) string { return StatusReason(get(r)) }},
	}
}
