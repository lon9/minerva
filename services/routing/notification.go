package routing

import (
	"context"
	"encoding/json"

	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/platformevents"
)

// Notification event_types Routing Service publishes (routing-service-design.md
// 運用). Named service.verb ("routing" is implied by source_service), like
// services/storage/notification.go. Only transitions the Project's admins can
// act on are notified.
const (
	notificationEventTypeDNSMisconfigured = "custom_domain.dns_misconfigured"
	notificationEventTypeForceReleased    = "custom_domain.force_released"
	notificationEventTypeFailed           = "custom_domain.failed"

	notificationEventTypeCertificateExpiring = "custom_domain.certificate_expiring"
)

// maxNotificationHostnameBytes bounds the hostname copied into an event's
// payload: an oversized event is dropped by platformevents, not resent.
const maxNotificationHostnameBytes = 256

// notifier publishes domain events. The zero value publishes nothing, and
// publishing never changes an operation's result: platformevents.Recorder.Record
// neither blocks nor fails.
type notifier struct{ rec platformevents.Recorder }

func (n notifier) domainEvent(ctx context.Context, eventType, projectID, domainID, hostname string) {
	if n.rec == nil {
		return
	}
	payload, err := json.Marshal(struct {
		DomainID string `json:"custom_domain_id"`
		Hostname string `json:"hostname"`
	}{DomainID: domainID, Hostname: idfmt.TruncateUTF8(hostname, maxNotificationHostnameBytes)})
	if err != nil {
		return
	}
	n.rec.Record(ctx, platformevents.Event{
		EventType: eventType,
		Scope:     platformevents.ScopeProject,
		Severity:  platformevents.SeverityWarning,
		ProjectID: projectID,
		Payload:   string(payload),
	})
}

// WithPlatformNotifications makes the PlatformServer tell the owning Project
// when its custom domain is force-released. A nil recorder is a no-op.
func WithPlatformNotifications(r platformevents.Recorder) PlatformOption {
	return func(s *PlatformServer) {
		if r != nil {
			s.notify = notifier{rec: r}
		}
	}
}
