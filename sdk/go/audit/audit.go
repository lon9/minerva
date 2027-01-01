package audit

import (
	"context"
	"iter"
	"time"

	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// ListAuditEventsFilter holds ListAuditEvents' optional filters
// (audit-log-design.md 3.2 節). Zero-value fields mean "unfiltered", matching
// ListAuditEventsRequest's own semantics; ProjectID is the only required
// field.
type ListAuditEventsFilter struct {
	ProjectID    string
	Start        time.Time
	End          time.Time
	ActorID      string
	ActorType    auditv1.ActorType
	Action       string
	ResourceType string
	ResourceID   string
	Outcome      auditv1.Outcome
}

// ListAuditEvents lazily iterates every AuditEvent matching filter.
func (c *Client) ListAuditEvents(ctx context.Context, filter ListAuditEventsFilter) iter.Seq2[*auditv1.AuditEvent, error] {
	return paging.All(func(pageToken string) ([]*auditv1.AuditEvent, string, error) {
		req := &auditv1.ListAuditEventsRequest{
			ProjectId:    filter.ProjectID,
			ActorId:      filter.ActorID,
			ActorType:    filter.ActorType,
			Action:       filter.Action,
			ResourceType: filter.ResourceType,
			ResourceId:   filter.ResourceID,
			Outcome:      filter.Outcome,
			PageToken:    pageToken,
		}
		if !filter.Start.IsZero() {
			req.StartTime = timestamppb.New(filter.Start)
		}
		if !filter.End.IsZero() {
			req.EndTime = timestamppb.New(filter.End)
		}
		resp, err := c.svc.ListAuditEvents(ctx, req)
		if err != nil {
			return nil, "", err
		}
		return resp.Events, resp.NextPageToken, nil
	})
}

// GetAuditEvent returns the AuditEvent identified by eventID within
// projectID's scope.
func (c *Client) GetAuditEvent(ctx context.Context, projectID, eventID string) (*auditv1.AuditEvent, error) {
	return c.svc.GetAuditEvent(ctx, &auditv1.GetAuditEventRequest{ProjectId: projectID, AuditEventId: eventID})
}

// GetRetentionPolicy returns projectID's retention/archive policy
// (audit-log-design.md 4.2 節).
func (c *Client) GetRetentionPolicy(ctx context.Context, projectID string) (*auditv1.RetentionPolicy, error) {
	return c.svc.GetRetentionPolicy(ctx, &auditv1.GetRetentionPolicyRequest{ProjectId: projectID})
}

// UpdateRetentionPolicyParams holds UpdateRetentionPolicy's request fields.
// ConfirmArchiveDisable is only required by the server when flipping
// ArchiveEnabled from true to false (audit-log-design.md 4.3 節); it must
// equal ProjectID. ArchiveBucket names the same-Project Storage Bucket that
// receives the archive: required when enabling, locked while enabled, and
// left empty to keep the stored one (audit-log-design.md 4.5 節).
type UpdateRetentionPolicyParams struct {
	ProjectID             string
	RetentionClass        auditv1.RetentionClass
	ArchiveEnabled        bool
	ArchiveBucket         string
	ConfirmArchiveDisable string
	// ETag is the one read from the policy; a stale one fails with Aborted.
	ETag string
}

// UpdateRetentionPolicy updates projectID's retention/archive policy.
func (c *Client) UpdateRetentionPolicy(ctx context.Context, params UpdateRetentionPolicyParams) (*auditv1.RetentionPolicy, error) {
	resource := &auditv1.RetentionPolicy{RetentionClass: params.RetentionClass, ArchiveEnabled: params.ArchiveEnabled, Etag: params.ETag}
	paths := []string{"retention_class", "archive_enabled"}
	if params.ArchiveBucket != "" {
		resource.ArchiveBucket = params.ArchiveBucket
		paths = append(paths, "archive_bucket")
	}
	return c.svc.UpdateRetentionPolicy(ctx, &auditv1.UpdateRetentionPolicyRequest{
		ProjectId:             params.ProjectID,
		Resource:              resource,
		UpdateMask:            &fieldmaskpb.FieldMask{Paths: paths},
		ConfirmArchiveDisable: params.ConfirmArchiveDisable,
	})
}

// GetArchiveSigningKeys returns the public keys that verify projectID's archive
// manifests, oldest first, so retired keys still verify old batches
// (audit-log-design.md 4.5 節). A tenant verifies the manifest chain with these
// rather than with the copy in the bucket the platform writes to.
func (c *Client) GetArchiveSigningKeys(ctx context.Context, projectID string) ([]*auditv1.ArchiveSigningKey, error) {
	resp, err := c.svc.GetArchiveSigningKeys(ctx, &auditv1.GetArchiveSigningKeysRequest{ProjectId: projectID})
	if err != nil {
		return nil, err
	}
	return resp.Keys, nil
}
