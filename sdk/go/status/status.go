// Package status holds the one terminal-state rule for every resource
// (ADR-0136): clients decide "done, failed, or still moving" from the common
// ResourceStatus and never from a per-resource enum.
package status

import (
	"fmt"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

// Settled reports whether the resource has stopped moving on its own:
// AVAILABLE, FAILED, STOPPED or DELETED. A nil or unspecified status is not
// settled, so a server that forgot to set it makes a waiter time out rather
// than succeed.
func Settled(s *commonv1.ResourceStatus) bool {
	switch s.GetPhase() {
	case commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE,
		commonv1.ResourcePhase_RESOURCE_PHASE_FAILED,
		commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED,
		commonv1.ResourcePhase_RESOURCE_PHASE_DELETED:
		return true
	default:
		return false
	}
}

// blockedReasons are the in-progress reasons that nothing but the user's own
// change (another image, port or limit) moves forward, so a waiter stops
// instead of running to its deadline.
var blockedReasons = map[string]bool{
	"NonRootRequired":      true,
	"ImagePullFailed":      true,
	"ReadinessProbeFailed": true,
	"OutOfMemory":          true,
	"CrashLoop":            true,
}

// blockedDeletionReasons are the same for a deletion: the user removes what
// refuses it (deletion protection), or an operator retries the cleanup.
var blockedDeletionReasons = map[string]bool{
	"DeletionBlocked":  true,
	"AwaitingOperator": true,
}

// Blocked reports whether the resource is still moving (IN_PROGRESS or
// DELETING) but only a person's action finishes it. Waiters treat it as a
// failure and show the reason.
func Blocked(s *commonv1.ResourceStatus) bool {
	switch s.GetPhase() {
	case commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS:
		return blockedReasons[s.GetReason()]
	case commonv1.ResourcePhase_RESOURCE_PHASE_DELETING:
		return blockedDeletionReasons[s.GetReason()]
	default:
		return false
	}
}

// Failed reports whether the resource needs the user's attention.
func Failed(s *commonv1.ResourceStatus) bool {
	return s.GetPhase() == commonv1.ResourcePhase_RESOURCE_PHASE_FAILED
}

// Available reports whether the resource is usable or finished successfully.
func Available(s *commonv1.ResourceStatus) bool {
	return s.GetPhase() == commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE
}

// Label is the short human-readable name of a phase (Console and CLI tables).
func Label(p commonv1.ResourcePhase) string {
	switch p {
	case commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS:
		return "In progress"
	case commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE:
		return "Available"
	case commonv1.ResourcePhase_RESOURCE_PHASE_FAILED:
		return "Failed"
	case commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED:
		return "Stopped"
	case commonv1.ResourcePhase_RESOURCE_PHASE_DELETING:
		return "Deleting"
	case commonv1.ResourcePhase_RESOURCE_PHASE_DELETED:
		return "Deleted"
	default:
		return "Unknown"
	}
}

// Summary renders "Failed: ProgressDeadlineExceeded - message" for a log line
// or an error; the reason and message are omitted when empty.
func Summary(s *commonv1.ResourceStatus) string {
	out := Label(s.GetPhase())
	if s.GetReason() != "" {
		out += ": " + s.GetReason()
	}
	if s.GetMessage() != "" {
		out += fmt.Sprintf(" - %s", s.GetMessage())
	}
	return out
}
