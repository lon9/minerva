package project

import (
	"fmt"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/resourcestatus"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

// DeletionStalledAfter is how long past the end of the grace period a Project
// may stay DELETING before its status says an operator has to look at it. The
// cascade normally finishes in minutes; the alert on stuck deletions (OPS-11)
// fires on the same idea.
const DeletionStalledAfter = 6 * time.Hour

// statusNow is the clock the tenant-facing Project status reads; tests replace it.
var statusNow = time.Now

// projectStatus is the common view of a Project's lifecycle (ADR-0136). now is
// the caller's clock; failedTasks is how many deletion tasks FAILED when the
// caller knows (the operator views do), otherwise -1 and only the time since
// the grace period ended decides whether the cascade has stalled.
func projectStatus(p projectrepo.Project, now time.Time, failedTasks int) *commonv1.ResourceStatus {
	switch p.State {
	case projectrepo.StateActive:
		if p.Provisioning {
			return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "Provisioning", "the Project is still being set up")
		}
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "Active", "")
	case projectrepo.StateDeleteRequested:
		message := ""
		if p.DeleteRequestedAt != nil {
			message = fmt.Sprintf("deletion was requested; the Project can be restored until %s", p.DeleteRequestedAt.Add(DeletionGracePeriod).UTC().Format(time.RFC3339))
		}
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "DeleteRequested", message)
	case projectrepo.StateDeleting:
		if failedTasks > 0 {
			return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "AwaitingOperator", fmt.Sprintf("%d cleanup task(s) failed; an operator has to retry or skip them", failedTasks))
		}
		if failedTasks < 0 && p.DeleteRequestedAt != nil && now.After(p.DeleteRequestedAt.Add(DeletionGracePeriod+DeletionStalledAfter)) {
			return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "AwaitingOperator", "the cleanup has not finished; an operator has been alerted")
		}
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "Deleting", "")
	case projectrepo.StateDeleted:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_DELETED, "Deleted", "")
	}
	return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_UNSPECIFIED, "Unknown", "")
}
