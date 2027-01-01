package storage

import (
	"context"
	"encoding/json"

	"github.com/lon9/minerva/pkg/platformevents"
)

// Notification event_types Storage Service publishes
// (docs/design/storage-service-design.md 6.1節). Named service.verb ("storage" is
// implied by source_service), mirroring services/project/notification.go.
// The soft-delete lifecycle is notified because a teammate can still undo it
// within the grace period, and so is a provisioning failure, which needs a
// person's attention. Creation and credential issuance stay audit-only: the
// Web Console picks up a Ready bucket by polling (ADR-0102).
const (
	notificationEventTypeBucketDeleteRequested = "bucket.delete_requested"
	notificationEventTypeBucketRestored        = "bucket.restored"
	notificationEventTypeBucketFailed          = "bucket.failed"
)

// maxNotificationNameBytes bounds the bucket name copied into an event's
// payload: an unbounded name could push the event over platformevents'
// per-event size limit, which the client drops rather than resends.
const maxNotificationNameBytes = 256

// WithNotificationRecorder makes the Server publish bucket soft-delete and
// restore events to Notification Service. Without it, or with a nil recorder,
// nothing is published. Recording never changes an RPC's result:
// platformevents.Recorder.Record neither blocks nor fails.
func WithNotificationRecorder(r platformevents.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.notifications = r
		}
	}
}

// bucketNotificationPayload carries bucket_name, the key the Web Console
// matches to refetch the bucket list (ADR-0102). reason is optional.
func bucketNotificationPayload(name, reason string) string {
	b, err := json.Marshal(struct {
		BucketName string `json:"bucket_name"`
		Reason     string `json:"reason,omitempty"`
	}{BucketName: truncateUTF8(name, maxNotificationNameBytes), Reason: reason})
	if err != nil {
		return ""
	}
	return string(b)
}

func (s *Server) recordBucketNotification(ctx context.Context, eventType string, severity platformevents.Severity, projectID, bucketName string) {
	s.notifications.Record(ctx, platformevents.Event{
		EventType: eventType,
		Scope:     platformevents.ScopeProject,
		Severity:  severity,
		ProjectID: projectID,
		Payload:   bucketNotificationPayload(bucketName, ""),
	})
}
