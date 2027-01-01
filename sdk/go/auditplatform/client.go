// Package auditplatform wraps the generated AuditPlatformAdminService gRPC
// stub with a 1:1, UX-free client for the Operator-facing platform audit log
// reads: no output formatting, just proto-faithful methods. cli-operator is
// the only place that layer of judgment belongs.
package auditplatform

import (
	"context"
	"iter"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// Client is operator.Client's AuditPlatform field's type.
type Client struct {
	admin auditv1.AuditPlatformAdminServiceClient
}

// NewClient builds an auditplatform.Client on top of an already-dialed
// connection (operator.Client.Conn()). The connection must reach the service
// through Traefik's internal entryPoint, which sets the trusted-caller headers
// the Operator guard depends on.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{admin: auditv1.NewAuditPlatformAdminServiceClient(cc)}
}

// ListPlatformAuditEvents lazily iterates the platform audit events matching
// the filter in req, hiding the page tokens.
func (c *Client) ListPlatformAuditEvents(ctx context.Context, req *auditv1.ListPlatformAuditEventsRequest) iter.Seq2[*auditv1.AuditEvent, error] {
	return paging.All(func(pageToken string) ([]*auditv1.AuditEvent, string, error) {
		page := proto.Clone(req).(*auditv1.ListPlatformAuditEventsRequest)
		page.PageToken = pageToken
		resp, err := c.admin.ListPlatformAuditEvents(ctx, page)
		if err != nil {
			return nil, "", err
		}
		return resp.Events, resp.NextPageToken, nil
	})
}

// GetPlatformAuditEvent returns one platform audit event by id.
func (c *Client) GetPlatformAuditEvent(ctx context.Context, eventID string) (*auditv1.AuditEvent, error) {
	return c.admin.GetPlatformAuditEvent(ctx, &auditv1.GetPlatformAuditEventRequest{AuditEventId: eventID})
}

// ListArchiveBuckets names the Storage bucket each archiving Project writes to,
// for automation that copies the archives off the cluster (ADR-0137). The
// server does not page this list.
func (c *Client) ListArchiveBuckets(ctx context.Context) ([]*auditv1.ArchiveBucket, error) {
	resp, err := c.admin.ListArchiveBuckets(ctx, &auditv1.ListArchiveBucketsRequest{})
	if err != nil {
		return nil, err
	}
	return resp.GetBuckets(), nil
}
