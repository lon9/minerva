package secret

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
)

// Audit action names (design doc 8): service.resource.verb. No event carries a
// value or anything derived from one.
const (
	auditSecretCreate  = "secret.secrets.create"
	auditSecretUpdate  = "secret.secrets.update"
	auditSecretDelete  = "secret.secrets.delete"
	auditSecretRestore = "secret.secrets.restore"
	auditVersionAdd    = "secret.versions.create"
	auditVersionEnable = "secret.versions.enable"
	auditVersionOff    = "secret.versions.disable"
	auditVersionDrop   = "secret.versions.destroy"
	auditVersionAccess = "secret.versions.access"

	auditResourceSecret = "secret"
)

// record writes one successful operation, attributed to the caller in req's
// ForwardAuth headers. A request with no identifiable caller is not recorded.
func (s *Server) record(ctx context.Context, projectID, action, secretID string, metadata map[string]string) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return
	}
	s.recordAs(ctx, c, projectID, action, secretID, metadata)
}

// recordAs is record attributed to c, the principal a service read on behalf of.
func (s *Server) recordAs(ctx context.Context, c caller.Caller, projectID, action, secretID string, metadata map[string]string) {
	s.audit.Record(ctx, auditlog.Event{
		ProjectID:    projectID,
		ActorType:    auditcaller.ActorType(c),
		ActorID:      c.Principal.ID,
		Action:       action,
		ResourceType: auditResourceSecret,
		ResourceID:   secretID,
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     auditlog.MetadataWithClientID(metadataJSON(metadata), c.ClientID),
	})
}

// metadataJSON renders metadata, dropping empty values. Every value passed in is
// validated and short: a name, a version number or field names.
func metadataJSON(metadata map[string]string) string {
	fields := map[string]string{}
	for k, v := range metadata {
		if v != "" {
			fields[k] = v
		}
	}
	if len(fields) == 0 {
		return ""
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return ""
	}
	return string(b)
}

func versionString(v int32) string {
	if v == 0 {
		return ""
	}
	return strconv.Itoa(int(v))
}
