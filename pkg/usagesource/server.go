// Package usagesource is the shared server half of paas.metering.v1.UsageSourceService
// (ADR-0123). Each usage source (registry, storage, build, database, workloadobs)
// supplies a Backend; Server adds the parts that must be identical everywhere:
// the caller guard, meter validation against the source's own declaration, and
// period validation.
package usagesource

import (
	"context"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
)

// MeteringServiceName is the registered service name of the only caller
// allowed to read usage. Other trusted system services are refused: usage shows
// what every tenant is doing, so it is not shared with all of them.
const MeteringServiceName = "metering"

// Backend is what a usage source implements. Server calls Snapshot only for
// meters declared METER_KIND_SNAPSHOT and Interval only for METER_KIND_INTERVAL,
// so a Backend that supports one kind can leave the other returning an error.
type Backend interface {
	SupportedMeters() []*meteringv1.SupportedMeter
	// Snapshot returns the latest measured per-Project values of meters.
	Snapshot(ctx context.Context, meters []string, pageSize int, pageToken string) (*meteringv1.GetSnapshotResponse, error)
	// Interval returns per-Project usage over [start, end), computed from the
	// source of truth so the same period always gives the same answer.
	Interval(ctx context.Context, meters []string, start, end time.Time, pageSize int, pageToken string) (*meteringv1.GetIntervalUsageResponse, error)
}

// Server implements UsageSourceService over a Backend. It must only be reached
// through the internal listener, never a public entrypoint.
type Server struct {
	meteringv1connect.UnimplementedUsageSourceServiceHandler
	backend Backend
}

var _ meteringv1connect.UsageSourceServiceHandler = (*Server)(nil)

// NewServer wires a Server over backend.
func NewServer(backend Backend) *Server { return &Server{backend: backend} }

// require denies every caller except the trusted system service "metering".
func require(ctx context.Context) error {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return err
	}
	if c.ServiceName != MeteringServiceName {
		return connect.NewError(connect.CodePermissionDenied, "usage is readable only by the metering service")
	}
	return nil
}

// ListSupportedMeters returns the meters the backend declares.
func (s *Server) ListSupportedMeters(ctx context.Context, req *meteringv1.ListSupportedMetersRequest) (*meteringv1.ListSupportedMetersResponse, error) {
	if err := require(ctx); err != nil {
		return nil, err
	}
	return &meteringv1.ListSupportedMetersResponse{Meters: s.backend.SupportedMeters()}, nil
}

// GetSnapshot returns the latest measured values of snapshot meters.
func (s *Server) GetSnapshot(ctx context.Context, req *meteringv1.GetSnapshotRequest) (*meteringv1.GetSnapshotResponse, error) {
	if err := require(ctx); err != nil {
		return nil, err
	}
	if err := s.checkMeters(req.GetMeters(), meteringv1.MeterKind_METER_KIND_SNAPSHOT); err != nil {
		return nil, err
	}
	resp, err := s.backend.Snapshot(ctx, req.GetMeters(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// GetIntervalUsage returns usage of interval meters over [start, end).
func (s *Server) GetIntervalUsage(ctx context.Context, req *meteringv1.GetIntervalUsageRequest) (*meteringv1.GetIntervalUsageResponse, error) {
	if err := require(ctx); err != nil {
		return nil, err
	}
	if err := s.checkMeters(req.GetMeters(), meteringv1.MeterKind_METER_KIND_INTERVAL); err != nil {
		return nil, err
	}
	if req.GetStartTime() == nil || req.GetEndTime() == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "start and end are required")
	}
	start, end := req.GetStartTime().AsTime(), req.GetEndTime().AsTime()
	if !start.Before(end) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "start must be before end")
	}
	resp, err := s.backend.Interval(ctx, req.GetMeters(), start, end, int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// checkMeters requires meters to be non-empty and each declared by the backend
// with the given kind.
func (s *Server) checkMeters(meters []string, kind meteringv1.MeterKind) error {
	if len(meters) == 0 {
		return connect.NewError(connect.CodeInvalidArgument, "meters is required")
	}
	declared := map[string]meteringv1.MeterKind{}
	for _, m := range s.backend.SupportedMeters() {
		declared[m.GetMeter()] = m.GetKind()
	}
	for _, m := range meters {
		got, ok := declared[m]
		if !ok || got != kind {
			return connect.Errorf(connect.CodeInvalidArgument, "meter %q is not supported as %s", m, kind)
		}
	}
	return nil
}
