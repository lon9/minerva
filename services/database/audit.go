package database

import (
	"context"
	"strconv"
	"strings"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
)

// Audit action names (audit-log-design.md 4.1節): service.resource.verb.
const (
	auditActionCreate    = "database.databases.create"
	auditActionUpdate    = "database.databases.update"
	auditActionDelete    = "database.databases.delete"
	auditActionStop      = "database.databases.stop"
	auditActionStart     = "database.databases.start"
	auditActionForceStop = "database.databases.forceStop"
	auditActionRestore   = "database.databases.restore"
	auditActionBackup    = "database.backups.create"

	auditActionCredentialsRead   = "database.credentials.read"
	auditActionCredentialsRotate = "database.credentials.rotate"

	auditResourceDatabase = "database"
)

// maxAuditFieldBytes bounds caller-controlled strings copied into an event's metadata: the writer
// refuses an event whose metadata exceeds 16 KiB and never resends it, so an unbounded display
// name would silently lose its event.
const maxAuditFieldBytes = 256

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithAuditRecorder makes the Server record successful write operations. Without it, or with a
// nil recorder, nothing is recorded. Recording never changes an RPC's result:
// auditlog.Recorder.Record neither blocks nor fails.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = r
		}
	}
}

// recordEvent records one successful operation, attributed to the caller in req's ForwardAuth
// headers and scoped to projectID. A request with no identifiable caller is not recorded: it was
// rejected before reaching the operation, and an event needs an actor.
func recordEvent(ctx context.Context, rec auditlog.Recorder, projectID, action, resourceID, metadata string) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return
	}
	actorType := auditcaller.ActorType(c)
	rec.Record(ctx, auditlog.Event{
		ProjectID:    projectID,
		ActorType:    actorType,
		ActorID:      c.Principal.ID,
		Action:       action,
		ResourceType: auditResourceDatabase,
		ResourceID:   resourceID,
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     auditlog.MetadataWithClientID(metadata, c.ClientID),
	})
}

// databaseEventMetadata describes a Database's settings after a create or update.
// deletion_protection is recorded because turning it off is the change worth finding later.
func databaseEventMetadata(environmentID string, db *paasv1beta1.Database, extra ...string) string {
	return eventMetadata(append([]string{
		"environment_id", environmentID,
		"display_name", db.Spec.DisplayName,
		"plan", planName(db.Spec.Plan),
		"version", db.Spec.Version,
		"storage_gb", strconv.Itoa(int(db.Spec.StorageGB)),
		"high_availability", strconv.FormatBool(db.Spec.HighAvailability),
		"extensions", strings.Join(extensionNames(db.Spec.Extensions), ","),
		"deletion_protection", strconv.FormatBool(db.Spec.DeletionProtection),
	}, extra...)...)
}

// eventMetadata renders key/value pairs as a JSON object, dropping empty values and truncating
// the rest to maxAuditFieldBytes.
func eventMetadata(pairs ...string) string {
	return auditlog.MetadataJSON(maxAuditFieldBytes, pairs...)
}
