package audit

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/pkg/connecterr"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// GetRetentionPolicy returns the project's policy, or the defaults (90d, archive
// off) when none was ever stored (audit-log-design.md 4.2節).
func (s *QueryServer) GetRetentionPolicy(ctx context.Context, req *auditv1.GetRetentionPolicyRequest) (*auditv1.RetentionPolicy, error) {
	projectID := req.GetProjectId()
	if err := s.requirePermission(ctx, projectID, PermissionRetentionPolicyRead); err != nil {
		return nil, err
	}
	policy, err := s.deps.Policies.Get(ctx, projectID)
	if err != nil {
		return nil, s.storeError(ctx, "get retention policy", err)
	}
	return policyToProto(policy), nil
}

// UpdateRetentionPolicy replaces the project's policy. The class only applies to
// events written afterwards: existing rows keep the class they were written
// with, so this never reads or rewrites the event store (4.2節).
//
// The internal Project can reach this too (audit-log-design.md 3.4節, 追記
// 2026-09-22), but cmd/audit-writer's ingest.go pins its events to 365d
// unconditionally regardless of what is stored here, so a stored change never
// actually takes effect for it.
//
// Every outcome that is not a caller's own mistake is recorded as an audit event
// (recordRetentionUpdate), so a policy change shows in the tenant's own trail.
func (s *QueryServer) UpdateRetentionPolicy(ctx context.Context, req *auditv1.UpdateRetentionPolicyRequest) (*auditv1.RetentionPolicy, error) {
	var change retentionChange
	resp, err := s.updateRetentionPolicy(ctx, req, &change)
	s.recordRetentionUpdate(ctx, req.GetProjectId(), change, err)
	return resp, err
}

func (s *QueryServer) updateRetentionPolicy(ctx context.Context, req *auditv1.UpdateRetentionPolicyRequest, change *retentionChange) (*auditv1.RetentionPolicy, error) {
	msg := req
	projectID := msg.GetProjectId()
	if err := s.requirePermissionUnaudited(ctx, projectID, PermissionRetentionPolicyUpdate); err != nil {
		return nil, err
	}
	// Validated only after authorizing, so a caller without access learns
	// nothing about the input rules.
	resource := msg.GetResource()
	if resource == nil {
		resource = &auditv1.RetentionPolicy{}
	}
	paths, err := fieldmask.Resolve(resource, msg.GetUpdateMask())
	if err != nil {
		return nil, connecterr.Cause(connect.CodeInvalidArgument, fmt.Errorf("audit: %w", err))
	}
	current, err := s.deps.Policies.Get(ctx, projectID)
	if err != nil {
		return nil, s.storeError(ctx, "get retention policy", err)
	}
	change.old = &current
	if err := etag.Check(policyETag(current), resource.GetEtag()); err != nil {
		return nil, connecterr.Cause(etagCode(err), fmt.Errorf("audit: %w", err))
	}
	// A field the mask does not name keeps its stored value.
	class, enabled, bucket := current.RetentionClass, current.ArchiveEnabled, current.ArchiveBucket
	for _, path := range paths {
		switch path {
		case "retention_class":
			if class = retentionClassName(resource.GetRetentionClass()); class == "" {
				return nil, connect.NewError(connect.CodeInvalidArgument, "audit: retention_class must be one of 30d, 90d, 365d")
			}
		case "archive_enabled":
			enabled = resource.GetArchiveEnabled()
		case "archive_bucket":
			bucket = resource.GetArchiveBucket()
		default:
			return nil, connect.Errorf(connect.CodeInvalidArgument, "audit: only retention_class, archive_enabled and archive_bucket can be updated, got %q", path)
		}
	}
	// Turning archiving off makes un-exported events disappear once their class
	// expires (4.3節), so that one transition must be confirmed explicitly.
	// The read above and the write below are not one transaction; the check
	// guards against an accidental click, not against concurrent admins.
	disabling := current.ArchiveEnabled && !enabled
	if disabling && msg.GetConfirmArchiveDisable() != projectID {
		return nil, connect.NewError(connect.CodeInvalidArgument,
			"audit: disabling archive requires confirm_archive_disable set to the project_id")
	}
	// A disable keeps the stored bucket whatever was sent: the bucket is not
	// what the caller is changing then.
	if disabling {
		bucket = current.ArchiveBucket
	}
	change.requested = auditrepo.RetentionPolicy{
		ProjectID:      projectID,
		RetentionClass: class,
		ArchiveEnabled: enabled,
		ArchiveBucket:  bucket,
	}
	change.requestedKnown = true
	change.archiveDisableAck = msg.GetConfirmArchiveDisable() != "" && msg.GetConfirmArchiveDisable() == projectID
	warnings, err := s.checkArchiveBucket(ctx, current, enabled, projectID, bucket)
	if err != nil {
		return nil, err
	}
	saved, err := s.deps.Policies.Upsert(ctx, auditrepo.RetentionPolicy{
		ProjectID:      projectID,
		RetentionClass: class,
		ArchiveEnabled: enabled,
		ArchiveBucket:  bucket,
	}, current)
	if errors.Is(err, etag.ErrMismatch) {
		return nil, connecterr.Cause(connect.CodeAborted, fmt.Errorf("audit: %w", err))
	}
	if errors.Is(err, auditrepo.ErrArchiveBucketLocked) {
		// Lost a race with another admin enabling archive (4.5節).
		return nil, connect.NewError(connect.CodeFailedPrecondition, errBucketLocked.Error()).WithCause(errBucketLocked)
	}
	if errors.Is(err, auditrepo.ErrArchiveBucketRequired) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "audit: archive_bucket is required when archive_enabled is true")
	}
	if err != nil {
		return nil, s.storeError(ctx, "update retention policy", err)
	}
	// The policy decides when events are deleted, so a change is traced to its
	// caller. requirePermission already resolved the caller, so this cannot fail.
	actor, _ := caller.FromHeaders(caller.RequestHeaders(ctx))
	s.deps.Logger.InfoContext(ctx, "audit: retention policy updated",
		"project_id", projectID,
		"actor_id", actor.Principal.ID,
		"old_retention_class", current.RetentionClass,
		"new_retention_class", saved.RetentionClass,
		"old_archive_enabled", current.ArchiveEnabled,
		"new_archive_enabled", saved.ArchiveEnabled,
		"old_archive_bucket", current.ArchiveBucket,
		"new_archive_bucket", saved.ArchiveBucket,
	)
	out := policyToProto(saved)
	out.Warnings = warnings
	return out, nil
}

const warnBucketUnversioned = "audit: the archive bucket does not have versioning enabled, so an overwritten or deleted archive object cannot be recovered; enable versioning on the bucket"

var errBucketLocked = errors.New("audit: archive_bucket cannot change while archive is enabled; disable archive first")

// checkArchiveBucket enforces the archive_bucket rules of 4.5節 for a change
// from current to (enabled, bucket). Storage is asked only when archive turns
// on, so a Storage outage never blocks unrelated edits of an enabled policy.
func (s *QueryServer) checkArchiveBucket(ctx context.Context, current auditrepo.RetentionPolicy, enabled bool, projectID, bucket string) ([]string, error) {
	if enabled && bucket == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "audit: archive_bucket is required when archive_enabled is true")
	}
	if current.ArchiveEnabled && bucket != current.ArchiveBucket {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errBucketLocked.Error()).WithCause(errBucketLocked)
	}
	if !enabled || current.ArchiveEnabled {
		return nil, nil
	}
	if s.deps.Buckets == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "audit: archiving is not available: no storage verifier is configured")
	}
	status, err := s.deps.Buckets.VerifyBucket(ctx, projectID, bucket)
	switch {
	case err == nil:
		if status.VersioningEnabled {
			return nil, nil
		}
		s.deps.Logger.WarnContext(ctx, "audit: archive bucket is not versioned", "project_id", projectID, "bucket", bucket)
		return []string{warnBucketUnversioned}, nil
	case errors.Is(err, ErrStorageNotEnabled):
		return nil, connect.NewError(connect.CodeFailedPrecondition, "audit: archiving needs the storage service: enable it for the project first")
	case errors.Is(err, ErrArchiveBucketNotFound):
		return nil, connect.NewError(connect.CodeFailedPrecondition, "audit: archive_bucket does not exist in this project; create the bucket first")
	}
	s.deps.Logger.ErrorContext(ctx, "audit: verify archive bucket", "project_id", projectID, "bucket", bucket, "error", err)
	return nil, connect.NewError(connect.CodeUnavailable, "audit: could not verify the archive bucket; try again later")
}

// policyETag covers what UpdateRetentionPolicy can change, so a project with no
// stored policy has the etag of the defaults.
func policyETag(p auditrepo.RetentionPolicy) string {
	return etag.FromContent(p.RetentionClass, p.ArchiveEnabled, p.ArchiveBucket)
}

func etagCode(err error) connect.Code {
	if errors.Is(err, etag.ErrMismatch) {
		return connect.CodeAborted
	}
	return connect.CodeInvalidArgument
}

func policyToProto(p auditrepo.RetentionPolicy) *auditv1.RetentionPolicy {
	out := &auditv1.RetentionPolicy{
		ProjectId:      p.ProjectID,
		RetentionClass: retentionClassFromName(p.RetentionClass),
		ArchiveEnabled: p.ArchiveEnabled,
		ArchiveBucket:  p.ArchiveBucket,
		Etag:           policyETag(p),
	}
	// A default that was never stored has no update time.
	if !p.UpdatedAt.IsZero() {
		out.UpdateTime = timestamppb.New(p.UpdatedAt)
	}
	return out
}

// retentionClassName returns the stored name of c, or "" for the unspecified
// or an unknown value.
func retentionClassName(c auditv1.RetentionClass) string {
	switch c {
	case auditv1.RetentionClass_RETENTION_CLASS_30D:
		return "30d"
	case auditv1.RetentionClass_RETENTION_CLASS_90D:
		return "90d"
	case auditv1.RetentionClass_RETENTION_CLASS_365D:
		return "365d"
	}
	return ""
}

func retentionClassFromName(name string) auditv1.RetentionClass {
	for _, c := range []auditv1.RetentionClass{
		auditv1.RetentionClass_RETENTION_CLASS_30D,
		auditv1.RetentionClass_RETENTION_CLASS_90D,
		auditv1.RetentionClass_RETENTION_CLASS_365D,
	} {
		if retentionClassName(c) == name {
			return c
		}
	}
	return auditv1.RetentionClass_RETENTION_CLASS_UNSPECIFIED
}
