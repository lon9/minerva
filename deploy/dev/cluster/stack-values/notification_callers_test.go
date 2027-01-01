package stackvalues

import (
	"slices"
	"strings"
	"testing"
)

// notification-worker's NetworkPolicy admits only callerNamespaces on its ingest port. A sender
// whose namespace is missing drops nothing loudly: its events just time out and retry.
func TestEveryInClusterNotificationSenderIsAdmittedByNotificationWorker(t *testing.T) {
	_, worker := execRelease(t, "notification-worker")
	list, _ := lookupAny(worker, "networkPolicy.callerNamespaces").([]any)
	var admitted []string
	for _, ns := range list {
		admitted = append(admitted, ns.(string))
	}

	var senders int
	for _, r := range loadReleases(t) {
		_, v := execRelease(t, r.name)
		if !strings.HasPrefix(lookup(v, "notification.workerAddr"), "notification-worker.notification.svc") {
			continue
		}
		senders++
		if !slices.Contains(admitted, r.namespace) {
			t.Errorf("%s sends notifications from namespace %q, which is not in notification-worker's callerNamespaces %v",
				r.name, r.namespace, admitted)
		}
	}
	if senders == 0 {
		t.Fatal("no release sends notifications; the check would pass on anything")
	}
}
