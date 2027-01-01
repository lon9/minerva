package project

import (
	"context"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/pkg/caller"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// WithAlertSource enables ListFiringAlerts. Without it the RPC returns
// Unimplemented.
func WithAlertSource(a alertSource) PlatformOption {
	return func(s *PlatformServer) { s.alerts = a }
}

// ListFiringAlerts returns the alerts firing now so the Operator Console can
// show a count and names (DES-24). Operator only: alert names describe the
// platform's internals.
func (s *PlatformServer) ListFiringAlerts(ctx context.Context, req *projectv1.ListFiringAlertsRequest) (*projectv1.ListFiringAlertsResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireOperator(); err != nil {
		return nil, err
	}
	if s.alerts == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "alert listing is not enabled")
	}
	alerts, err := s.alerts.Firing(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, "alertmanager is unreachable")
	}
	out := make([]*projectv1.FiringAlert, 0, len(alerts))
	for _, a := range alerts {
		out = append(out, &projectv1.FiringAlert{
			Name: a.Name, Severity: a.Severity, Summary: a.Summary, StartTime: timestamppb.New(a.StartsAt),
		})
	}
	return &projectv1.ListFiringAlertsResponse{Alerts: out}, nil
}
