// Package permcheck implements the CheckPermission + fail-closed guard
// shared by every tenant-facing RPC across the control plane
// (services/{project,audit} and services/iam/admin).
package permcheck

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// ErrCheckFailed marks a Require refusal that came from the permission check
// itself failing (an unreachable Node Agent or IAM Authz) rather than from a
// decision that the caller lacks the permission. Require fails closed either
// way, but a caller that writes its own audit trail (services/{iam/admin,
// project}'s auditOutcome) must not read an outage as the caller having been
// refused; errors.Is against this sentinel tells the two apart.
var ErrCheckFailed = errors.New("permission check failed")

// Checker is the CheckPermission call of pkg/authz.Client (dialed against
// the local Node Agent, falling back to IAM Authz directly - ADR-0012).
type Checker interface {
	CheckPermission(ctx context.Context, in *iamv1.CheckPermissionRequest, opts ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error)
}

// Option configures optional behaviour of Require.
type Option func(*options)

type options struct {
	deniedAudit    auditlog.Recorder
	deniedMetadata string
}

// WithDeniedAudit makes Require record an outcome=denied audit event under
// projectID when the caller is refused because it lacks the permission
// (audit-log-design.md: a refusal is audited by the handler, ADR-0133). The
// action is the permission key. Nothing is recorded for an allowed call, for
// an authz outage (ErrCheckFailed), for a service that is not enabled, or when
// projectID is not shaped like a real Project ID: a refused caller controls
// projectID, so recording any string would let it write under arbitrary
// scopes. A nil recorder records nothing. Repeats are folded by the audit
// client's denied aggregation, not here.
func WithDeniedAudit(r auditlog.Recorder) Option {
	return func(o *options) { o.deniedAudit = r }
}

// WithDeniedMetadata adds a JSON object to the denial WithDeniedAudit records,
// to say what inside the Project was asked for. The refused caller chooses what
// the request names, so pass only validated, bounded values.
func WithDeniedMetadata(metadata string) Option {
	return func(o *options) { o.deniedMetadata = metadata }
}

// deniedResourceType is the resource_type of a denial recorded by the guard,
// the same value services/project uses for its own denials.
const deniedResourceType = "project"

func recordDenied(ctx context.Context, r auditlog.Recorder, c caller.Caller, projectID, permissionKey, metadata string) {
	if r == nil || !auditlog.ValidProjectID(projectID) {
		return
	}
	actorType := auditcaller.ActorType(c)
	r.Record(ctx, auditlog.Event{
		// ValidProjectID accepts either case; stored ids are lowercase.
		ProjectID: strings.ToLower(projectID),
		ActorType: actorType,
		ActorID:   c.Principal.ID,
		Action:    permissionKey,
		// audit-writer requires resource_type. The guard knows only the
		// Project that refused the caller, not the resource inside it.
		ResourceType: deniedResourceType,
		ResourceID:   strings.ToLower(projectID),
		Outcome:      auditlog.OutcomeDenied,
		Metadata:     auditlog.MetadataWithClientID(metadata, c.ClientID),
	})
}

// Require resolves the caller principal of ctx's RPC from Traefik's ForwardAuth
// response headers (design doc 3章) - never from a request field - and
// denies unless that principal holds permissionKey within projectID. Per
// design doc 6.6, any CheckPermission error, an unreachable Node
// Agent/IAM Authz included, is treated as a deny (fail-closed): its detail
// is logged via logger, never returned to the caller, so an authz backend's
// internal error text can't leak through a tenant-facing RPC. prefix labels
// both the log line and the returned errors' messages (e.g. "admin",
// "project", "audit").
//
// Require has no opinion on an empty projectID: services/audit rejects one
// upfront (CodeInvalidArgument) before calling Require, while services/
// {project,iam/admin} deliberately don't, so an unauthorized caller passing
// a garbage or empty id gets the same CodePermissionDenied as any other
// refusal, never a different code that would confirm whether the id even
// looks like a real one.
func Require(ctx context.Context, logger *slog.Logger, checker Checker, prefix, projectID, permissionKey string, opts ...Option) error {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return err
	}
	return RequireCaller(ctx, logger, checker, c, prefix, projectID, permissionKey, opts...)
}

// RequireCaller is Require for a caller the service has already identified: one
// acting on behalf of another principal (ADR-0156), whose identity the service
// verified from a forwarded token rather than from the call's own headers. It
// never reads the context's headers, so the caller must come from a verified
// source (caller.FromHeaders over caller.SubjectHeaders' output).
func RequireCaller(ctx context.Context, logger *slog.Logger, checker Checker, c caller.Caller, prefix, projectID, permissionKey string, opts ...Option) error {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	principalType := iamv1.PrincipalType_PRINCIPAL_TYPE_USER
	if c.Principal.Type == rbac.PrincipalServiceAccount {
		principalType = iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT
	}
	resp, err := checker.CheckPermission(ctx, &iamv1.CheckPermissionRequest{
		ProjectId:     projectID,
		Principal:     &iamv1.Principal{PrincipalType: principalType, PrincipalId: c.Principal.ID},
		PermissionKey: permissionKey,
	})
	if err != nil {
		// The caller itself went away (navigated off the page, superseded
		// refetch): nobody is left to receive a denial and the authz backend is
		// not at fault, so don't log it as an outage.
		if code, ended := connecterr.RequestEnded(ctx); ended {
			logger.DebugContext(ctx, prefix+": check permission aborted, request context done", "permission", permissionKey, "error", err)
			return connecterr.Cause(code, fmt.Errorf("%s: check permission %s: %w", prefix, permissionKey, ErrCheckFailed))
		}
		logger.ErrorContext(ctx, prefix+": check permission failed, denying", "permission", permissionKey, "error", err)
		return connecterr.Cause(connect.CodePermissionDenied, fmt.Errorf("%s: check permission %s: %w", prefix, permissionKey, ErrCheckFailed))
	}
	if resp.GetAllowed() {
		return nil
	}
	// The caller holds the permission but the project has not enabled the
	// service (ADR-0100): something they can fix, unlike a plain denial.
	if resp.GetDenyReason() == iamv1.DenyReason_DENY_REASON_SERVICE_NOT_ENABLED {
		return connect.Errorf(connect.CodeFailedPrecondition, "%s: service %q is not enabled on project %s; enable it with EnableService first", prefix, resp.GetServiceId(), projectID)
	}
	recordDenied(ctx, o.deniedAudit, c, projectID, permissionKey, o.deniedMetadata)
	return connect.Errorf(connect.CodePermissionDenied, "%s: principal lacks permission %s on project %s", prefix, permissionKey, projectID)
}
