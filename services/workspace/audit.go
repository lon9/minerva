package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/idfmt"
)

// Audit action names (audit-log-design.md 4.1): service.resource.verb.
const (
	auditActionCreate    = "workspace.workspaces.create"
	auditActionDelete    = "workspace.workspaces.delete"
	auditActionExec      = "workspace.commands.exec"
	auditActionFileWrite = "workspace.files.write"
	auditActionFileRead  = "workspace.files.read"

	auditResource = "workspace"
)

const (
	// maxAuditFieldBytes bounds caller-controlled strings copied into an event's metadata.
	maxAuditFieldBytes = 256
	// maxAuditCommandBytes bounds the recorded command line (workspace-design.md ch.7). Encoded
	// once more inside the metadata object it stays well under the writer's 16 KiB.
	maxAuditCommandBytes = 4 << 10
)

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithAuditRecorder makes the Server record what it did. Without it, or with a nil recorder,
// nothing is recorded. Recording never changes an RPC's result.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = r
		}
	}
}

// record records one operation by the caller in req's ForwardAuth headers.
func (s *Server) record(ctx context.Context, projectID, action, resourceID string, outcome auditlog.Outcome, metadata string) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return
	}
	s.audit.Record(ctx, auditlog.Event{
		ProjectID:    projectID,
		ActorType:    auditcaller.ActorType(c),
		ActorID:      c.Principal.ID,
		Action:       action,
		ResourceType: auditResource,
		ResourceID:   resourceID,
		Outcome:      outcome,
		Metadata:     auditlog.MetadataWithClientID(metadata, c.ClientID),
	})
}

// sent reports whether an operation that ended with err may have reached the workspace: the
// refusals made before exec did not.
func sent(err error) bool {
	return !errors.Is(err, ErrInvalidArgument) && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrNotReady)
}

// execMetadata records the command line, never the output.
func execMetadata(environmentID string, command []string, res ExecResult, extra ...string) string {
	encoded, err := json.Marshal(command)
	if err != nil {
		encoded = nil
	}
	fields := []string{"environment_id", environmentID, "command", idfmt.TruncateUTF8(string(encoded), maxAuditCommandBytes)}
	if len(encoded) > maxAuditCommandBytes {
		fields = append(fields, "command_truncated", "true")
	}
	fields = append(fields, extra...)
	if res.ExitCode != nil {
		fields = append(fields, "exit_code", strconv.Itoa(*res.ExitCode))
	}
	if res.TimedOut {
		fields = append(fields, "timed_out", "true")
	}
	return metadataJSON(maxAuditCommandBytes, fields...)
}

// eventMetadata renders key/value pairs as a JSON object, dropping empty values and truncating
// the rest to maxAuditFieldBytes.
func eventMetadata(pairs ...string) string { return metadataJSON(maxAuditFieldBytes, pairs...) }

func metadataJSON(maxValue int, pairs ...string) string {
	return auditlog.MetadataJSON(maxValue, pairs...)
}
