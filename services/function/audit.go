package function

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
)

// Audit action names (audit-log-design.md 4.1節): service.resource.verb.
const (
	auditActionFunctionCreate  = "function.functions.create"
	auditActionFunctionUpdate  = "function.functions.update"
	auditActionFunctionDelete  = "function.functions.delete"
	auditActionFunctionDeploy  = "function.functions.deploy"
	auditActionVersionCreate   = "function.versions.create"
	auditActionVersionActivate = "function.versions.activate"
	auditActionFunctionInvoke  = "function.functions.invoke"

	auditResourceFunction        = "function"
	auditResourceFunctionVersion = "function_version"
)

// maxAuditFieldBytes bounds caller-controlled strings copied into an event's
// metadata: the writer refuses an event whose metadata exceeds 16 KiB and never
// resends it, so an unbounded display name would silently lose its event.
const maxAuditFieldBytes = 256

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithAuditRecorder makes the Server record successful write operations.
// Without it, or with a nil recorder, nothing is recorded. Recording never
// changes an RPC's result: auditlog.Recorder.Record neither blocks nor fails.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = r
		}
	}
}

// WithInvoker turns InvokeFunction on. Without it the RPC answers
// FAILED_PRECONDITION.
func WithInvoker(i Invoker) ServerOption {
	return func(s *Server) { s.invoke = i }
}

// recordEvent records one successful operation, attributed to the caller in
// req's ForwardAuth headers and scoped to projectID. A request with no
// identifiable caller is not recorded: it was rejected before reaching the
// operation, and an event needs an actor.
func (s *Server) recordEvent(ctx context.Context, projectID, action, resourceType, resourceID, metadata string) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return
	}
	actorType := auditcaller.ActorType(c)
	s.audit.Record(ctx, auditlog.Event{
		ProjectID:    projectID,
		ActorType:    actorType,
		ActorID:      c.Principal.ID,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     auditlog.MetadataWithClientID(metadata, c.ClientID),
	})
}

// functionEventMetadata describes a created or updated Function. invocation_auth
// is recorded because who may call the public endpoint is the setting whose
// change matters most (ADR-0111).
func functionEventMetadata(environmentID string, fn *paasv1beta1.Function) string {
	return eventMetadata(
		"environment_id", environmentID,
		"display_name", fn.Spec.DisplayName,
		"invocation_auth", string(fn.Spec.Invocation.Auth),
	)
}

// eventMetadata renders key/value pairs as a JSON object, dropping empty values
// and truncating the rest to maxAuditFieldBytes.
// sourceAuditFields describes the source of a DeployFunction without copying
// it: the type, and for inline files their number, total size and one digest
// over every path and content in path order (ADR-0114). The text itself may hold
// anything the author typed, so it never reaches the audit log.
func sourceAuditFields(src *buildv1.BuildSource) []string {
	switch v := src.GetSource().(type) {
	case *buildv1.BuildSource_Git:
		return []string{"source_type", string(paasv1beta1.BuildSourceGit)}
	case *buildv1.BuildSource_ExistingImage:
		return []string{"source_type", string(paasv1beta1.BuildSourceImage)}
	case *buildv1.BuildSource_TarballObjectRef:
		return []string{"source_type", string(paasv1beta1.BuildSourceTarball)}
	case *buildv1.BuildSource_Inline:
		files := slices.Clone(v.Inline.GetFiles())
		slices.SortFunc(files, func(a, b *buildv1.InlineFile) int { return strings.Compare(a.GetPath(), b.GetPath()) })
		tree := sha256.New()
		size := 0
		for _, f := range files {
			content := sha256.Sum256([]byte(f.GetContent()))
			fmt.Fprintf(tree, "%s\x00%s\n", f.GetPath(), hex.EncodeToString(content[:]))
			size += len(f.GetContent())
		}
		return []string{
			"source_type", string(paasv1beta1.BuildSourceInline),
			"source_files", strconv.Itoa(len(files)),
			"source_bytes", strconv.Itoa(size),
			"source_sha256", hex.EncodeToString(tree.Sum(nil)),
		}
	}
	return nil
}

func eventMetadata(pairs ...string) string {
	return auditlog.MetadataJSON(maxAuditFieldBytes, pairs...)
}
